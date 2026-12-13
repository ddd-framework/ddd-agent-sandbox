package main

// The transfer role: the runners' only way out. A runner sends its drive transfers here as an HTTP
// proxy (absolute-form request lines, drive_transfer.go) with the sandbox's transfer token in X-Transfer-Token. The
// role checks the token (audience sandbox-transfer, tenant, expiry), allows only GET/HEAD/PUT/POST below
// /drive-content/workingCopies/ on a host name of that tenant's drive, and forwards to the tenant's upstream with the
// tenant's credential. Like the nginx proxy it replaces, it keeps the request's Host header (the drive host the
// application named) and replaces Authorization; the drive service binds a working-copy token to the host of that
// credential. Bodies stream in both directions.
//
// Transfer budgets (per tenant, enforced in each replica): limits.transferStreams concurrent streams,
// limits.transferBytesPerMinute (both directions, a byte bucket that refills per minute; a stream over it is
// throttled, a new one refused), limits.transferMaxSeconds as
// the lifetime of one stream (not renewed by progress) and a fixed minimum rate (a stream whose body moves less than
// 16 KiB/s on average over any 60-s window, i.e. 960 KiB, is cut; the request body counts until its end, then the
// answer body; the wait for the upstream's answer headers does not count, the transport's header timeout bounds it).
// BROKER_TRANSFER_STREAMS_PER_REPLICA caps the streams of all tenants together. Admission comes before any byte goes upstream: 429 TRANSFER_STREAMS or
// TRANSFER_BUDGET with Retry-After. A cut ends the upstream request and closes the client's connection.
//
// Liveness: a transfer token counts only while its sandbox is a live binding of its tenant and its generation is not
// below the binding's revokedBefore. Beside the api the role reads the ledger in memory; alone it reads the api's
// bindings feed (GET /internal/v1/bindings, every second, ETag). A view older than maxFeedStalenessSeconds (5 s)
// answers every transfer 503 ROUTING_STALE until it is fresh again.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// maxFeedStalenessSeconds: the oldest bindings view the transfer role routes on.
const maxFeedStalenessSeconds = 5

const transferPathPrefix = "/drive-content/workingCopies/"

// driveCallClassHeader names the class of a call for the drive service's gateway (interactive, background, preview);
// a transfer without one is sent as driveCallClassBackground.
const (
	driveCallClassHeader     = "X-Drive-Call-Class"
	driveCallClassBackground = "background"
)

func (broker *Broker) transferHandler() http.Handler {
	return broker.withAudit("transfer", http.HandlerFunc(broker.serveTransfer))
}

func transferRefused(writer http.ResponseWriter, request *http.Request, message string) {
	writeAPIError(writer, request, newAPIError(403, "TRANSFER_REFUSED", message))
}

func (broker *Broker) serveTransfer(writer http.ResponseWriter, request *http.Request) {
	record := auditOf(request)
	if request.URL.Host == "" && request.Method == http.MethodGet && request.URL.Path == "/healthz" {
		record.Route = "GET /healthz"
		writeJSON(writer, http.StatusOK, map[string]any{"status": "ok", "roles": []string{"transfer"}, "version": version})
		return
	}
	// the route label is a fixed set: a client's method text never becomes a metric label (unbounded series)
	method := "OTHER"
	switch request.Method {
	case http.MethodGet, http.MethodHead, http.MethodPut, http.MethodPost:
		method = request.Method
	}
	record.Route = method + " " + transferPathPrefix + "*"
	if broker.table == nil && broker.feed != nil && !broker.feed.fresh(time.Now()) {
		// one fetch now (shared by concurrent calls) before the call is refused as stale
		broker.feed.refresh(request.Context(), time.Now())
	}
	if broker.table == nil && (broker.feed == nil || !broker.feed.fresh(time.Now())) {
		writeAPIError(writer, request, newAPIError(503, "ROUTING_STALE", "the transfer role's view of the bindings is older than 5 s; nothing was sent").
			header("Retry-After", "1"))
		return
	}
	token := request.Header.Get("X-Transfer-Token")
	claims, err := broker.keys.verify(token, AudienceTransfer, broker.now())
	if err != nil {
		message := "transfer token missing or invalid"
		if errors.Is(err, errTokenExpired) {
			message = "transfer token expired"
		}
		transferRefused(writer, request, message)
		return
	}
	record.Tenant, record.SandboxID, record.TokenID = claims.Tenant, claims.Subject, claims.ID
	tenants := broker.tenantFile()
	tenant := tenants.tenantsByID[claims.Tenant]
	credential := tenants.credentials[claims.Tenant]
	if tenant == nil || tenant.Drive == nil || credential == "" {
		transferRefused(writer, request, "this tenant has no drive")
		return
	}
	if method == "OTHER" {
		transferRefused(writer, request, "method not allowed")
		return
	}
	if !transferPathAllowed(request) {
		transferRefused(writer, request, "path not allowed")
		return
	}
	sum := sha256.Sum256([]byte(request.URL.Path))
	record.PathSHA256 = hex.EncodeToString(sum[:])
	hostName := request.Host
	if host, _, splitErr := net.SplitHostPort(hostName); splitErr == nil {
		hostName = host
	}
	if !tenant.Drive.allowedHosts[strings.ToLower(hostName)] {
		transferRefused(writer, request, "host is not this tenant's drive")
		return
	}
	// a released (or lost) sandbox's token ends at once, a revoked generation too
	if !broker.transferLive(claims) && !broker.transferLiveAfterRefresh(request.Context(), claims) {
		transferRefused(writer, request, "the sandbox of this transfer token is no longer live")
		return
	}
	// admission before any byte goes upstream; the slot is released exactly once however the call ends
	stream, refusal := broker.admitTransfer(tenant, writer, request)
	if refusal != nil {
		if request.ContentLength != 0 {
			// the body stays unread: close the connection instead of the server draining a (slow) body first
			writer.Header().Set("Connection", "close")
		}
		writeAPIError(writer, request, refusal)
		return
	}
	defer func() {
		if reason := stream.cutReason(); reason != "" {
			record.Event = "transfer_cut:" + reason
		}
		stream.release()
	}()
	if request.Body != nil && request.Body != http.NoBody && request.ContentLength != 0 {
		request.Body = &transferUpload{ReadCloser: request.Body, stream: stream, expected: request.ContentLength}
	} else {
		stream.uploadDone()
	}
	upstream := tenant.Drive.upstream
	outgoing, err := http.NewRequestWithContext(stream.ctx, request.Method,
		upstream.Scheme+"://"+upstream.Host+request.URL.EscapedPath(), request.Body)
	if err != nil {
		writeAPIError(writer, request, newAPIError(500, "INTERNAL", "the transfer could not be forwarded"))
		return
	}
	outgoing.URL.RawQuery = request.URL.RawQuery
	outgoing.Header = request.Header.Clone()
	stripHopAndForwarding(outgoing.Header)
	outgoing.Header.Del("X-Transfer-Token")
	outgoing.Header.Del("Authorization")
	outgoing.Header.Del("Cookie")
	for name := range outgoing.Header {
		if strings.HasPrefix(strings.ToLower(name), "x-sandbox-") {
			delete(outgoing.Header, name)
		}
	}
	outgoing.Header.Set("Authorization", "Bearer "+credential)
	// a drive transfer is a sandbox's save or restore: background work on the drive service (its background slots and
	// request budget, never the interactive ones a person's calls need); a class the caller names is kept
	if strings.TrimSpace(outgoing.Header.Get(driveCallClassHeader)) == "" {
		outgoing.Header.Set(driveCallClassHeader, driveCallClassBackground)
	}
	if peer, _, splitErr := net.SplitHostPort(request.RemoteAddr); splitErr == nil {
		outgoing.Header.Set("X-Forwarded-For", peer)
	}
	outgoing.Host = request.Host
	outgoing.ContentLength = request.ContentLength
	if request.ContentLength == 0 {
		outgoing.Body = http.NoBody
	}
	response, err := broker.transferTransport.RoundTrip(outgoing)
	if err != nil {
		if stream.cutReason() != "" {
			// cut: no answer, the client's connection is closed
			panic(http.ErrAbortHandler)
		}
		if request.Context().Err() != nil {
			return
		}
		writeAPIError(writer, request, newAPIError(502, "UPSTREAM_UNREACHABLE", "the tenant's drive did not answer"))
		return
	}
	stream.answerStarted()
	response.Body = &transferDownload{ReadCloser: response.Body, stream: stream}
	broker.copyResponse(writer, response, record, false)
	if stream.cutReason() != "" {
		panic(http.ErrAbortHandler)
	}
}

// Transfer budgets.

const (
	defaultTransferStreamsPerReplica = 64
	// the minimum rate: at least transferMinRateBytesPerSecond on average over every transferMinRateWindow while a body
	// moves (16 KiB/s, so 960 KiB per 60-s window)
	transferMinRateWindow         = 60 * time.Second
	transferMinRateBytesPerSecond = 16 << 10
	// Retry-After of TRANSFER_STREAMS: a stream's end is not predictable
	transferStreamsRetryAfterSeconds = 2
)

// Reasons of a cut (label of sandbox_transfer_cut_total).
const (
	transferCutLifetime = "lifetime"
	transferCutMinRate  = "min_rate"
)

var errTransferCut = errors.New("transfer cut by its budget")

// transferBudgets: the open streams and byte buckets of one replica.
type transferBudgets struct {
	mutex   sync.Mutex
	streams map[string]int
	total   int
	buckets map[string]*byteBucket

	// overridable by tests: the clock of the byte buckets and rate windows (monotonic in production), the minimum
	// rate's window, bytes and check interval, and the unit of limits.transferMaxSeconds
	now               func() time.Time
	window            time.Duration
	minBytesPerSecond int64
	tick              time.Duration
	lifetimeUnit      time.Duration

	// checkedFile: the tenant file whose reserved streams were last compared with the replica's capacity
	checkedFile atomic.Pointer[TenantFile]
}

// byteBucket holds up to perMinute bytes and refills perMinute per minute; it may go negative by the chunk that
// crossed it.
type byteBucket struct {
	tokens    float64
	perMinute float64
	last      time.Time
}

func newTransferBudgets() *transferBudgets {
	return &transferBudgets{streams: map[string]int{}, buckets: map[string]*byteBucket{}, now: time.Now,
		window: transferMinRateWindow, minBytesPerSecond: transferMinRateBytesPerSecond, tick: transferMinRateWindow / 12, lifetimeUnit: time.Second}
}

// bucketLocked answers the tenant's byte bucket, refilled to now. perMinute is the limit of the tenant file in force
// (currentTransferBytesPerMinute), never one a stream stored when it was admitted: a lowered limit holds for the
// streams admitted before the reload too. perMinute 0 (the tenant left the file) keeps the bucket's rate.
func (budgets *transferBudgets) bucketLocked(tenant string, perMinute int64) *byteBucket {
	now := budgets.now()
	held := budgets.buckets[tenant]
	if held == nil {
		held = &byteBucket{tokens: float64(perMinute), perMinute: float64(perMinute), last: now}
		budgets.buckets[tenant] = held
	}
	if perMinute > 0 {
		held.perMinute = float64(perMinute)
	}
	if elapsed := now.Sub(held.last); elapsed > 0 {
		held.tokens = math.Min(held.perMinute, held.tokens+elapsed.Seconds()*held.perMinute/60)
	}
	held.last = now
	return held
}

// currentTransferBytesPerMinute: the tenant's limits.transferBytesPerMinute in the tenant file in force (0 when the
// tenant is no longer in it). The one source of a stream's byte rate.
func (broker *Broker) currentTransferBytesPerMinute(tenant string) int64 {
	if file := broker.tenantFile(); file != nil {
		if found := file.tenantsByID[tenant]; found != nil {
			return found.Limits.TransferBytesPerMinute
		}
	}
	return 0
}

func (broker *Broker) transferStreamsPerReplica() int {
	if broker.config.TransferStreamsPerReplica > 0 {
		return broker.config.TransferStreamsPerReplica
	}
	return defaultTransferStreamsPerReplica
}

// checkTransferCapacity warns when the tenants' reserved streams exceed the replica's capacity (once per tenant file;
// a warning, not a refusal, while one tenant runs per deployment).
func (broker *Broker) checkTransferCapacity(file *TenantFile) {
	if file == nil || broker.transfers.checkedFile.Swap(file) == file {
		return
	}
	reserved := 0
	for _, tenant := range file.Tenants {
		if tenant.Drive != nil {
			reserved += tenant.Limits.TransferStreams
		}
	}
	if capacity := broker.transferStreamsPerReplica(); reserved > capacity {
		broker.logger.Warn("the tenants' transfer streams exceed the replica's capacity; streams beyond it are refused",
			"reservedStreams", reserved, "streamsPerReplica", capacity)
	}
}

// admitTransfer takes a stream slot of the tenant and of the replica, or answers the refusal (429 TRANSFER_STREAMS,
// 429 TRANSFER_BUDGET).
func (broker *Broker) admitTransfer(tenant *Tenant, writer http.ResponseWriter, request *http.Request) (*transferStream, *apiError) {
	broker.checkTransferCapacity(tenant.file)
	budgets := broker.transfers
	budgets.mutex.Lock()
	var refusal *apiError
	switch {
	case budgets.streams[tenant.ID] >= tenant.Limits.TransferStreams:
		refusal = newAPIError(429, "TRANSFER_STREAMS", "this tenant has too many transfers open; retry after the time in Retry-After").
			with("limit", tenant.Limits.TransferStreams)
		refusal.header("Retry-After", strconv.Itoa(transferStreamsRetryAfterSeconds))
	case budgets.total >= broker.transferStreamsPerReplica():
		refusal = newAPIError(429, "TRANSFER_STREAMS", "the transfer service carries too many transfers; retry after the time in Retry-After")
		refusal.header("Retry-After", strconv.Itoa(transferStreamsRetryAfterSeconds))
	default:
		bucket := budgets.bucketLocked(tenant.ID, tenant.Limits.TransferBytesPerMinute)
		if bucket.tokens < 1 {
			retryAfter := int(math.Ceil((1 - bucket.tokens) / (bucket.perMinute / 60)))
			refusal = newAPIError(429, "TRANSFER_BUDGET", "this tenant's transfer bytes per minute are spent; retry after the time in Retry-After").
				with("limitBytesPerMinute", tenant.Limits.TransferBytesPerMinute)
			refusal.header("Retry-After", strconv.Itoa(max(1, retryAfter)))
		}
	}
	if refusal != nil {
		budgets.mutex.Unlock()
		broker.metrics.observeTransferRefused(tenant.ID, refusal.Code)
		return nil, refusal
	}
	budgets.streams[tenant.ID]++
	budgets.total++
	open := budgets.streams[tenant.ID]
	budgets.mutex.Unlock()
	broker.metrics.setTransferStreams(tenant.ID, open)
	ctx, cancel := context.WithCancelCause(request.Context())
	stream := &transferStream{broker: broker, tenant: tenant.ID,
		ctx: ctx, cancel: cancel, controller: http.NewResponseController(writer), uploading: true,
		done: make(chan struct{}), watcherEnded: make(chan struct{})}
	stream.resetWindowLocked(budgets.now())
	go stream.watch(time.Duration(tenant.Limits.TransferMaxSeconds) * budgets.lifetimeUnit)
	return stream, nil
}

// transferStream is one admitted transfer: its slot, its cut and its minimum-rate window.
type transferStream struct {
	broker     *Broker
	tenant     string
	ctx        context.Context
	cancel     context.CancelCauseFunc
	controller *http.ResponseController

	mutex    sync.Mutex
	released bool
	reason   string
	// phases of the minimum rate: the request body until its end, then the answer body; between them (the wait for
	// the answer headers) nothing counts
	uploading bool
	answering bool
	// throttled: a chunk waits for the tenant's byte budget (not counted against the minimum rate)
	throttled bool
	moved     int64
	samples   []rateSample

	done         chan struct{}
	watcherEnded chan struct{}
}

type rateSample struct {
	at    time.Time
	moved int64
}

func (stream *transferStream) countingLocked() bool {
	return (stream.uploading || stream.answering) && !stream.throttled
}

// resetWindowLocked starts a new minimum-rate window (a phase starts).
func (stream *transferStream) resetWindowLocked(now time.Time) {
	stream.samples = append(stream.samples[:0], rateSample{at: now, moved: stream.moved})
}

func (stream *transferStream) uploadDone() {
	stream.mutex.Lock()
	defer stream.mutex.Unlock()
	stream.uploading = false
}

func (stream *transferStream) answerStarted() {
	stream.mutex.Lock()
	defer stream.mutex.Unlock()
	if !stream.answering {
		stream.answering = true
		if !stream.uploading {
			stream.resetWindowLocked(stream.broker.transfers.now())
		}
	}
}

func (stream *transferStream) answerDone() {
	stream.mutex.Lock()
	defer stream.mutex.Unlock()
	stream.answering = false
}

func (stream *transferStream) cutReason() string {
	stream.mutex.Lock()
	defer stream.mutex.Unlock()
	return stream.reason
}

// consume debits a body chunk from the tenant's byte budget. A chunk over the budget is throttled, not cut: it waits
// until the bucket covers it again (the stream's lifetime and its request still bound the wait; the wait does not count
// against the minimum rate). Answers false when the stream ended meanwhile.
func (stream *transferStream) consume(count int, direction string) bool {
	budgets := stream.broker.transfers
	budgets.mutex.Lock()
	budgets.bucketLocked(stream.tenant, stream.broker.currentTransferBytesPerMinute(stream.tenant)).tokens -= float64(count)
	budgets.mutex.Unlock()
	for throttled := false; ; throttled = true {
		budgets.mutex.Lock()
		bucket := budgets.bucketLocked(stream.tenant, stream.broker.currentTransferBytesPerMinute(stream.tenant))
		deficit, perSecond := -bucket.tokens, bucket.perMinute/60
		budgets.mutex.Unlock()
		if deficit <= 0 {
			if throttled {
				stream.setThrottled(false)
			}
			break
		}
		if !throttled {
			stream.setThrottled(true)
			stream.broker.metrics.addTransferThrottled(stream.tenant)
		}
		wait := min(time.Duration(deficit/perSecond*float64(time.Second)), transferThrottleStep)
		select {
		case <-stream.ctx.Done():
			return false
		case <-time.After(max(wait, time.Millisecond)):
		}
	}
	stream.mutex.Lock()
	stream.moved += int64(count)
	stream.mutex.Unlock()
	stream.broker.metrics.addTransferBytes(stream.tenant, direction, count)
	return true
}

// transferThrottleStep: a throttled chunk looks at its bucket again at least this often.
const transferThrottleStep = 250 * time.Millisecond

// setThrottled marks the wait for the byte budget; its end starts a new minimum-rate window.
func (stream *transferStream) setThrottled(throttled bool) {
	stream.mutex.Lock()
	defer stream.mutex.Unlock()
	stream.throttled = throttled
	if !throttled {
		stream.resetWindowLocked(stream.broker.transfers.now())
	}
}

// cut ends the stream once: the upstream request is cancelled and the client's connection gets an expired deadline
// (a blocked read or write returns; the handler then aborts the connection).
func (stream *transferStream) cut(reason string) {
	stream.mutex.Lock()
	defer stream.mutex.Unlock()
	if stream.released || stream.reason != "" {
		return
	}
	stream.reason = reason
	stream.broker.metrics.addTransferCut(stream.tenant, reason)
	stream.cancel(errTransferCut)
	stream.expireConnectionLocked()
}

func (stream *transferStream) expireConnectionLocked() {
	past := time.Unix(1, 0)
	stream.controller.SetReadDeadline(past)
	stream.controller.SetWriteDeadline(past)
}

// watch cuts the stream at the end of its lifetime or below the minimum rate; after a cut it keeps the connection's
// deadlines expired (a body read or answer write renews them) until the handler ends.
func (stream *transferStream) watch(lifetime time.Duration) {
	defer close(stream.watcherEnded)
	budgets := stream.broker.transfers
	lifetimeTimer := time.NewTimer(lifetime)
	defer lifetimeTimer.Stop()
	ticker := time.NewTicker(budgets.tick)
	defer ticker.Stop()
	for {
		select {
		case <-stream.done:
			return
		case <-lifetimeTimer.C:
			stream.cut(transferCutLifetime)
		case <-ticker.C:
			if stream.belowMinimumRate(budgets.now(), budgets.window, budgets.minimumBytesPerWindow()) {
				stream.cut(transferCutMinRate)
			}
			stream.mutex.Lock()
			if stream.reason != "" && !stream.released {
				stream.expireConnectionLocked()
			}
			stream.mutex.Unlock()
		}
	}
}

// minimumBytesPerWindow: the bytes a stream must move in one window of the minimum rate.
func (budgets *transferBudgets) minimumBytesPerWindow() int64 {
	return int64(float64(budgets.minBytesPerSecond) * budgets.window.Seconds())
}

// belowMinimumRate samples the bytes moved and answers whether the last full window moved fewer than minBytes.
func (stream *transferStream) belowMinimumRate(now time.Time, window time.Duration, minBytes int64) bool {
	stream.mutex.Lock()
	defer stream.mutex.Unlock()
	if !stream.countingLocked() || stream.reason != "" {
		return false
	}
	if len(stream.samples) == 0 {
		stream.resetWindowLocked(now)
		return false
	}
	// a phase that stopped counting (waiting for headers) restarts its window when it counts again
	if last := stream.samples[len(stream.samples)-1]; now.Sub(last.at) > window {
		stream.resetWindowLocked(now)
		return false
	}
	stream.samples = append(stream.samples, rateSample{at: now, moved: stream.moved})
	// the newest sample at least one window old is the window's start; older ones are dropped
	start := -1
	for index, sample := range stream.samples {
		if now.Sub(sample.at) >= window {
			start = index
		}
	}
	if start < 0 {
		return false
	}
	stream.samples = stream.samples[start:]
	return stream.moved-stream.samples[0].moved < minBytes
}

// release gives the slot back exactly once and stops the watcher.
func (stream *transferStream) release() {
	stream.mutex.Lock()
	if stream.released {
		stream.mutex.Unlock()
		return
	}
	stream.released = true
	stream.mutex.Unlock()
	close(stream.done)
	<-stream.watcherEnded
	stream.cancel(nil)
	budgets := stream.broker.transfers
	budgets.mutex.Lock()
	budgets.streams[stream.tenant]--
	budgets.total--
	open := budgets.streams[stream.tenant]
	if open == 0 {
		delete(budgets.streams, stream.tenant)
	}
	budgets.mutex.Unlock()
	stream.broker.metrics.setTransferStreams(stream.tenant, open)
}

// transferUpload is the request body on its way upstream: counted, debited, its end ends the upload phase.
type transferUpload struct {
	io.ReadCloser
	stream   *transferStream
	expected int64
	read     int64
}

func (upload *transferUpload) Read(data []byte) (int, error) {
	if upload.stream.cutReason() != "" {
		return 0, errTransferCut
	}
	read, err := upload.ReadCloser.Read(data)
	if read > 0 {
		if !upload.stream.consume(read, "upload") {
			return 0, errTransferCut
		}
		upload.read += int64(read)
	}
	if err != nil || (upload.expected > 0 && upload.read >= upload.expected) {
		upload.stream.uploadDone()
	}
	return read, err
}

// transferDownload is the answer body on its way to the runner.
type transferDownload struct {
	io.ReadCloser
	stream *transferStream
}

func (download *transferDownload) Read(data []byte) (int, error) {
	if download.stream.cutReason() != "" {
		return 0, errTransferCut
	}
	read, err := download.ReadCloser.Read(data)
	if read > 0 && !download.stream.consume(read, "download") {
		return 0, errTransferCut
	}
	if err != nil {
		download.stream.answerDone()
	}
	return read, err
}

// transferPathAllowed: below the working-copy prefix, no dot segments, no encoded slash or backslash (the path is
// compared after decoding and must equal its escaped form's meaning).
func transferPathAllowed(request *http.Request) bool {
	path := request.URL.Path
	if !strings.HasPrefix(path, transferPathPrefix) || len(path) == len(transferPathPrefix) {
		return false
	}
	lowered := strings.ToLower(request.URL.EscapedPath())
	if strings.Contains(lowered, "%2f") || strings.Contains(lowered, "%5c") || strings.Contains(path, "\\") {
		return false
	}
	for _, segment := range strings.Split(path, "/") {
		if segment == "." || segment == ".." {
			return false
		}
	}
	return !strings.Contains(path, "//")
}

// transferLive: the token's sandbox is a live binding of its tenant and its generation is not revoked.
func (broker *Broker) transferLive(claims *Claims) bool {
	if broker.ledger != nil {
		live := broker.ledger.live(claims.Tenant, claims.Subject)
		return live != nil && claims.Gen >= live.RevokedBefore
	}
	if broker.feed != nil {
		return broker.feed.live(claims.Tenant, claims.Subject, claims.Gen)
	}
	return false
}

// transferLiveAfterRefresh: a transfer role whose view does not know the token's binding yet (a sandbox created or a
// generation raised within the last poll interval) reads the feed once more before refusing. A tombstoned binding is
// refused at once; a refresh can only make the view newer, never let an ended binding back in.
func (broker *Broker) transferLiveAfterRefresh(ctx context.Context, claims *Claims) bool {
	if broker.ledger != nil || broker.feed == nil || broker.feed.tombstoned(claims.Tenant, claims.Subject) {
		return false
	}
	broker.feed.refresh(ctx, time.Now())
	return broker.feed.live(claims.Tenant, claims.Subject, claims.Gen)
}

// routingFeed: the transfer role's copy of the api's bindings feed.
type routingFeed struct {
	url     string
	keys    *KeyRing
	logger  *slog.Logger
	metrics *metrics
	client  *http.Client
	// interval and staleness (tests shorten them)
	interval  time.Duration
	staleness time.Duration

	// fetching: one fetch at a time (the poll and refreshes share it); fetchedAt: when the last one was asked
	fetching  sync.Mutex
	fetchedAt time.Time

	mutex      sync.RWMutex
	etag       string
	freshAt    time.Time
	bindings   map[string]feedBinding
	tombstones map[string]bool
}

func newRoutingFeed(apiURL string, keys *KeyRing, logger *slog.Logger, registry *metrics) *routingFeed {
	transport := &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: 2 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		MaxIdleConnsPerHost: 2, IdleConnTimeout: 60 * time.Second}
	return &routingFeed{url: apiURL, keys: keys, logger: logger, metrics: registry, client: &http.Client{Transport: transport, Timeout: 2 * time.Second},
		interval: time.Second, staleness: maxFeedStalenessSeconds * time.Second, bindings: map[string]feedBinding{}, tombstones: map[string]bool{}}
}

func feedKey(tenant, sandboxID string) string {
	return tenant + "\x00" + sandboxID
}

// fresh: the view is at most maxFeedStalenessSeconds old.
func (feed *routingFeed) fresh(now time.Time) bool {
	feed.mutex.RLock()
	defer feed.mutex.RUnlock()
	return !feed.freshAt.IsZero() && now.Sub(feed.freshAt) <= feed.staleness
}

// live: a live binding of the tenant, not tombstoned, generation not revoked.
func (feed *routingFeed) live(tenant, sandboxID string, generation int64) bool {
	feed.mutex.RLock()
	defer feed.mutex.RUnlock()
	key := feedKey(tenant, sandboxID)
	binding, found := feed.bindings[key]
	return found && !feed.tombstones[key] && generation >= binding.RevokedBefore
}

// tombstoned: the view holds a tombstone of the binding.
func (feed *routingFeed) tombstoned(tenant, sandboxID string) bool {
	feed.mutex.RLock()
	defer feed.mutex.RUnlock()
	return feed.tombstones[feedKey(tenant, sandboxID)]
}

// refresh fetches the feed unless a fetch was asked at or after since (concurrent callers share one fetch).
func (feed *routingFeed) refresh(ctx context.Context, since time.Time) {
	feed.fetching.Lock()
	defer feed.fetching.Unlock()
	if !feed.fetchedAt.Before(since) {
		return
	}
	feed.fetchLocked(ctx)
}

// run fetches the feed every interval until ctx ends.
func (feed *routingFeed) run(ctx context.Context) {
	ticker := time.NewTicker(feed.interval)
	defer ticker.Stop()
	for {
		feed.fetch(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// fetch reads the feed once; a 200 replaces the view, a 304 confirms it, anything else leaves it to age.
func (feed *routingFeed) fetch(ctx context.Context) {
	feed.fetching.Lock()
	defer feed.fetching.Unlock()
	feed.fetchLocked(ctx)
}

func (feed *routingFeed) fetchLocked(ctx context.Context) {
	feed.fetchedAt = time.Now()
	defer func() {
		feed.mutex.RLock()
		age := -1.0
		if !feed.freshAt.IsZero() {
			age = time.Since(feed.freshAt).Seconds()
		}
		feed.mutex.RUnlock()
		feed.metrics.observeFeedAge(age)
	}()
	token, err := feed.keys.statusToken(time.Now())
	if err != nil {
		feed.logger.Error("bindings feed: no status token", "error", err.Error())
		return
	}
	asked := time.Now()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, feed.url+"/internal/v1/bindings", nil)
	if err != nil {
		return
	}
	request.Header.Set("Authorization", "Bearer "+token)
	feed.mutex.RLock()
	if feed.etag != "" {
		request.Header.Set("If-None-Match", feed.etag)
	}
	feed.mutex.RUnlock()
	response, err := feed.client.Do(request)
	if err != nil {
		return
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusNotModified:
		feed.mutex.Lock()
		feed.freshAt = asked
		feed.mutex.Unlock()
	case http.StatusOK:
		content, err := io.ReadAll(io.LimitReader(response.Body, 64<<20))
		if err != nil {
			return
		}
		var decoded bindingsFeed
		if err := json.Unmarshal(content, &decoded); err != nil {
			feed.logger.Error("bindings feed: not the contract's JSON")
			return
		}
		bindings, tombstones := map[string]feedBinding{}, map[string]bool{}
		for _, binding := range decoded.Bindings {
			bindings[feedKey(binding.Tenant, binding.SandboxID)] = binding
		}
		for _, tombstone := range decoded.Tombstones {
			tombstones[feedKey(tombstone.Tenant, tombstone.SandboxID)] = true
		}
		feed.mutex.Lock()
		feed.bindings, feed.tombstones, feed.etag, feed.freshAt = bindings, tombstones, response.Header.Get("ETag"), asked
		feed.mutex.Unlock()
	default:
		io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
	}
}

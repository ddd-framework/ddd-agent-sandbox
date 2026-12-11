package main

// Transfer budgets: admission per tenant and replica, byte budget, bounded lifetime, minimum rate, slot release on
// every path, the tenant-file fields and test T-S1 (trickle streams of one tenant beside a fast transfer of another).

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type transferFixture struct {
	t      *testing.T
	broker *Broker
	signer *Signer
	client *http.Client
	port   string
	logs   *syncBuffer
	// content: the tenant file for the given limits of tenant-a and tenant-b (reloadLimits)
	content func(limitsA, limitsB string) string
}

// newTransferFixture serves the transfer role in front of upstream for the tenants tenant-a and tenant-b (both with a
// drive on upstream); limitsA and limitsB are the YAML flow maps of their limits ("" = none).
func newTransferFixture(t *testing.T, upstream http.Handler, limitsA, limitsB string, configure func(*Config)) *transferFixture {
	t.Helper()
	drive := httptest.NewServer(upstream)
	t.Cleanup(drive.Close)
	directory := t.TempDir()
	tenantBlock := func(id, keyID, letter, limits string) string {
		os.WriteFile(filepath.Join(directory, id), []byte(id+"-credential\n"), 0o600)
		block := "  - id: " + id + "\n    pools: [default]\n    keys: [{id: " + keyID + ", sha256: " + strings.Repeat(letter, 64) +
			", scopes: [sandboxes:create]}]\n    drive: {upstream: \"" + drive.URL + "\", credentialFile: " + filepath.Join(directory, id) +
			", hosts: [drive.test]}\n"
		if limits != "" {
			block += "    limits: " + limits + "\n"
		}
		return block
	}
	content := func(limitsA, limitsB string) string {
		return "apiVersion: v1\nissuer: sandbox.test\npools: {default: {service: runner.svc}}\ntenants:\n" +
			tenantBlock("tenant-a", "tenantakey01", "a", limitsA) + tenantBlock("tenant-b", "tenantbkey01", "b", limitsB)
	}
	tenants, err := parseTenantFile([]byte(content(limitsA, limitsB)))
	if err != nil {
		t.Fatal(err)
	}
	testKeys := newTestKeys(t, "sandbox.test")
	signer := testKeys.ring.signers[AudienceTransfer]
	config := Config{Roles: map[string]bool{"transfer": true}}
	if configure != nil {
		configure(&config)
	}
	logs := &syncBuffer{}
	logger := slog.New(slog.NewTextHandler(logs, nil))
	broker := newBroker(config, tenants, testKeys.ring, nil, nil, &syncBuffer{}, logger)
	if err := broker.loadCredentials(); err != nil {
		t.Fatal(err)
	}
	// the transfer role alone: a fresh view of the api's bindings feed with one live sandbox per tenant
	broker.feed = newRoutingFeed("", testKeys.ring, logger, broker.metrics)
	broker.feed.staleness = 24 * time.Hour
	broker.feed.freshAt = time.Now()
	for _, tenant := range []string{"tenant-a", "tenant-b"} {
		broker.feed.bindings[feedKey(tenant, "sbx_"+tenant)] = feedBinding{Tenant: tenant, SandboxID: "sbx_" + tenant}
	}
	proxy := httptest.NewServer(broker.transferHandler())
	t.Cleanup(proxy.Close)
	proxyURL, _ := url.Parse(proxy.URL)
	transport := &http.Transport{Proxy: http.ProxyURL(proxyURL), MaxIdleConnsPerHost: 256}
	t.Cleanup(transport.CloseIdleConnections)
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(drive.URL, "http://"))
	return &transferFixture{t: t, broker: broker, signer: signer, client: &http.Client{Transport: transport}, port: port, logs: logs,
		content: content}
}

// reloadLimits puts a tenant file with new limits in force, as a reload does.
func (fixture *transferFixture) reloadLimits(limitsA, limitsB string) {
	fixture.t.Helper()
	file, err := fixture.broker.checkTenantFile([]byte(fixture.content(limitsA, limitsB)), nil, fixture.broker.tenantFile())
	if err != nil {
		fixture.t.Fatal(err)
	}
	fixture.broker.tenants.Store(file)
}

// shortenWindow sets the minimum rate's window (and a check interval of a twentieth of it) for a test.
func (fixture *transferFixture) shortenWindow(window time.Duration) {
	fixture.broker.transfers.window = window
	fixture.broker.transfers.tick = window / 20
}

func (fixture *transferFixture) request(ctx context.Context, tenant, method, path string, body io.Reader) *http.Request {
	now := time.Now()
	token := fixture.signer.sign(Claims{Audience: AudienceTransfer, Subject: "sbx_" + tenant, Tenant: tenant, Scopes: []string{"transfer"},
		ExpiresAt: now.Add(time.Hour).Unix()}, now)
	request, err := http.NewRequestWithContext(ctx, method, "http://drive.test:"+fixture.port+"/drive-content/workingCopies/"+path, body)
	if err != nil {
		fixture.t.Fatal(err)
	}
	request.Header.Set("X-Transfer-Token", token)
	return request
}

// transferOutcome: the status and error code of an answer, the bytes of its body, or the error of a cut call.
type transferOutcome struct {
	status     int
	code       string
	retryAfter string
	bodyBytes  int64
	err        error
}

func (fixture *transferFixture) do(request *http.Request) transferOutcome {
	response, err := fixture.client.Do(request)
	if err != nil {
		return transferOutcome{err: err}
	}
	defer response.Body.Close()
	outcome := transferOutcome{status: response.StatusCode, retryAfter: response.Header.Get("Retry-After")}
	if response.StatusCode >= 400 {
		var answer struct {
			Error string `json:"error"`
		}
		json.NewDecoder(response.Body).Decode(&answer)
		outcome.code = answer.Error
		return outcome
	}
	outcome.bodyBytes, outcome.err = io.Copy(io.Discard, response.Body)
	return outcome
}

func (fixture *transferFixture) metric(series func(*metrics) map[string]float64, pairs ...string) float64 {
	registry := fixture.broker.metrics
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	return series(registry)[labels(pairs...)]
}

func streamsOf(registry *metrics) map[string]float64   { return registry.transferStreams }
func cutsOf(registry *metrics) map[string]float64      { return registry.transferCuts }
func throttledOf(registry *metrics) map[string]float64 { return registry.transferThrottled }
func refusedOf(registry *metrics) map[string]float64   { return registry.transferRefused }
func bytesOf(registry *metrics) map[string]float64     { return registry.transferBytes }

// openStreams answers the replica's open streams of a tenant and in all (the budgets' own counts).
func (fixture *transferFixture) openStreams(tenant string) (int, int) {
	budgets := fixture.broker.transfers
	budgets.mutex.Lock()
	defer budgets.mutex.Unlock()
	return budgets.streams[tenant], budgets.total
}

func (fixture *transferFixture) waitForStreams(tenant string, want int) {
	fixture.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		open, _ := fixture.openStreams(tenant)
		if open == want {
			return
		}
		if time.Now().After(deadline) {
			fixture.t.Fatalf("open streams of %s: %d, want %d", tenant, open, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// expectNoStreams: every slot was given back exactly once (a double release would go negative).
func (fixture *transferFixture) expectNoStreams() {
	fixture.t.Helper()
	fixture.waitForStreams("tenant-a", 0)
	fixture.waitForStreams("tenant-b", 0)
	if _, total := fixture.openStreams(""); total != 0 {
		fixture.t.Fatalf("open streams of the replica: %d", total)
	}
	if gauge := fixture.metric(streamsOf, "tenant", "tenant-a"); gauge != 0 {
		fixture.t.Fatalf("sandbox_transfer_streams{tenant-a}: %v", gauge)
	}
}

// trickleReader sends chunk bytes every interval until stop is closed (then it ends).
type trickleReader struct {
	chunk    int
	interval time.Duration
	stop     <-chan struct{}
	started  bool
}

func (reader *trickleReader) Read(data []byte) (int, error) {
	if reader.started {
		select {
		case <-reader.stop:
			return 0, io.EOF
		case <-time.After(reader.interval):
		}
	}
	reader.started = true
	count := min(reader.chunk, len(data))
	for index := range data[:count] {
		data[index] = 'x'
	}
	return count, nil
}

// discardingDrive reads every upload and answers downloadBytes bytes for a GET.
func discardingDrive(downloadBytes int) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		io.Copy(io.Discard, request.Body)
		if request.Method == http.MethodGet {
			writer.Write(bytes.Repeat([]byte("d"), downloadBytes))
		}
	})
}

// T-S1: tenant-a (4 streams) opens 200 trickling streams; it gets 4, the rest 429 TRANSFER_STREAMS, and its 4 are
// cut below the minimum rate. tenant-b moves a large upload and download at full speed meanwhile, never refused or cut.
func TestTransferTrickleStreamsDoNotStarveAnotherTenant(t *testing.T) {
	const bigBytes = 32 << 20
	fixture := newTransferFixture(t, discardingDrive(bigBytes), "{transferStreams: 4}", "", nil)
	// long enough that all 200 calls arrive (and 196 are refused) before the first cut frees a slot, also under -race
	// and a loaded machine (checked below before the window can end)
	fixture.shortenWindow(15 * time.Second)
	stop := make(chan struct{})
	defer close(stop)
	outcomes := make(chan transferOutcome, 200)
	for range 200 {
		go func() {
			body := &trickleReader{chunk: 1 << 10, interval: time.Second, stop: stop}
			outcomes <- fixture.do(fixture.request(context.Background(), "tenant-a", http.MethodPut, "blobs/slow", body))
		}()
	}
	fixture.waitForStreams("tenant-a", 4)
	for deadline := time.Now().Add(10 * time.Second); fixture.metric(refusedOf, "tenant", "tenant-a", "code", "TRANSFER_STREAMS") < 196; {
		if time.Now().After(deadline) {
			t.Fatalf("the trickle calls were not all refused in time: %v", fixture.metric(refusedOf, "tenant", "tenant-a", "code", "TRANSFER_STREAMS"))
		}
		time.Sleep(10 * time.Millisecond)
	}

	upload := fixture.do(fixture.request(context.Background(), "tenant-b", http.MethodPut, "blobs/big", bytes.NewReader(make([]byte, bigBytes))))
	if upload.err != nil || upload.status != 200 {
		t.Fatalf("tenant-b upload: %+v", upload)
	}
	download := fixture.do(fixture.request(context.Background(), "tenant-b", http.MethodGet, "blobs/big", nil))
	if download.err != nil || download.status != 200 || download.bodyBytes != bigBytes {
		t.Fatalf("tenant-b download: %+v", download)
	}

	refused, cut := 0, 0
	timeout := time.After(45 * time.Second)
	for range 200 {
		select {
		case outcome := <-outcomes:
			switch {
			case outcome.status == 429 && outcome.code == "TRANSFER_STREAMS" && outcome.retryAfter != "":
				refused++
			case outcome.err != nil:
				cut++
			default:
				t.Fatalf("unexpected outcome of a trickle stream: %+v", outcome)
			}
		case <-timeout:
			t.Fatalf("trickle streams still open: refused %d, cut %d", refused, cut)
		}
	}
	// the client side may see a 429 as a broken connection (the refusal closes it while the body is still being sent):
	// the broker's counts are the measure
	if refused+cut != 200 || refused < 150 {
		t.Fatalf("tenant-a: refused %d, cut %d", refused, cut)
	}
	fixture.expectNoStreams()
	if got := fixture.metric(cutsOf, "tenant", "tenant-a", "reason", transferCutMinRate); got != 4 {
		t.Fatalf("min_rate cuts of tenant-a: %v", got)
	}
	if got := fixture.metric(refusedOf, "tenant", "tenant-a", "code", "TRANSFER_STREAMS"); got != 196 {
		t.Fatalf("refusals of tenant-a: %v", got)
	}
	registry := fixture.broker.metrics
	registry.mutex.Lock()
	for key := range registry.transferCuts {
		if strings.Contains(key, "tenant-b") {
			t.Errorf("tenant-b was cut: %s", key)
		}
	}
	for key := range registry.transferRefused {
		if strings.Contains(key, "tenant-b") {
			t.Errorf("tenant-b was refused: %s", key)
		}
	}
	registry.mutex.Unlock()
	if got := fixture.metric(bytesOf, "tenant", "tenant-b", "direction", "upload"); got != bigBytes {
		t.Fatalf("upload bytes of tenant-b: %v", got)
	}
	if got := fixture.metric(bytesOf, "tenant", "tenant-b", "direction", "download"); got != bigBytes {
		t.Fatalf("download bytes of tenant-b: %v", got)
	}
}

// a stream ends at its lifetime even while it moves fast; the upstream request ends with it.
func TestTransferLifetimeCutsAMovingStream(t *testing.T) {
	upstreamEnded := make(chan struct{})
	drive := http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		defer close(upstreamEnded)
		chunk := bytes.Repeat([]byte("m"), 64<<10)
		for {
			if _, err := writer.Write(chunk); err != nil {
				return
			}
			writer.(http.Flusher).Flush()
			select {
			case <-request.Context().Done():
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
	})
	fixture := newTransferFixture(t, drive, "{transferMaxSeconds: 60}", "", nil)
	fixture.broker.transfers.lifetimeUnit = 5 * time.Millisecond // 60 "seconds" = 300 ms
	started := time.Now()
	outcome := fixture.do(fixture.request(context.Background(), "tenant-a", http.MethodGet, "blobs/endless", nil))
	if outcome.status != 200 || outcome.err == nil {
		t.Fatalf("the endless download was not cut: %+v", outcome)
	}
	if elapsed := time.Since(started); elapsed < 250*time.Millisecond || elapsed > 5*time.Second {
		t.Fatalf("cut after %v (lifetime 300 ms)", elapsed)
	}
	select {
	case <-upstreamEnded:
	case <-time.After(5 * time.Second):
		t.Fatal("the upstream request did not end with the cut")
	}
	fixture.expectNoStreams()
	if got := fixture.metric(cutsOf, "tenant", "tenant-a", "reason", transferCutLifetime); got != 1 {
		t.Fatalf("lifetime cuts: %v", got)
	}
}

// the byte budget: a stream that crosses it is throttled, not cut (it ends complete once the bucket refilled); the
// next call is refused with 429 TRANSFER_BUDGET until it refills.
func TestTransferByteBudgetThrottlesAndRefuses(t *testing.T) {
	fixture := newTransferFixture(t, discardingDrive(3<<20), "{transferBytesPerMinute: 1048576}", "", nil)
	var clock atomic.Int64
	base := time.Now()
	fixture.broker.transfers.now = func() time.Time { return base.Add(time.Duration(clock.Load())) }

	small := fixture.do(fixture.request(context.Background(), "tenant-a", http.MethodPut, "blobs/small", bytes.NewReader(make([]byte, 256<<10))))
	if small.status != 200 || small.err != nil {
		t.Fatalf("an upload within the budget: %+v", small)
	}
	// the download needs three minutes of budget: the fake clock moves 5 s every 10 ms while it is throttled
	stopClock := make(chan struct{})
	clockStopped := make(chan struct{})
	go func() {
		defer close(clockStopped)
		for {
			select {
			case <-stopClock:
				return
			case <-time.After(10 * time.Millisecond):
				clock.Add(int64(5 * time.Second))
			}
		}
	}()
	crossing := fixture.do(fixture.request(context.Background(), "tenant-a", http.MethodGet, "blobs/large", nil))
	close(stopClock)
	<-clockStopped
	if crossing.err != nil || crossing.status != 200 || crossing.bodyBytes != 3<<20 {
		t.Fatalf("the download over the budget was not throttled to completion: %+v", crossing)
	}
	if got := fixture.metric(throttledOf, "tenant", "tenant-a"); got < 1 {
		t.Fatalf("throttled streams: %v", got)
	}
	// spend the bucket: the next call is refused until it refills
	fixture.broker.transfers.mutex.Lock()
	fixture.broker.transfers.bucketLocked("tenant-a", 1<<20).tokens = -1
	fixture.broker.transfers.mutex.Unlock()
	refused := fixture.do(fixture.request(context.Background(), "tenant-a", http.MethodPut, "blobs/next", bytes.NewReader(make([]byte, 1024))))
	if refused.status != 429 || refused.code != "TRANSFER_BUDGET" || refused.retryAfter == "" || refused.retryAfter == "0" {
		t.Fatalf("a call over the budget: %+v", refused)
	}
	// tenant-b has its own budget
	other := fixture.do(fixture.request(context.Background(), "tenant-b", http.MethodGet, "blobs/large", nil))
	if other.status != 200 || other.err != nil || other.bodyBytes != 3<<20 {
		t.Fatalf("tenant-b: %+v", other)
	}
	// a minute later the bucket is full again
	clock.Add(int64(time.Minute))
	again := fixture.do(fixture.request(context.Background(), "tenant-a", http.MethodPut, "blobs/next", bytes.NewReader(make([]byte, 1024))))
	if again.status != 200 {
		t.Fatalf("after the refill: %+v", again)
	}
	fixture.expectNoStreams()
	fixture.broker.metrics.mutex.Lock()
	cuts := len(fixture.broker.metrics.transferCuts)
	fixture.broker.metrics.mutex.Unlock()
	if cuts != 0 {
		t.Fatalf("a stream was cut: %d", cuts)
	}
	if got := fixture.metric(refusedOf, "tenant", "tenant-a", "code", "TRANSFER_BUDGET"); got != 1 {
		t.Fatalf("budget refusals: %v", got)
	}
}

// the wait for the upstream's answer headers does not count against the minimum rate.
func TestTransferMinimumRateSkipsTheWaitForHeaders(t *testing.T) {
	drive := http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		io.Copy(io.Discard, request.Body)
		time.Sleep(600 * time.Millisecond)
		writer.Write(bytes.Repeat([]byte("h"), 64<<10))
	})
	fixture := newTransferFixture(t, drive, "", "", nil)
	fixture.shortenWindow(200 * time.Millisecond)
	outcome := fixture.do(fixture.request(context.Background(), "tenant-a", http.MethodPut, "blobs/slow-answer", bytes.NewReader(make([]byte, 64<<10))))
	if outcome.status != 200 || outcome.err != nil {
		t.Fatalf("a slow answer header was counted as a slow stream: %+v", outcome)
	}
	fixture.expectNoStreams()
}

// the slot comes back exactly once on every path: normal end, client gone, upstream unreachable, upstream breaking off
// its answer (the copy aborts by panic), a cut, and an admission refusal (no slot taken).
func TestTransferSlotReleasedOnEveryPath(t *testing.T) {
	upstreamListener, _ := net.Listen("tcp", "127.0.0.1:0")
	unreachable := upstreamListener.Addr().String()
	upstreamListener.Close()
	breakOff := make(chan struct{})
	drive := http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		io.Copy(io.Discard, request.Body)
		switch {
		case strings.HasSuffix(request.URL.Path, "/normal"):
			writer.Write([]byte("ok"))
		case strings.HasSuffix(request.URL.Path, "/hang"):
			writer.Write(bytes.Repeat([]byte("h"), 64<<10))
			writer.(http.Flusher).Flush()
			<-request.Context().Done()
		case strings.HasSuffix(request.URL.Path, "/break"):
			writer.Header().Set("Content-Length", "1000000")
			writer.WriteHeader(200)
			writer.Write([]byte("partial"))
			writer.(http.Flusher).Flush()
			<-breakOff
			panic(http.ErrAbortHandler)
		}
	})
	fixture := newTransferFixture(t, drive, "{transferStreams: 2}", "", nil)

	if outcome := fixture.do(fixture.request(context.Background(), "tenant-a", http.MethodGet, "blobs/normal", nil)); outcome.status != 200 {
		t.Fatalf("normal: %+v", outcome)
	}
	fixture.expectNoStreams()

	// client gone in the middle of a download
	ctx, cancel := context.WithCancel(context.Background())
	response, err := fixture.client.Do(fixture.request(ctx, "tenant-a", http.MethodGet, "blobs/hang", nil))
	if err != nil {
		t.Fatal(err)
	}
	io.ReadFull(response.Body, make([]byte, 1024))
	fixture.waitForStreams("tenant-a", 1)
	cancel()
	response.Body.Close()
	fixture.expectNoStreams()

	// client gone during an upload (the request body never ends)
	ctx, cancel = context.WithCancel(context.Background())
	stop := make(chan struct{})
	done := make(chan transferOutcome, 1)
	go func() {
		done <- fixture.do(fixture.request(ctx, "tenant-a", http.MethodPut, "blobs/normal", &trickleReader{chunk: 32 << 10, interval: 10 * time.Millisecond, stop: stop}))
	}()
	fixture.waitForStreams("tenant-a", 1)
	cancel()
	<-done
	close(stop)
	fixture.expectNoStreams()

	// upstream breaking off its answer: the copy panics with http.ErrAbortHandler
	breakDone := make(chan transferOutcome, 1)
	go func() {
		breakDone <- fixture.do(fixture.request(context.Background(), "tenant-a", http.MethodGet, "blobs/break", nil))
	}()
	fixture.waitForStreams("tenant-a", 1)
	close(breakOff)
	if outcome := <-breakDone; outcome.err == nil {
		t.Fatalf("a broken-off answer ended cleanly: %+v", outcome)
	}
	fixture.expectNoStreams()

	// refused at admission: no slot taken; then a cut by the minimum rate
	fixture.shortenWindow(300 * time.Millisecond)
	stop = make(chan struct{})
	slow := make(chan transferOutcome, 2)
	for range 2 {
		go func() {
			slow <- fixture.do(fixture.request(context.Background(), "tenant-a", http.MethodPut, "blobs/normal", &trickleReader{chunk: 16, interval: 50 * time.Millisecond, stop: stop}))
		}()
	}
	fixture.waitForStreams("tenant-a", 2)
	if outcome := fixture.do(fixture.request(context.Background(), "tenant-a", http.MethodGet, "blobs/normal", nil)); outcome.status != 429 || outcome.code != "TRANSFER_STREAMS" {
		t.Fatalf("third stream: %+v", outcome)
	}
	for range 2 {
		if outcome := <-slow; outcome.err == nil {
			t.Fatalf("a trickle upload was not cut: %+v", outcome)
		}
	}
	close(stop)
	fixture.expectNoStreams()

	// upstream unreachable: 502, slot given back
	fixture.broker.tenantFile().tenantsByID["tenant-a"].Drive.upstream = &url.URL{Scheme: "http", Host: unreachable}
	if outcome := fixture.do(fixture.request(context.Background(), "tenant-a", http.MethodGet, "blobs/normal", nil)); outcome.status != 502 {
		t.Fatalf("unreachable: %+v", outcome)
	}
	fixture.expectNoStreams()
}

// the replica's cap holds across tenants; a tenant file whose reserved streams exceed it is loaded with a warning.
func TestTransferReplicaCapacity(t *testing.T) {
	fixture := newTransferFixture(t, discardingDrive(0), "", "", func(config *Config) { config.TransferStreamsPerReplica = 2 })
	stop := make(chan struct{})
	defer close(stop)
	for _, tenant := range []string{"tenant-a", "tenant-b"} {
		go fixture.do(fixture.request(context.Background(), tenant, http.MethodPut, "blobs/slow", &trickleReader{chunk: 32 << 10, interval: 10 * time.Millisecond, stop: stop}))
	}
	fixture.waitForStreams("tenant-a", 1)
	fixture.waitForStreams("tenant-b", 1)
	outcome := fixture.do(fixture.request(context.Background(), "tenant-b", http.MethodGet, "blobs/x", nil))
	if outcome.status != 429 || outcome.code != "TRANSFER_STREAMS" {
		t.Fatalf("a stream beyond the replica's capacity: %+v", outcome)
	}
	if !strings.Contains(fixture.logs.String(), "exceed the replica's capacity") {
		t.Fatalf("no capacity warning: %s", fixture.logs.String())
	}
}

func TestTransferLimitsInTheTenantFile(t *testing.T) {
	parse := func(limits string) (*TenantFile, error) {
		return parseTenantFile([]byte("apiVersion: v1\nissuer: sandbox.test\npools: {default: {service: runner.svc}}\ntenants:\n" +
			"  - id: alpha\n    pools: [default]\n    keys: [{id: alphakey0001, sha256: " + strings.Repeat("a", 64) +
			", scopes: [sandboxes:create]}]\n" + limits))
	}
	file, err := parse("")
	if err != nil {
		t.Fatal(err)
	}
	limits := file.tenantsByID["alpha"].Limits
	// streams: the runner's 4 transfer workers for each of the 4 live sandboxes of the default quota
	if limits.TransferStreams != 16 || limits.TransferBytesPerMinute != 2<<30 || limits.TransferMaxSeconds != 1800 {
		t.Fatalf("defaults: %+v", limits)
	}
	file, err = parse("    quota: {liveSandboxes: 10}\n")
	if err != nil {
		t.Fatal(err)
	}
	if streams := file.tenantsByID["alpha"].Limits.TransferStreams; streams != 40 {
		t.Fatalf("default streams follow the quota: %d", streams)
	}
	file, err = parse("    limits: {transferStreams: 3, transferBytesPerMinute: 10737418240, transferMaxSeconds: 600}\n")
	if err != nil {
		t.Fatal(err)
	}
	if limits := file.tenantsByID["alpha"].Limits; limits.TransferStreams != 3 || limits.TransferBytesPerMinute != 10<<30 || limits.TransferMaxSeconds != 600 {
		t.Fatalf("explicit: %+v", limits)
	}
	for _, refused := range []string{
		"{transferStreams: -1}", "{transferStreams: 5000}",
		"{transferBytesPerMinute: -5}", "{transferBytesPerMinute: 1000}", "{transferBytesPerMinute: 2199023255552}",
		"{transferMaxSeconds: -1}", "{transferMaxSeconds: 30}", "{transferMaxSeconds: 100000}",
	} {
		if _, err := parse("    limits: " + refused + "\n"); err == nil || !strings.Contains(err.Error(), "limits.transfer") {
			t.Errorf("%s: %v", refused, err)
		}
	}
	for _, arguments := range [][]string{{"-transfer-streams-per-replica", "0"}, {"-transfer-streams-per-replica", "x"}} {
		if _, err := readConfig(append([]string{"-roles", "transfer", "-api-url", "http://api.test"}, arguments...)); err == nil {
			t.Errorf("%v accepted", arguments)
		}
	}
	config, err := readConfig([]string{"-roles", "transfer", "-api-url", "http://api.test"})
	if err != nil || config.TransferStreamsPerReplica != 64 {
		t.Fatalf("default per replica: %d %v", config.TransferStreamsPerReplica, err)
	}
}

// The minimum rate is 16 KiB/s (plan T-S1): a stream must move 960 KiB in a 60-s window; a trickle of 1 KiB/s (60 KiB
// per window) is below it. A shortened test window scales the bytes with it.
func TestTransferMinimumRateIsSixteenKiBPerSecond(t *testing.T) {
	budgets := newTransferBudgets()
	if got := budgets.minimumBytesPerWindow(); got != 960<<10 {
		t.Fatalf("bytes per 60-s window: %d, want %d", got, 960<<10)
	}
	if trickle := int64(1<<10) * 60; trickle >= budgets.minimumBytesPerWindow() {
		t.Fatal("a 1 KiB/s trickle passes the minimum rate")
	}
	budgets.window = 2 * time.Second
	if got := budgets.minimumBytesPerWindow(); got != 32<<10 {
		t.Fatalf("bytes per 2-s window: %d", got)
	}
}

// a reload that lowers transferBytesPerMinute holds for the streams admitted before it too: a stream admitted under the
// old limit never puts the old rate back on the tenant's shared bucket, old and new streams together stay under the
// new limit.
func TestTransferLoweredByteBudgetHoldsForOldStreams(t *testing.T) {
	var chunks atomic.Int64
	drive := http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		chunk := bytes.Repeat([]byte("l"), 64<<10)
		for {
			if _, err := writer.Write(chunk); err != nil {
				return
			}
			writer.(http.Flusher).Flush()
			chunks.Add(1)
			select {
			case <-request.Context().Done():
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
	})
	fixture := newTransferFixture(t, drive, "{transferBytesPerMinute: 2147483648}", "", nil)
	tenantBytes := func() float64 {
		registry := fixture.broker.metrics
		registry.mutex.Lock()
		defer registry.mutex.Unlock()
		total := 0.0
		for series, value := range registry.transferBytes {
			if strings.Contains(series, "tenant-a") {
				total += value
			}
		}
		return total
	}
	bucketRate := func() float64 {
		fixture.broker.transfers.mutex.Lock()
		defer fixture.broker.transfers.mutex.Unlock()
		return fixture.broker.transfers.buckets["tenant-a"].perMinute
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	outcomes := make(chan transferOutcome, 2)
	go func() { outcomes <- fixture.do(fixture.request(ctx, "tenant-a", http.MethodGet, "blobs/old", nil)) }()
	// the old stream moves under the old limit (2 GiB per minute)
	for deadline := time.Now().Add(5 * time.Second); chunks.Load() < 20; {
		if time.Now().After(deadline) {
			t.Fatal("the old stream did not move")
		}
		time.Sleep(5 * time.Millisecond)
	}
	fixture.reloadLimits("{transferBytesPerMinute: 1048576}", "")
	go func() { outcomes <- fixture.do(fixture.request(ctx, "tenant-a", http.MethodGet, "blobs/new", nil)) }()
	fixture.waitForStreams("tenant-a", 2)
	movedAtReload := tenantBytes()
	for end := time.Now().Add(600 * time.Millisecond); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		if rate := bucketRate(); rate != 1<<20 {
			t.Fatalf("the tenant's bucket runs at %v bytes per minute after the reload lowered it to 1 MiB", rate)
		}
	}
	// at most the bucket's 1 MiB (clamped at the lowering), its refill and one chunk per stream in flight; under the old
	// rate the two streams would move several MiB in these 600 ms
	if moved := tenantBytes() - movedAtReload; moved > float64(1<<20+64<<10*4) {
		t.Fatalf("old and new streams moved %v bytes in 600 ms after the lowering to 1 MiB per minute", moved)
	}
	if got := fixture.metric(throttledOf, "tenant", "tenant-a"); got < 1 {
		t.Fatalf("no stream was throttled under the lowered budget: %v", got)
	}
	cancel()
	<-outcomes
	<-outcomes
	fixture.expectNoStreams()
}

// a stream of a tenant that a reload removed from the file keeps its bucket's rate (no zero rate that would stall or
// spin its throttled chunks) and still moves.
func TestTransferStreamOfARemovedTenantKeepsItsBucketRate(t *testing.T) {
	drive := http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		chunk := bytes.Repeat([]byte("r"), 16<<10)
		for {
			if _, err := writer.Write(chunk); err != nil {
				return
			}
			writer.(http.Flusher).Flush()
			select {
			case <-request.Context().Done():
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
	})
	fixture := newTransferFixture(t, drive, "{transferBytesPerMinute: 4194304}", "", nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	outcome := make(chan transferOutcome, 1)
	go func() { outcome <- fixture.do(fixture.request(ctx, "tenant-a", http.MethodGet, "blobs/removed", nil)) }()
	fixture.waitForStreams("tenant-a", 1)
	content := fixture.content("", "")
	start, end := strings.Index(content, "  - id: tenant-a"), strings.Index(content, "  - id: tenant-b")
	file, err := fixture.broker.checkTenantFile([]byte(content[:start]+content[end:]), nil, fixture.broker.tenantFile())
	if err != nil {
		t.Fatal(err)
	}
	fixture.broker.tenants.Store(file)
	if got := fixture.broker.currentTransferBytesPerMinute("tenant-a"); got != 0 {
		t.Fatalf("a removed tenant's limit: %d", got)
	}
	// past the bucket's 4 MiB the stream is throttled at 4 MiB per minute (about 70 KiB per second): it keeps moving
	tenantBytes := func() float64 {
		registry := fixture.broker.metrics
		registry.mutex.Lock()
		defer registry.mutex.Unlock()
		total := 0.0
		for series, value := range registry.transferBytes {
			if strings.Contains(series, "tenant-a") {
				total += value
			}
		}
		return total
	}
	for deadline := time.Now().Add(20 * time.Second); tenantBytes() < 4<<20+256<<10; {
		if time.Now().After(deadline) {
			t.Fatalf("the removed tenant's stream stalled at %v bytes", tenantBytes())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := fixture.metric(throttledOf, "tenant", "tenant-a"); got < 1 {
		t.Fatalf("the stream was never throttled: %v", got)
	}
	fixture.broker.transfers.mutex.Lock()
	rate := fixture.broker.transfers.buckets["tenant-a"].perMinute
	fixture.broker.transfers.mutex.Unlock()
	if rate != 4<<20 {
		t.Fatalf("the removed tenant's bucket runs at %v bytes per minute, want its last limit", rate)
	}
	cancel()
	<-outcome
	fixture.expectNoStreams()
}

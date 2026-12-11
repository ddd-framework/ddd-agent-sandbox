package main

// The edge: the data plane. It checks the sandbox token (signature, kid, audience sandbox-data,
// sandbox, tenant, generation, scope), finds the pod in the table and forwards the call unchanged and unbuffered (the
// runner checks the same token again). Only the data-plane routes pass; everything else is 404 ROUTE_NOT_FOUND. Before
// forwarding it removes X-API-Key, the gateway's headers and every client-sent X-Sandbox-* header, and it holds the
// body limits (411 for a PUT without Content-Length). A pod that no longer holds the sandbox (a reused address, a lost
// pod) leads to one table refresh, then 410 SANDBOX_GONE.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync/atomic"
)

type edgeRoute struct {
	method string
	// path below /v1/sandboxes/{id}
	path string
	// scopes: one of them is required
	scopes []string
	// bodyLimit in bytes
	bodyLimit int64
	// lengthRequired: 411 without Content-Length
	lengthRequired bool
}

const (
	mebibyte = 1 << 20
	gibibyte = 1 << 30
)

// edgeRoutes: the allow-list of data-plane routes.
var edgeRoutes = []edgeRoute{
	{"POST", "/restore", []string{"files"}, 64 * mebibyte, false},
	{"POST", "/execs", []string{"exec"}, 1 * mebibyte, false},
	{"GET", "/execs", []string{"exec", "read"}, 0, false},
	{"GET", "/execs/{execId}", []string{"exec", "read"}, 0, false},
	{"GET", "/execs/{execId}/events", []string{"exec", "read"}, 0, false},
	{"POST", "/execs/{execId}/continue", []string{"exec"}, 16 * mebibyte, false},
	{"POST", "/execs/{execId}/kill", []string{"exec"}, 64 << 10, false},
	{"GET", "/files", []string{"files", "read"}, 0, false},
	{"GET", "/files/{path...}", []string{"files", "read"}, 0, false},
	{"PUT", "/files/{path...}", []string{"files"}, 1 * gibibyte, true},
	{"GET", "/manifest", []string{"files", "read"}, 0, false},
	{"GET", "/drive/status", []string{"drive"}, 0, false},
	{"POST", "/drive/stage", []string{"drive"}, 16 * mebibyte, false},
	{"POST", "/drive/upload", []string{"drive"}, 16 * mebibyte, false},
	{"POST", "/drive/commit", []string{"drive"}, 16 * mebibyte, false},
	{"POST", "/drive/pull", []string{"drive"}, 16 * mebibyte, false},
	{"POST", "/drive/materialize", []string{"drive"}, 16 * mebibyte, false},
	{"POST", "/drive/merge", []string{"drive"}, 16 * mebibyte, false},
	{"POST", "/drive/resolve", []string{"drive"}, 16 * mebibyte, false},
	{"POST", "/drive/pin", []string{"drive"}, 16 * mebibyte, false},
	{"PUT", "/drive/blobs/{sha256}", []string{"drive"}, 1 * gibibyte, true},
	{"GET", "/drive/blobs/{sha256}", []string{"drive"}, 0, false},
}

// hopHeaders are connection-scoped and never forwarded (RFC 9110 §7.6.1).
var hopHeaders = []string{"Connection", "Proxy-Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization",
	"Te", "Trailer", "Transfer-Encoding", "Upgrade"}

var execIDPattern = regexp.MustCompile(`"execId"\s*:\s*"([A-Za-z0-9._-]{1,64})"`)

// stripHopAndForwarding removes the connection-scoped headers (the fixed list, every header Connection names, every
// Proxy-*) and every client-sent forwarding header.
func stripHopAndForwarding(header http.Header) {
	for _, name := range header.Values("Connection") {
		for _, token := range strings.Split(name, ",") {
			header.Del(strings.TrimSpace(token))
		}
	}
	for _, name := range hopHeaders {
		header.Del(name)
	}
	for name := range header {
		if strings.HasPrefix(strings.ToLower(name), "proxy-") {
			delete(header, name)
		}
	}
	header.Del("Forwarded")
	header.Del("X-Forwarded-For")
	header.Del("X-Forwarded-Host")
	header.Del("X-Forwarded-Proto")
	header.Del("X-Real-Ip")
}

// stripClientHeaders removes what a client must not hand to a runner. Idempotency-Key and X-Idempotency-Key go too:
// they mark a request as replayable for Go's transport, which may then send a POST twice.
func (broker *Broker) stripClientHeaders(header http.Header) {
	stripHopAndForwarding(header)
	header.Del("X-API-Key")
	header.Del("Cookie")
	header.Del("Idempotency-Key")
	header.Del("X-Idempotency-Key")
	for _, name := range broker.config.GatewayHeaders {
		header.Del(name)
	}
	for name := range header {
		if strings.HasPrefix(strings.ToLower(name), "x-sandbox-") {
			delete(header, name)
		}
	}
}

func (broker *Broker) forwardData(edge edgeRoute) func(http.ResponseWriter, *http.Request, map[string]string) {
	return func(writer http.ResponseWriter, request *http.Request, params map[string]string) {
		record := auditOf(request)
		record.Role = "edge"
		sandboxID := params["id"]
		record.SandboxID = sandboxID
		if path := params["path"]; path != "" {
			sum := sha256.Sum256([]byte(path))
			record.PathSHA256 = hex.EncodeToString(sum[:])
		}
		if path := request.URL.Query().Get("path"); path != "" {
			sum := sha256.Sum256([]byte(path))
			record.PathSHA256 = hex.EncodeToString(sum[:])
		}
		if execID := params["execId"]; execID != "" {
			record.ExecID = execID
		}

		claims, err := broker.keys.verify(bearerToken(request.Header.Get("Authorization")), AudienceData, broker.now())
		if err != nil {
			code, message := "TOKEN_INVALID", "a valid sandbox token is required (Authorization: Bearer)"
			if errors.Is(err, errTokenExpired) {
				code, message = "TOKEN_EXPIRED", "the sandbox token has expired; refresh it and repeat"
			}
			writeAPIError(writer, request, newAPIError(401, code, message))
			return
		}
		record.Tenant, record.TokenID = claims.Tenant, claims.ID
		if claims.Subject != sandboxID {
			writeAPIError(writer, request, newAPIError(404, "SANDBOX_NOT_FOUND", "no such sandbox"))
			return
		}
		allowed := false
		for _, scope := range edge.scopes {
			if claims.hasScope(scope) {
				allowed = true
			}
		}
		if !allowed {
			writeAPIError(writer, request, newAPIError(403, "FORBIDDEN", "the token lacks the scope of this route").with("scopes", edge.scopes))
			return
		}
		tenant := broker.tenantFile().tenantsByID[claims.Tenant]
		if tenant == nil {
			writeAPIError(writer, request, newAPIError(404, "SANDBOX_NOT_FOUND", "no such sandbox"))
			return
		}
		if decision := broker.limiter.take("data:"+sandboxID, tenant.Quota.DataPerMinute); !decision.allowed {
			writeAPIError(writer, request, decision.error())
			return
		}
		// a PUT with neither Content-Length nor chunked encoding reads as length 0 in Go: the header itself must be there
		if edge.lengthRequired && (request.ContentLength < 0 || request.Header.Get("Content-Length") == "") {
			writeAPIError(writer, request, newAPIError(411, "LENGTH_REQUIRED", "this route needs Content-Length"))
			return
		}
		limit := edge.bodyLimit
		if limit == 0 {
			limit = 64 << 10
		}
		if request.ContentLength > limit {
			writeAPIError(writer, request, newAPIError(413, "BODY_TOO_LARGE", "the body exceeds the limit of this route").with("limitBytes", limit))
			return
		}

		entry := broker.table.lookup(request.Context(), sandboxID)
		if entry == nil {
			writeAPIError(writer, request, newAPIError(410, "SANDBOX_GONE", "the sandbox is gone (released, expired or its pod was lost)"))
			return
		}
		if entry.Tenant != claims.Tenant {
			writeAPIError(writer, request, newAPIError(404, "SANDBOX_NOT_FOUND", "no such sandbox"))
			return
		}
		// the binding of the ledger: revocation, and the runner the token is bound to
		live := broker.ledger.live(claims.Tenant, sandboxID)
		if live == nil {
			writeAPIError(writer, request, newAPIError(410, "SANDBOX_GONE", "the sandbox is gone (released, expired or its pod was lost)"))
			return
		}
		if claims.Gen < live.RevokedBefore || claims.Gen < entry.View.Generation {
			writeAPIError(writer, request, newAPIError(401, "TOKEN_INVALID", "the token was revoked (an earlier generation)"))
			return
		}
		if claims.RunnerKey != live.RunnerKeyFingerprint || claims.Boot != live.BootID {
			writeAPIError(writer, request, newAPIError(401, "TOKEN_INVALID", "the token is not bound to the sandbox's runner; refresh it"))
			return
		}

		var body io.Reader
		// the edge repeats a call itself only when it has no body
		replayable := request.ContentLength == 0
		if request.ContentLength != 0 && request.Body != nil {
			body = &limitedBody{reader: http.MaxBytesReader(writer, request.Body, limit), limit: limit}
		}
		if edge.method == "POST" && edge.path == "/execs" {
			// small enough to read: the audit line carries the command's SHA-256 (or text, if the tenant asks for it)
			content, err := io.ReadAll(http.MaxBytesReader(writer, request.Body, limit))
			if err != nil {
				writeAPIError(writer, request, newAPIError(413, "BODY_TOO_LARGE", "the body exceeds the limit of this route").with("limitBytes", limit))
				return
			}
			var exec struct {
				Command string `json:"command"`
			}
			if json.Unmarshal(content, &exec) == nil && exec.Command != "" {
				sum := sha256.Sum256([]byte(exec.Command))
				record.CommandSHA256 = hex.EncodeToString(sum[:])
				if tenant.Audit.CommandText == "full" {
					record.CommandText = exec.Command
				}
			}
			body = bytes.NewReader(content)
			request.ContentLength = int64(len(content))
		}
		broker.forward(writer, request, entry, body, replayable, edge.method == "POST" && edge.path == "/execs")
	}
}

// limitedBody notes when the route's body limit stopped a streamed (chunked) body, so the answer is 413, not an
// upstream error.
type limitedBody struct {
	reader   io.Reader
	limit    int64
	exceeded atomic.Bool
}

func (body *limitedBody) Read(data []byte) (int, error) {
	read, err := body.reader.Read(data)
	var maxBytesError *http.MaxBytesError
	if err != nil && errors.As(err, &maxBytesError) {
		body.exceeded.Store(true)
	}
	return read, err
}

// forward sends the call to the sandbox's pod and streams the answer back, flushing after every read. A dial error
// or a runner answering 404 SANDBOX_NOT_FOUND leads to one table refresh: gone → 410; moved and without a body → once
// more at the new address. 503 UNAVAILABLE only when nothing reached a runner (dial error); a call that
// was on its way and has no answer is 502 UPSTREAM_UNCLEAR (no Retry-After: the caller decides).
func (broker *Broker) forward(writer http.ResponseWriter, request *http.Request, entry *SandboxEntry, body io.Reader, replayable, captureExecID bool) {
	record := auditOf(request)
	for attempt := 0; attempt < 2; attempt++ {
		if attempt == 1 {
			if seeker, ok := body.(*bytes.Reader); ok {
				seeker.Seek(0, io.SeekStart)
			}
		}
		outgoing, err := http.NewRequestWithContext(request.Context(), request.Method, entry.Runner.DataURL+request.URL.EscapedPath(), body)
		if err != nil {
			writeAPIError(writer, request, newAPIError(500, "INTERNAL", "the call could not be forwarded"))
			return
		}
		outgoing.URL.RawQuery = request.URL.RawQuery
		outgoing.Header = request.Header.Clone()
		broker.stripClientHeaders(outgoing.Header)
		outgoing.Header.Set("X-Request-Id", record.RequestID)
		outgoing.ContentLength = request.ContentLength
		if body == nil {
			outgoing.ContentLength = 0
			outgoing.Body = http.NoBody
		}
		response, err := broker.edgeTransport.RoundTrip(outgoing)
		if err != nil {
			if request.Context().Err() != nil {
				return
			}
			if limited, ok := body.(*limitedBody); ok && limited.exceeded.Load() {
				writeAPIError(writer, request, newAPIError(413, "BODY_TOO_LARGE", "the body exceeds the limit of this route").with("limitBytes", limited.limit))
				return
			}
			notSent := isDialError(err)
			moved := broker.afterMiss(request.Context(), entry)
			if moved == nil {
				writeAPIError(writer, request, newAPIError(410, "SANDBOX_GONE", "the sandbox is gone (its pod was lost)"))
				return
			}
			if attempt == 0 && replayable && notSent {
				entry = moved
				continue
			}
			if notSent {
				writeAPIError(writer, request, newAPIError(503, "UNAVAILABLE", "the sandbox's runner could not be reached; nothing was sent").header("Retry-After", "1"))
				return
			}
			writeAPIError(writer, request, newAPIError(502, "UPSTREAM_UNCLEAR", "the call reached the sandbox's runner, its answer did not arrive; the outcome is unknown"))
			return
		}
		if response.StatusCode == http.StatusGone {
			// the runner released this sandbox (a sandbox never moves between pods): pass the 410 on
			broker.table.remove(entry.SandboxID)
		}
		if response.StatusCode == http.StatusNotFound {
			peek, _ := io.ReadAll(io.LimitReader(response.Body, 64<<10))
			var refusal struct {
				Error string `json:"error"`
			}
			if json.Unmarshal(peek, &refusal) == nil && (refusal.Error == "SANDBOX_NOT_FOUND" || refusal.Error == "SESSION_NOT_FOUND") {
				response.Body.Close()
				moved := broker.afterMiss(request.Context(), entry)
				if moved == nil {
					writeAPIError(writer, request, newAPIError(410, "SANDBOX_GONE", "the sandbox is gone (released, expired or its pod was lost)"))
					return
				}
				if attempt == 0 && replayable && moved.Runner.DataURL != entry.Runner.DataURL {
					entry = moved
					continue
				}
				writeAPIError(writer, request, newAPIError(404, "SANDBOX_NOT_FOUND", "no such sandbox"))
				return
			}
			response.Body = struct {
				io.Reader
				io.Closer
			}{io.MultiReader(bytes.NewReader(peek), response.Body), response.Body}
		}
		broker.copyResponse(writer, response, record, captureExecID)
		return
	}
}

// afterMiss refreshes the table once and answers where the sandbox is now (nil: nowhere).
func (broker *Broker) afterMiss(ctx context.Context, entry *SandboxEntry) *SandboxEntry {
	broker.table.refresh(ctx)
	now := broker.table.sandbox(entry.SandboxID)
	if now == nil || now.Tenant != entry.Tenant {
		return nil
	}
	return now
}

func (broker *Broker) copyResponse(writer http.ResponseWriter, response *http.Response, record *auditRecord, captureExecID bool) {
	defer response.Body.Close()
	header := writer.Header()
	for _, name := range response.Header.Values("Connection") {
		for _, token := range strings.Split(name, ",") {
			response.Header.Del(strings.TrimSpace(token))
		}
	}
	for name, values := range response.Header {
		header[name] = values
	}
	for _, name := range hopHeaders {
		header.Del(name)
	}
	header.Set("X-Request-Id", record.RequestID)
	if strings.HasPrefix(response.Header.Get("Content-Type"), "application/x-ndjson") {
		header.Set("X-Accel-Buffering", "no")
	}
	writer.WriteHeader(response.StatusCode)
	controller := http.NewResponseController(writer)
	controller.Flush()
	buffer := make([]byte, 32<<10)
	var captured []byte
	for {
		read, err := response.Body.Read(buffer)
		if read > 0 {
			if captureExecID && len(captured) < 64<<10 {
				captured = append(captured, buffer[:min(read, 64<<10-len(captured))]...)
			}
			if _, writeErr := writer.Write(buffer[:read]); writeErr != nil {
				return
			}
			controller.Flush()
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			// the upstream broke off its answer: the headers are out, so break the client's answer off too (as
			// httputil.ReverseProxy does) instead of ending it cleanly with a cut body; withAudit still writes its line
			panic(http.ErrAbortHandler)
		}
	}
	if captureExecID {
		if match := execIDPattern.FindSubmatch(captured); match != nil {
			record.ExecID = string(match[1])
		}
	}
}

package main

// Tests of the review round. Each one was red against the 0.7 WIP code
// before its fix; the finding it covers is named above it (A = Astra code-broker.md, F = Fable fable-code.md, X = the
// cross-lane contracts).

import (
	"bufio"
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
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func wrapInternal(runner *fakeRunner, wrap func(inner http.Handler) http.Handler) {
	runner.internal.Config.Handler = wrap(runner.internal.Config.Handler)
}

func wrapData(runner *fakeRunner, wrap func(inner http.Handler) http.Handler) {
	runner.data.Config.Handler = wrap(runner.data.Config.Handler)
}

func boundIDs(h *harness) []string {
	var ids []string
	for _, runner := range h.runners {
		runner.mutex.Lock()
		if runner.sandbox != nil {
			ids = append(ids, runner.sandbox.SandboxID)
		}
		runner.mutex.Unlock()
	}
	return ids
}

// dropAnswer lets the runner do the call and then breaks the connection before its answer.
func dropAnswer(inner http.Handler, writer http.ResponseWriter, request *http.Request) {
	inner.ServeHTTP(httptest.NewRecorder(), request)
	connection, _, _ := writer.(http.Hijacker).Hijack()
	connection.Close()
}

// waitFor polls a condition (≤ 3 s, no fixed sleep): true when it held in time.
func waitFor(condition func() bool) bool {
	deadline := time.Now().Add(3 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(5 * time.Millisecond)
	}
	return true
}

// the answer of a bind is lost (the runner did bind). The broker binds the same runner again (the bind is
// idempotent) and never the same sandbox id on a second runner.
func TestUnclearBindBindsTheSameRunnerAgain(t *testing.T) {
	h := newHarness(t, harnessOptions{runners: 2})
	var dropped atomic.Bool
	for _, runner := range h.runners {
		wrapInternal(runner, func(inner http.Handler) http.Handler {
			return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				if request.URL.Path == "/internal/v1/bind" && dropped.CompareAndSwap(false, true) {
					dropAnswer(inner, writer, request)
					return
				}
				inner.ServeHTTP(writer, request)
			})
		})
	}
	created := h.control("alpha", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "ws-lost"})
	if created.status != 201 {
		t.Fatalf("create: %d %s", created.status, created.raw)
	}
	ids := boundIDs(h)
	if len(ids) != 1 || ids[0] != created.body["sandboxId"] {
		t.Fatalf("one sandbox id on %d runners: %v (answered %v)", len(ids), ids, created.body["sandboxId"])
	}
	if released := h.control("alpha", "DELETE", "/v1/sandboxes/"+ids[0], nil); released.status != 200 {
		t.Fatalf("delete: %d %s", released.status, released.raw)
	}
	h.broker.table.refresh(context.Background())
	if h.broker.table.sandbox(ids[0]) != nil {
		t.Fatal("the released sandbox is back after the next poll")
	}
}

// the bind stays unclear on a second try too. The broker releases that runner before it binds another.
func TestUnclearBindTwiceReleasesThatRunnerBeforeTheNext(t *testing.T) {
	h := newHarness(t, harnessOptions{runners: 2})
	var victim atomic.Int32
	victim.Store(-1)
	for index, runner := range h.runners {
		wrapInternal(runner, func(inner http.Handler) http.Handler {
			return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				if request.URL.Path == "/internal/v1/bind" {
					victim.CompareAndSwap(-1, int32(index))
					if victim.Load() == int32(index) {
						dropAnswer(inner, writer, request)
						return
					}
				}
				inner.ServeHTTP(writer, request)
			})
		})
	}
	created := h.control("alpha", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "ws-twice"})
	if created.status != 201 {
		t.Fatalf("create: %d %s", created.status, created.raw)
	}
	unclear := h.runners[victim.Load()]
	unclear.mutex.Lock()
	stillBound := unclear.sandbox != nil
	unclear.mutex.Unlock()
	if stillBound {
		t.Fatal("the runner with the unclear bind still holds the sandbox")
	}
	if ids := boundIDs(h); len(ids) != 1 || ids[0] != created.body["sandboxId"] {
		t.Fatalf("bound: %v", ids)
	}
}

// F3 (scenario 2): the client leaves while the bind runs. The bind ends anyway and lands in the table; no other runner
// is marked busy; the next create of the key answers created:false with restoreState none.
func TestClientLeavingDuringBindKeepsTheSandboxAndTheOtherRunners(t *testing.T) {
	h := newHarness(t, harnessOptions{runners: 3})
	var slowed atomic.Bool
	entered := make(chan struct{})
	for _, runner := range h.runners {
		wrapInternal(runner, func(inner http.Handler) http.Handler {
			return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				if request.URL.Path == "/internal/v1/bind" && slowed.CompareAndSwap(false, true) {
					recorder := httptest.NewRecorder()
					inner.ServeHTTP(recorder, request)
					close(entered)
					time.Sleep(300 * time.Millisecond)
					for name, values := range recorder.Header() {
						writer.Header()[name] = values
					}
					writer.WriteHeader(recorder.Code)
					writer.Write(recorder.Body.Bytes())
					return
				}
				inner.ServeHTTP(writer, request)
			})
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	request, _ := http.NewRequestWithContext(ctx, "POST", h.server.URL+"/v1/sandboxes", strings.NewReader(`{"workspaceKey":"ws-left"}`))
	request.Header.Set("X-API-Key", h.apiKeys["alpha"].value)
	done := make(chan struct{})
	go func() {
		defer close(done)
		if response, err := http.DefaultClient.Do(request); err == nil {
			response.Body.Close()
		}
	}()
	<-entered
	cancel()
	<-done
	if !waitFor(func() bool {
		return h.broker.ledger.findByWorkspace("alpha", "ws-left") != nil && h.broker.table.sandbox(h.broker.ledger.findByWorkspace("alpha", "ws-left").SandboxID) != nil
	}) {
		t.Fatalf("the bound sandbox never reached the table (bound: %v)", boundIDs(h))
	}
	if idle := h.broker.table.idleRunners("default"); len(idle) != 2 {
		t.Fatalf("idle runners after the client left: %d of 2", len(idle))
	}
	again := h.control("alpha", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "ws-left"})
	if again.status != 200 || again.body["created"] != false || again.body["restoreState"] != "none" {
		t.Fatalf("next create of the key: %d %s", again.status, again.raw)
	}
}

// create and GET carry the runner's restoreState; created:false and GET read it fresh from the runner.
func TestRestoreStateInCreateAndGet(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	created := h.control("alpha", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "ws-r"})
	if created.status != 201 || created.body["restoreState"] != "none" {
		t.Fatalf("create: %s", created.raw)
	}
	id := created.body["sandboxId"].(string)
	runner := h.runners[0]
	runner.mutex.Lock()
	runner.restoreState = "running"
	runner.mutex.Unlock()
	if got := h.control("alpha", "GET", "/v1/sandboxes/"+id, nil); got.status != 200 || got.body["restoreState"] != "running" {
		t.Fatalf("get while restoring: %s", got.raw)
	}
	runner.mutex.Lock()
	runner.restoreState = "done"
	runner.mutex.Unlock()
	again := h.control("alpha", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "ws-r"})
	if again.status != 200 || again.body["created"] != false || again.body["restoreState"] != "done" {
		t.Fatalf("created:false: %s", again.raw)
	}
	if listed := h.control("alpha", "GET", "/v1/sandboxes", nil); !strings.Contains(listed.raw, `"restoreState":"done"`) {
		t.Fatalf("list: %s", listed.raw)
	}
}

// Idempotency-Key and X-Idempotency-Key never reach the runner (they make Go's transport replay a POST).
func TestEdgeDropsIdempotencyHeaders(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	id, token := h.create("alpha", "space-1")
	got := h.data(token, "POST", "/v1/sandboxes/"+id+"/execs", map[string]any{"command": "date"},
		"Idempotency-Key", "k1", "X-Idempotency-Key", "k2")
	if got.status != 201 {
		t.Fatalf("exec: %d %s", got.status, got.raw)
	}
	h.runners[0].mutex.Lock()
	seen := h.runners[0].lastHeaders
	h.runners[0].mutex.Unlock()
	if seen.Get("Idempotency-Key") != "" || seen.Get("X-Idempotency-Key") != "" {
		t.Fatalf("an idempotency header reached the runner: %v", seen)
	}
}

// a call that reached the runner and lost its answer is 502 UPSTREAM_UNCLEAR; only a dial error (nothing
// sent) is 503 UNAVAILABLE; a chunked body over the limit is 413, not 503.
func TestEdgeUnclearAnswerIs502AndADialErrorIs503(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	id, token := h.create("alpha", "ws-a")
	runner := h.runners[0]
	var started atomic.Int32
	wrapData(runner, func(inner http.Handler) http.Handler {
		return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			if request.Method == "POST" && strings.HasSuffix(request.URL.Path, "/execs") {
				io.Copy(io.Discard, request.Body)
				started.Add(1)
				connection, _, _ := writer.(http.Hijacker).Hijack()
				connection.Close()
				return
			}
			inner.ServeHTTP(writer, request)
		})
	})
	answer := h.data(token, "POST", "/v1/sandboxes/"+id+"/execs", map[string]any{"command": "date >> log"})
	expectError(t, answer, 502, "UPSTREAM_UNCLEAR")
	if started.Load() != 1 {
		t.Fatalf("the runner started the command %d times", started.Load())
	}
	if answer.header.Get("Retry-After") != "" {
		t.Fatal("an unclear outcome carries Retry-After")
	}

	// a body over the route's limit while streaming (chunked): 413
	request, _ := http.NewRequest("POST", h.server.URL+"/v1/sandboxes/"+id+"/drive/commit", io.NopCloser(strings.NewReader(strings.Repeat("x", 17*mebibyte))))
	request.Header.Set("Authorization", "Bearer "+token)
	request.ContentLength = -1
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	content, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode != 413 || !strings.Contains(string(content), "BODY_TOO_LARGE") {
		t.Fatalf("chunked body over the limit: %d %s", response.StatusCode, content)
	}

	// the data port refuses connections (the sandbox is still in the table): nothing was sent → 503
	runner.data.Close()
	unavailable := h.data(token, "POST", "/v1/sandboxes/"+id+"/execs", map[string]any{"command": "date"})
	expectError(t, unavailable, 503, "UNAVAILABLE")
}

// the runner breaks off a streamed answer. The client must see a broken body, never a clean end.
func TestEdgeAbortsWhenTheRunnerBreaksOffItsAnswer(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	id, token := h.create("alpha", "ws-a")
	wrapData(h.runners[0], func(inner http.Handler) http.Handler {
		return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			if strings.HasSuffix(request.URL.Path, "/drive/blobs/abc") {
				writer.WriteHeader(200)
				writer.Write([]byte(strings.Repeat("partial-", 1000)))
				writer.(http.Flusher).Flush()
				panic(http.ErrAbortHandler)
			}
			inner.ServeHTTP(writer, request)
		})
	})
	request, _ := http.NewRequest("GET", h.server.URL+"/v1/sandboxes/"+id+"/drive/blobs/abc", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if _, err := io.ReadAll(response.Body); err == nil {
		t.Fatal("a broken-off answer ended cleanly at the client")
	}
}

// unknown methods sent to the transfer role (no token) never become metric labels.
func TestTransferMetricsKeepMethodsFinite(t *testing.T) {
	tenants, err := parseTenantFile([]byte("apiVersion: v1\nissuer: sandbox.test\npools: {default: {service: runner.svc}}\ntenants:\n" +
		"  - id: alpha\n    pools: [default]\n    keys: [{id: alphakey0001, sha256: " + strings.Repeat("a", 64) + ", scopes: [sandboxes:create]}]\n"))
	if err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, harnessOptions{})
	broker := newBroker(Config{Roles: map[string]bool{"transfer": true}, APIURL: "http://api.invalid"}, tenants, h.keys.ring, nil, nil, &syncBuffer{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	injectFeed(broker)
	transfer := httptest.NewServer(broker.transferHandler())
	defer transfer.Close()
	for _, method := range []string{"M000001", "M000002", "M000003", "PROPFIND"} {
		request, _ := http.NewRequest(method, transfer.URL+"/drive-content/workingCopies/x", nil)
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
	}
	recorder := httptest.NewRecorder()
	broker.serveMetrics(recorder, httptest.NewRequest("GET", "/metrics", nil))
	if text := recorder.Body.String(); strings.Contains(text, "M00000") || strings.Contains(text, "PROPFIND") {
		t.Fatalf("a client's method became a label:\n%s", text)
	}
}

// where the transfer role runs beside api/edge (it knows the table), the transfer token of a released sandbox is
// refused at once.
func TestTransferRefusesTheTokenOfAReleasedSandbox(t *testing.T) {
	drive := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		io.Copy(io.Discard, request.Body)
		writer.Write([]byte("blob"))
	}))
	defer drive.Close()
	directory := t.TempDir()
	os.WriteFile(filepath.Join(directory, "alpha"), []byte("alpha-credential\n"), 0o600)
	h := newHarness(t, harnessOptions{
		tenantYAML: func(keys map[string]testKey) string {
			return strings.Replace(defaultTenants(keys), "    audit: {commandText: hash}\n",
				"    audit: {commandText: hash}\n    drive: {upstream: \""+drive.URL+"\", credentialFile: "+filepath.Join(directory, "alpha")+", hosts: [drive-a.test]}\n", 1)
		},
		config: func(config *Config) {
			config.Roles["transfer"] = true
			config.TransferURL = "http://transfer.invalid:8090"
		},
	})
	if err := h.broker.loadCredentials(); err != nil {
		t.Fatal(err)
	}
	transfer := httptest.NewServer(h.broker.transferHandler())
	defer transfer.Close()
	id, _ := h.create("alpha", "ws-t")
	h.runners[0].mutex.Lock()
	transferToken := h.runners[0].binds[0].Transfer.Token
	h.runners[0].mutex.Unlock()
	proxyURL, _ := url.Parse(transfer.URL)
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}}
	_, drivePort, _ := net.SplitHostPort(strings.TrimPrefix(drive.URL, "http://"))
	send := func() int {
		request, _ := http.NewRequest("GET", "http://drive-a.test:"+drivePort+"/drive-content/workingCopies/blobs/abc", nil)
		request.Header.Set("X-Transfer-Token", transferToken)
		response, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		return response.StatusCode
	}
	if status := send(); status != 200 {
		t.Fatalf("transfer of a live sandbox: %d", status)
	}
	if released := h.control("alpha", "DELETE", "/v1/sandboxes/"+id, nil); released.status != 200 {
		t.Fatalf("delete: %s", released.raw)
	}
	if status := send(); status != 403 {
		t.Fatalf("transfer after the release: %d", status)
	}
}

// after its start a replica answers create with 503 UNAVAILABLE + Retry-After until the table was polled once
// completely (a create before it could bind a workspace key a runner already holds).
func TestCreateWaitsForTheFirstFullPoll(t *testing.T) {
	h := newHarness(t, harnessOptions{runners: 2})
	tenants, err := parseTenantFile([]byte(defaultTenants(h.apiKeys)))
	if err != nil {
		t.Fatal(err)
	}
	config := Config{Roles: map[string]bool{"api": true, "edge": true}, PollInterval: time.Second}
	fresh := newBroker(config, tenants, h.keys.ring, h.store, h.discoverer, &syncBuffer{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	server := httptest.NewServer(fresh.publicHandler())
	defer server.Close()
	create := func() answer {
		request, _ := http.NewRequest("POST", server.URL+"/v1/sandboxes", strings.NewReader(`{"workspaceKey":"ws-start"}`))
		request.Header.Set("X-API-Key", h.apiKeys["alpha"].value)
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		content, _ := io.ReadAll(response.Body)
		result := answer{status: response.StatusCode, header: response.Header, raw: string(content)}
		json.Unmarshal(content, &result.body)
		return result
	}
	early := create()
	expectError(t, early, 503, "UNAVAILABLE")
	if early.header.Get("Retry-After") == "" {
		t.Fatal("no Retry-After")
	}
	if len(boundIDs(h)) != 0 {
		t.Fatal("a create before the first poll bound a runner")
	}
	// a polled table without a loaded ledger binds nothing either
	fresh.table.refresh(context.Background())
	expectError(t, create(), 503, "UNAVAILABLE")
	if err := fresh.ledger.load(context.Background()); err != nil {
		t.Fatal(err)
	}
	fresh.table.refresh(context.Background())
	if later := create(); later.status != 201 {
		t.Fatalf("create after the first poll: %d %s", later.status, later.raw)
	}
}

// a poll runs with its own context. A caller that left (canceled context) must not empty the shared table.
func TestAPollWithACanceledCallerContextKeepsTheTable(t *testing.T) {
	h := newHarness(t, harnessOptions{runners: 2})
	id, _ := h.create("alpha", "ws-live")
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	h.broker.table.refresh(canceled)
	if h.broker.table.sandbox(id) == nil {
		t.Fatal("a poll with a canceled caller context lost a live sandbox")
	}
	if idle := h.broker.table.idleRunners("default"); len(idle) != 1 {
		t.Fatalf("idle runners: %d of 1", len(idle))
	}
}

// a poll that asked the runner before a release and finishes after it does not bring the sandbox back.
func TestAPollInFlightDuringAReleaseDoesNotBringItBack(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	id, _ := h.create("alpha", "ws-back")
	h.broker.table.refresh(context.Background())
	runner := h.runners[0]
	var slow atomic.Bool
	answered := make(chan struct{})
	release := make(chan struct{})
	wrapInternal(runner, func(inner http.Handler) http.Handler {
		return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			if request.URL.Path == "/internal/v1/status" && slow.CompareAndSwap(true, false) {
				recorder := httptest.NewRecorder()
				inner.ServeHTTP(recorder, request)
				close(answered)
				<-release
				for name, values := range recorder.Header() {
					writer.Header()[name] = values
				}
				writer.WriteHeader(recorder.Code)
				writer.Write(recorder.Body.Bytes())
				return
			}
			inner.ServeHTTP(writer, request)
		})
	})
	slow.Store(true)
	polled := make(chan struct{})
	go func() { h.broker.table.refresh(context.Background()); close(polled) }()
	<-answered
	if deleted := h.control("alpha", "DELETE", "/v1/sandboxes/"+id, nil); deleted.status != 200 {
		t.Fatalf("delete: %s", deleted.raw)
	}
	close(release)
	<-polled
	if h.broker.table.sandbox(id) != nil {
		t.Fatal("the poll brought the released sandbox back")
	}
	again := h.control("alpha", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "ws-back"})
	if again.status != 201 || again.body["sandboxId"] == id {
		t.Fatalf("create after the release: %d %s", again.status, again.raw)
	}
}

// right after a bind the runner misses a poll. The grace keeps the new sandbox (not the idle status before it).
func TestABoundSandboxSurvivesAMissedPollRightAfterTheBind(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	id, _ := h.create("alpha", "ws-g")
	h.runners[0].internal.Close()
	h.broker.table.refresh(context.Background())
	if h.broker.table.sandbox(id) == nil {
		t.Fatal("a missed poll right after the bind dropped the sandbox")
	}
}

// a runner that drops out of the DNS (readiness during drain) but still answers keeps its sandbox; it is never
// offered for a bind; once it holds no sandbox it leaves the table.
func TestARunnerMissingFromDNSKeepsItsSandbox(t *testing.T) {
	h := newHarness(t, harnessOptions{runners: 2})
	id, _ := h.create("alpha", "ws-dns")
	h.broker.table.refresh(context.Background())
	entry := h.broker.table.sandbox(id)
	if entry == nil {
		t.Fatal("no entry")
	}
	var holder *fakeRunner
	for _, runner := range h.runners {
		if runner.address.InternalURL == entry.Runner.InternalURL {
			holder = runner
		}
	}
	h.discoverer.mutex.Lock()
	var kept []RunnerAddress
	for _, address := range h.discoverer.pools["default"] {
		if address.InternalURL != holder.address.InternalURL {
			kept = append(kept, address)
		}
	}
	h.discoverer.pools["default"] = kept
	h.discoverer.mutex.Unlock()
	h.broker.table.refresh(context.Background())
	if h.broker.table.sandbox(id) == nil {
		t.Fatal("a runner missing from the DNS lost its sandbox at once")
	}
	for _, address := range h.broker.table.idleRunners("default") {
		if address.InternalURL == holder.address.InternalURL {
			t.Fatal("a runner missing from the DNS is offered for a bind")
		}
	}
	holder.releaseOutOfBand()
	h.broker.table.refresh(context.Background())
	if h.broker.table.sandbox(id) != nil {
		t.Fatal("the sandbox outlived its release")
	}
}

// defaults follow a tenant's lower ceilings (maxIdleSeconds 600 < 900, maxTokenTtlSeconds 300 < 3600).
func TestDefaultsFollowLowerTenantCeilings(t *testing.T) {
	h := newHarness(t, harnessOptions{tenantYAML: func(keys map[string]testKey) string {
		return strings.Replace(defaultTenants(keys), "maxIdleSeconds: 7200, maxExecSeconds: 1800", "maxIdleSeconds: 600, maxExecSeconds: 1800, maxTokenTtlSeconds: 300", 1)
	}})
	created := h.control("alpha", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "ws-low"})
	if created.status != 201 || created.body["idleTimeoutSeconds"].(float64) != 600 {
		t.Fatalf("create with defaults: %d %s", created.status, created.raw)
	}
	id := created.body["sandboxId"].(string)
	minted := h.control("alpha", "POST", "/v1/sandboxes/"+id+"/token", nil)
	if minted.status != 200 {
		t.Fatalf("token with defaults: %d %s", minted.status, minted.raw)
	}
	expectError(t, h.control("alpha", "POST", "/v1/sandboxes/"+id+"/token", map[string]any{"ttlSeconds": 900}), 400, "INVALID_LIMITS")
}

// an inspect answer above the read limit is refused, never passed on cut off with 200.
func TestInspectAnswerAboveTheLimitIsNotPassedOn(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	id, _ := h.create("alpha", "ws-i")
	h.runners[0].mutex.Lock()
	h.runners[0].inspectBytes = 8<<20 + 16
	h.runners[0].mutex.Unlock()
	got := h.control("alpha", "GET", "/v1/sandboxes/"+id+"/history", nil)
	expectError(t, got, 502, "RUNNER_ANSWER_TOO_LARGE")
}

// a JSON body with data after its object is refused.
func TestJSONBodyWithTrailingData(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	expectError(t, h.control("alpha", "POST", "/v1/sandboxes", `{"workspaceKey":"w"}}`), 400, "INVALID_BODY")
	expectError(t, h.control("alpha", "POST", "/v1/sandboxes", `{"workspaceKey":"w"} {"workspaceKey":"v"}`), 400, "INVALID_BODY")
	if got := h.control("alpha", "POST", "/v1/sandboxes", "{\"workspaceKey\":\"w\"}\n  "); got.status != 201 {
		t.Fatalf("trailing white space: %d %s", got.status, got.raw)
	}
}

// PATCH {"metadata":{}} empties the metadata on the runner.
func TestPatchEmptyMetadataClears(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	id, _ := h.create("alpha", "ws-m")
	if got := h.control("alpha", "PATCH", "/v1/sandboxes/"+id, map[string]any{"metadata": map[string]string{"a": "b"}}); got.status != 200 {
		t.Fatalf("patch: %s", got.raw)
	}
	got := h.control("alpha", "PATCH", "/v1/sandboxes/"+id, map[string]any{"metadata": map[string]string{}})
	if got.status != 200 {
		t.Fatalf("patch {}: %s", got.raw)
	}
	h.runners[0].mutex.Lock()
	metadata := h.runners[0].sandbox.Metadata
	h.runners[0].mutex.Unlock()
	if len(metadata) != 0 {
		t.Fatalf("metadata after {}: %v", metadata)
	}
	if len(got.body["metadata"].(map[string]any)) != 0 {
		t.Fatalf("answer after {}: %s", got.raw)
	}
}

// data calls count under role="edge" in the metrics.
func TestEdgeCallsCountAsRoleEdge(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	id, token := h.create("alpha", "ws-e")
	h.data(token, "GET", "/v1/sandboxes/"+id+"/manifest", nil)
	waitAudit(t, h.audit, byRoute("GET /v1/sandboxes/{id}/manifest"))
	recorder := httptest.NewRecorder()
	h.broker.serveMetrics(recorder, httptest.NewRequest("GET", "/metrics", nil))
	if !strings.Contains(recorder.Body.String(), `role="edge",route="GET /v1/sandboxes/{id}/manifest"`) {
		t.Fatalf("no edge series:\n%s", recorder.Body.String())
	}
}

// a PUT without Content-Length that is not chunked either (Go reads it as length 0) answers 411.
func TestPutWithoutContentLengthIs411(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	id, token := h.create("alpha", "ws-p")
	connection, err := net.Dial("tcp", strings.TrimPrefix(h.server.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	connection.Write([]byte("PUT /v1/sandboxes/" + id + "/files/a.txt HTTP/1.1\r\nHost: broker\r\nAuthorization: Bearer " + token + "\r\nConnection: close\r\n\r\n"))
	response, err := http.ReadResponse(bufio.NewReader(connection), nil)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 411 {
		t.Fatalf("PUT without Content-Length: %d", response.StatusCode)
	}
	if got := h.data(token, "PUT", "/v1/sandboxes/"+id+"/files/empty.txt", ""); got.status != 200 {
		t.Fatalf("PUT with Content-Length: 0: %d %s", got.status, got.raw)
	}
}

// the per-key locks of create go away once nobody holds or waits for them (also after refused creates).
func TestWorkspaceLocksAreRemoved(t *testing.T) {
	h := newHarness(t, harnessOptions{runners: 2, tenantYAML: func(keys map[string]testKey) string {
		return strings.Replace(defaultTenants(keys), "liveSandboxes: 4", "liveSandboxes: 1", 1)
	}})
	h.create("alpha", "space-1")
	for _, key := range []string{"space-2", "space-3", "space-4"} {
		expectError(t, h.control("alpha", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": key}), 429, "TENANT_QUOTA_EXCEEDED")
	}
	if count := countLocks(h.broker); count != 0 {
		t.Fatalf("%d locks left", count)
	}
}

// A13 (one replica): two extensions at the same time add up; none takes back the other.
func TestConcurrentExtensionsAddUp(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	created := h.control("alpha", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "ws-x", "maxLifetimeSeconds": 3600})
	id := created.body["sandboxId"].(string)
	expires := parseTime(created.body["expiresAt"].(string))
	h.runners[0].mutex.Lock()
	h.runners[0].patchDelay = 150 * time.Millisecond
	h.runners[0].mutex.Unlock()
	var wait sync.WaitGroup
	for _, seconds := range []int{600, 60} {
		wait.Add(1)
		go func(seconds int) {
			defer wait.Done()
			h.control("alpha", "PATCH", "/v1/sandboxes/"+id, map[string]any{"extendLifetimeSeconds": seconds})
		}(seconds)
	}
	wait.Wait()
	h.runners[0].mutex.Lock()
	final := parseTime(h.runners[0].sandbox.ExpiresAt)
	h.runners[0].mutex.Unlock()
	if want := expires.Add(660 * time.Second); !final.Equal(want) {
		t.Fatalf("expiry after +600 and +60: %s, want %s", final, want)
	}
}

// a client that stops sending its body is cut after the idle bound; a runner that never sends its answer headers
// ends in 502 UPSTREAM_UNCLEAR after the edge's header bound.
func TestStalledBodyAndSilentRunnerAreCut(t *testing.T) {
	h := newHarness(t, harnessOptions{prepare: func(broker *Broker) {
		broker.streamIdle = 300 * time.Millisecond
		broker.edgeTransport.ResponseHeaderTimeout = 300 * time.Millisecond
	}})
	id, token := h.create("alpha", "ws-slow")
	// set before the first data call: the server reads its handler per request
	wrapData(h.runners[0], func(inner http.Handler) http.Handler {
		return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			if strings.HasSuffix(request.URL.Path, "/manifest") {
				select {
				case <-request.Context().Done():
				case <-time.After(3 * time.Second):
				}
				return
			}
			inner.ServeHTTP(writer, request)
		})
	})
	connection, err := net.Dial("tcp", strings.TrimPrefix(h.server.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	connection.Write([]byte("PUT /v1/sandboxes/" + id + "/files/big.bin HTTP/1.1\r\nHost: broker\r\nAuthorization: Bearer " + token +
		"\r\nContent-Length: 1000\r\n\r\n0123456789"))
	connection.SetReadDeadline(time.Now().Add(5 * time.Second))
	started := time.Now()
	io.Copy(io.Discard, connection)
	if waited := time.Since(started); waited > 4*time.Second {
		t.Fatalf("a stalled body held the connection for %s", waited)
	}

	expectError(t, h.data(token, "GET", "/v1/sandboxes/"+id+"/manifest", nil), 502, "UPSTREAM_UNCLEAR")
}

// the transfer role removes headers named by Connection, every Proxy-* and the client's forwarding headers.
func TestTransferRemovesConnectionAndForwardingHeaders(t *testing.T) {
	seen := make(chan http.Header, 1)
	drive := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		seen <- request.Header.Clone()
		writer.Write([]byte("ok"))
	}))
	defer drive.Close()
	directory := t.TempDir()
	os.WriteFile(filepath.Join(directory, "alpha"), []byte("alpha-credential\n"), 0o600)
	tenants, err := parseTenantFile([]byte("apiVersion: v1\nissuer: sandbox.test\npools: {default: {service: runner.svc}}\ntenants:\n" +
		"  - id: alpha\n    pools: [default]\n    keys: [{id: alphakey0001, sha256: " + strings.Repeat("a", 64) + ", scopes: [sandboxes:create]}]\n" +
		"    drive: {upstream: \"" + drive.URL + "\", credentialFile: " + filepath.Join(directory, "alpha") + "}\n"))
	if err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, harnessOptions{})
	broker := newBroker(Config{Roles: map[string]bool{"transfer": true}, APIURL: "http://api.invalid"}, tenants, h.keys.ring, nil, nil, &syncBuffer{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := broker.loadCredentials(); err != nil {
		t.Fatal(err)
	}
	injectFeed(broker, feedBinding{Tenant: "alpha", SandboxID: "sbx_one", Generation: 1, RevokedBefore: 1})
	transfer := httptest.NewServer(broker.transferHandler())
	defer transfer.Close()
	now := time.Now()
	token := h.signer.sign(Claims{Audience: AudienceTransfer, Subject: "sbx_one", Tenant: "alpha", Gen: 1, Scopes: []string{"transfer"}, ExpiresAt: now.Add(time.Hour).Unix()}, now)
	proxyURL, _ := url.Parse(transfer.URL)
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}}
	request, _ := http.NewRequest("GET", drive.URL+"/drive-content/workingCopies/blobs/abc", nil)
	request.Header.Set("X-Transfer-Token", token)
	request.Header.Set("Connection", "X-Custom-Hop")
	request.Header.Set("X-Custom-Hop", "1")
	request.Header.Set("Proxy-Foo", "1")
	request.Header.Set("X-Forwarded-Host", "evil.test")
	request.Header.Set("X-Forwarded-Proto", "https")
	request.Header.Set("X-Real-Ip", "1.2.3.4")
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 200 {
		t.Fatalf("transfer: %d", response.StatusCode)
	}
	header := <-seen
	for _, name := range []string{"X-Custom-Hop", "Proxy-Foo", "X-Forwarded-Host", "X-Forwarded-Proto", "X-Real-Ip"} {
		if header.Get(name) != "" {
			t.Errorf("%s reached the drive", name)
		}
	}
}

func countLocks(broker *Broker) int {
	return broker.locks.size()
}

// restoreState is always in the create and get answers, also when the runner's status does not carry it (then
// from the runner's older restored flag: true → running, none otherwise).
func TestRestoreStateIsAlwaysAnswered(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	id, _ := h.create("alpha", "ws-always")
	runner := h.runners[0]
	runner.mutex.Lock()
	runner.restoreState = ""
	runner.mutex.Unlock()
	if got := h.control("alpha", "GET", "/v1/sandboxes/"+id, nil); got.body["restoreState"] != "none" {
		t.Fatalf("get without the runner's field: %s", got.raw)
	}
	if again := h.control("alpha", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "ws-always"}); again.body["created"] != false || again.body["restoreState"] != "none" {
		t.Fatalf("created:false without the runner's field: %s", again.raw)
	}
	restored := true
	runner.mutex.Lock()
	runner.sandbox.Restored = &restored
	runner.mutex.Unlock()
	if got := h.control("alpha", "GET", "/v1/sandboxes/"+id, nil); got.body["restoreState"] != "running" {
		t.Fatalf("get with restored:true only: %s", got.raw)
	}
}

// Runner lane: an extension carries the new transfer token together with the ledger's generation and the new receipt;
// a runner's 410 on PATCH is SANDBOX_GONE at once.
func TestExtensionSendsTheGenerationWithTheTransfer(t *testing.T) {
	directory := t.TempDir()
	os.WriteFile(filepath.Join(directory, "alpha"), []byte("alpha-credential\n"), 0o600)
	h := newHarness(t, harnessOptions{
		tenantYAML: func(keys map[string]testKey) string {
			return strings.Replace(defaultTenants(keys), "    audit: {commandText: hash}\n",
				"    audit: {commandText: hash}\n    drive: {upstream: \"http://drive.invalid:8080\", credentialFile: "+filepath.Join(directory, "alpha")+"}\n", 1)
		},
		config: func(config *Config) { config.TransferURL = "http://transfer.invalid:8090" },
	})
	created := h.control("alpha", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "ws-gen", "maxLifetimeSeconds": 3600})
	id := created.body["sandboxId"].(string)
	runner := h.runners[0]
	if revoked := h.control("alpha", "POST", "/v1/sandboxes/"+id+"/token", map[string]any{"revokeOlder": true}); revoked.status != 200 {
		t.Fatalf("revokeOlder: %d %s", revoked.status, revoked.raw)
	}
	got := h.control("alpha", "PATCH", "/v1/sandboxes/"+id, map[string]any{"extendLifetimeSeconds": 60})
	if got.status != 200 {
		t.Fatalf("extension: %d %s", got.status, got.raw)
	}
	runner.mutex.Lock()
	last := runner.patches[len(runner.patches)-1]
	version := runner.receiptVersion
	runner.mutex.Unlock()
	if last.Transfer == nil || last.Generation == nil || *last.Generation != 2 || last.Receipt == "" || version != 3 {
		t.Fatalf("last PATCH: %+v (receipt version %d)", last, version)
	}
	runner.mutex.Lock()
	runner.released[id], runner.sandbox, runner.state = true, nil, RunnerIdle
	runner.mutex.Unlock()
	expectError(t, h.control("alpha", "PATCH", "/v1/sandboxes/"+id, map[string]any{"extendLifetimeSeconds": 60}), 410, "SANDBOX_GONE")
	if h.broker.table.sandbox(id) != nil {
		t.Fatal("the table still holds the sandbox after the runner's 410")
	}
}

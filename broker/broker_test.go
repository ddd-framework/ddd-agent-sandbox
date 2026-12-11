package main

// Unit tests of the broker: keys, scopes, tenant filter on every route, allocation over busy runners, waiting for
// capacity, quota, rate limit, route allow-list, header removal, 404 then 410, rotation with two key ids, plus the
// transfer role and the audit line.

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestKeyParsingAndConstantTimeCompare(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	tenants := h.broker.tenantFile()
	now := time.Now()
	valid := h.apiKeys["alpha"].value
	if key, err := tenants.authenticateKey(valid, nil, now); err != nil || key.tenant.ID != "alpha" {
		t.Fatalf("valid key refused: %v", err)
	}
	wrongSecret := valid[:len(valid)-1] + map[bool]string{true: "A", false: "B"}[valid[len(valid)-1] != 'A']
	for name, presented := range map[string]string{
		"empty": "", "no prefix": strings.TrimPrefix(valid, "sbk_"), "short": valid[:40], "wrong secret": wrongSecret,
		"unknown id": "sbk_zzzzzzzzzzzz_" + valid[17:], "bad id chars": "sbk_ALPHAKEY0001_" + valid[17:],
	} {
		if _, err := tenants.authenticateKey(presented, nil, now); err == nil || err.Code != "UNAUTHENTICATED" {
			t.Errorf("%s: want UNAUTHENTICATED, got %v", name, err)
		}
	}
	if id, ok := parseAPIKeyID(valid); !ok || id != "alphakey0001" {
		t.Fatalf("parseAPIKeyID: %q %v", id, ok)
	}
	expectError(t, h.call("GET", "/v1/me", nil, nil), 401, "UNAUTHENTICATED")
	me := h.control("alpha", "GET", "/v1/me", nil)
	if me.status != 200 || me.body["tenant"] != "alpha" || me.body["keyId"] != "alphakey0001" {
		t.Fatalf("/v1/me: %d %s", me.status, me.raw)
	}
	waitAudit(t, h.audit, func(record auditRecord) bool { return record.Route == "GET /v1/me" && record.Status == 200 })
	if strings.Contains(h.audit.String(), valid) {
		t.Fatal("the audit log holds an API key")
	}
}

func TestKeyExpiryAndSourceRanges(t *testing.T) {
	expired, ranged := makeTestKey("expiredkey01"), makeTestKey("rangedkey001")
	tenants, err := parseTenantFile([]byte(`apiVersion: v1
issuer: x
pools: {default: {service: runner.svc}}
tenants:
  - id: alpha
    pools: [default]
    keys:
      - {id: expiredkey01, sha256: ` + expired.hash + `, scopes: [sandboxes:read], expiresAt: "2020-01-01T00:00:00Z"}
      - id: rangedkey001
        sha256: ` + ranged.hash + `
        scopes: [sandboxes:read]
        sourceRanges: [10.0.0.0/8]
`))
	if err != nil {
		t.Fatal(err)
	}
	if _, apiErr := tenants.authenticateKey(expired.value, nil, time.Now()); apiErr == nil || apiErr.Code != "KEY_EXPIRED" {
		t.Fatalf("want KEY_EXPIRED, got %v", apiErr)
	}
	if _, apiErr := tenants.authenticateKey(ranged.value, net.ParseIP("192.168.1.1"), time.Now()); apiErr == nil || apiErr.Code != "SOURCE_NOT_ALLOWED" {
		t.Fatalf("want SOURCE_NOT_ALLOWED, got %v", apiErr)
	}
	if _, apiErr := tenants.authenticateKey(ranged.value, net.ParseIP("10.1.2.3"), time.Now()); apiErr != nil {
		t.Fatalf("in range refused: %v", apiErr)
	}
}

func TestScopes(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	id, _ := h.create("alpha", "space-1")
	expectError(t, h.control("reader", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "space-2"}), 403, "FORBIDDEN")
	expectError(t, h.control("reader", "DELETE", "/v1/sandboxes/"+id, nil), 403, "FORBIDDEN")
	expectError(t, h.control("reader", "POST", "/v1/sandboxes/"+id+"/token", nil), 403, "FORBIDDEN")
	expectError(t, h.control("reader", "GET", "/v1/sandboxes/"+id+"/processes", nil), 403, "FORBIDDEN")
	if listed := h.control("reader", "GET", "/v1/sandboxes", nil); listed.status != 200 || len(listed.body["sandboxes"].([]any)) != 1 {
		t.Fatalf("reader list: %d %s", listed.status, listed.raw)
	}
	// data token scopes: a read token cannot exec
	minted := h.control("alpha", "POST", "/v1/sandboxes/"+id+"/token", map[string]any{"scope": []string{"read"}})
	readToken := minted.body["token"].(string)
	expectError(t, h.data(readToken, "POST", "/v1/sandboxes/"+id+"/execs", map[string]any{"command": "ls"}), 403, "FORBIDDEN")
	if got := h.data(readToken, "GET", "/v1/sandboxes/"+id+"/manifest", nil); got.status != 200 {
		t.Fatalf("read token on manifest: %d %s", got.status, got.raw)
	}
	expectError(t, h.control("alpha", "POST", "/v1/sandboxes/"+id+"/token", map[string]any{"scope": []string{"read", "exec"}}), 400, "INVALID_BODY")
}

func TestTenantFilterOnEveryRoute(t *testing.T) {
	h := newHarness(t, harnessOptions{runners: 2})
	alphaID, alphaToken := h.create("alpha", "space-1")
	betaID, betaToken := h.create("beta", "space-1")
	if alphaID == betaID {
		t.Fatal("two tenants share a sandbox")
	}
	base := "/v1/sandboxes/" + alphaID
	for _, probe := range []struct{ method, path string }{
		{"GET", base}, {"PATCH", base}, {"DELETE", base}, {"POST", base + "/token"},
		{"GET", base + "/processes"}, {"GET", base + "/events"}, {"GET", base + "/history"}, {"GET", base + "/disk"},
	} {
		var body any
		if probe.method == "PATCH" {
			body = map[string]any{"idleTimeoutSeconds": 120}
		}
		expectError(t, h.control("beta", probe.method, probe.path, body), 404, "SANDBOX_NOT_FOUND")
	}
	listed := h.control("beta", "GET", "/v1/sandboxes", nil)
	for _, item := range listed.body["sandboxes"].([]any) {
		if item.(map[string]any)["sandboxId"] == alphaID {
			t.Fatal("beta's list shows alpha's sandbox")
		}
	}
	// a workspace key of the same name in another tenant is another sandbox
	if again := h.control("beta", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "space-1"}); again.body["sandboxId"] != betaID {
		t.Fatalf("beta's own key: %s", again.raw)
	}
	// data plane: beta's token on alpha's sandbox
	expectError(t, h.data(betaToken, "GET", base+"/manifest", nil), 404, "SANDBOX_NOT_FOUND")
	// a token claiming alpha's sandbox but minted for beta's tenant
	forged := h.signer.sign(Claims{Audience: AudienceData, Subject: alphaID, Tenant: "beta", Gen: 1, Scopes: []string{"files"},
		ExpiresAt: time.Now().Add(time.Hour).Unix()}, time.Now())
	expectError(t, h.data(forged, "GET", base+"/manifest", nil), 404, "SANDBOX_NOT_FOUND")
	if got := h.data(alphaToken, "GET", base+"/manifest", nil); got.status != 200 {
		t.Fatalf("own token: %d %s", got.status, got.raw)
	}
	// alpha's quota does not count beta's sandbox
	me := h.control("alpha", "GET", "/v1/me", nil)
	if me.body["usage"].(map[string]any)["liveSandboxes"].(float64) != 1 {
		t.Fatalf("usage: %s", me.raw)
	}
}

func TestCreateAnswerAndWorkspaceKey(t *testing.T) {
	h := newHarness(t, harnessOptions{runners: 2, config: func(config *Config) { config.PublicURL = "https://sandbox.example" }})
	created := h.control("alpha", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "space-7", "env": map[string]string{"API_TOKEN": "s3cret-value"},
		"metadata": map[string]string{"conversation": "12"}})
	if created.status != 201 || created.body["created"] != true || created.body["state"] != "ready" {
		t.Fatalf("create: %d %s", created.status, created.raw)
	}
	id := created.body["sandboxId"].(string)
	if created.body["url"] != "https://sandbox.example/v1/sandboxes/"+id || created.body["uid"].(float64) != 1001 ||
		created.body["workspace"] != "/workspace" || created.body["runner"].(map[string]any)["contractVersion"] != "0.7.0-test" {
		t.Fatalf("create answer: %s", created.raw)
	}
	claims, err := h.verifier.verify(created.body["token"].(string), AudienceData, time.Now())
	if err != nil || claims.Subject != id || claims.Tenant != "alpha" || claims.Gen != 1 || len(claims.Scopes) != 3 || claims.ID == "" {
		t.Fatalf("token: %+v %v", claims, err)
	}
	again := h.control("alpha", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "space-7"})
	if again.status != 200 || again.body["created"] != false || again.body["sandboxId"] != id {
		t.Fatalf("live key: %d %s", again.status, again.raw)
	}
	expectError(t, h.control("alpha", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "space-7", "ifExists": "fail"}), 409, "WORKSPACE_ACTIVE")
	expectError(t, h.control("alpha", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "../x"}), 400, "INVALID_WORKSPACE_KEY")
	expectError(t, h.control("alpha", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "a", "env": map[string]string{"LD_PRELOAD": "x"}}), 400, "INVALID_ENV")
	expectError(t, h.control("alpha", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "a", "unknown": 1}), 400, "INVALID_BODY")
	expectError(t, h.control("alpha", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "a", "idleTimeoutSeconds": 99999}), 400, "INVALID_LIMITS")
	expectError(t, h.control("alpha", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "a", "pool": "other"}), 403, "POOL_NOT_ALLOWED")
	expectError(t, h.control("alpha", "POST", "/v1/sandboxes", strings.Repeat(" ", createBodyLimit+1)), 413, "BODY_TOO_LARGE")
	// the bind carried env, tenant, limits; the audit never shows the env value
	bind := h.runners[0].binds
	if len(bind) == 0 {
		bind = h.runners[1].binds
	}
	if bind[0].Env["API_TOKEN"] != "s3cret-value" || bind[0].Tenant != "alpha" || *bind[0].Limits.MaxExecSeconds != 1800 {
		t.Fatalf("bind body: %+v", bind[0])
	}
	waitAudit(t, h.audit, func(record auditRecord) bool { return record.Route == "POST /v1/sandboxes" && record.Status == 201 })
	if strings.Contains(h.audit.String(), "s3cret-value") || strings.Contains(h.audit.String(), created.body["token"].(string)) {
		t.Fatal("the audit log holds an env value or a token")
	}
	// list, get, patch, delete, second delete
	if got := h.control("alpha", "GET", "/v1/sandboxes/"+id, nil); got.status != 200 || got.body["metadata"].(map[string]any)["conversation"] != "12" {
		t.Fatalf("get: %s", got.raw)
	}
	if listed := h.control("alpha", "GET", "/v1/sandboxes?workspaceKey=space-7", nil); len(listed.body["sandboxes"].([]any)) != 1 {
		t.Fatalf("list by key: %s", listed.raw)
	}
	patched := h.control("alpha", "PATCH", "/v1/sandboxes/"+id, map[string]any{"idleTimeoutSeconds": 1200, "extendLifetimeSeconds": 0})
	expectError(t, patched, 400, "INVALID_LIMITS")
	patched = h.control("alpha", "PATCH", "/v1/sandboxes/"+id, map[string]any{"idleTimeoutSeconds": 1200})
	if patched.status != 200 || patched.body["idleTimeoutSeconds"].(float64) != 1200 {
		t.Fatalf("patch: %d %s", patched.status, patched.raw)
	}
	expectError(t, h.control("alpha", "PATCH", "/v1/sandboxes/"+id, map[string]any{"extendLifetimeSeconds": 3600}), 400, "INVALID_LIMITS")
	if inspected := h.control("alpha", "GET", "/v1/sandboxes/"+id+"/history?limit=5", nil); inspected.status != 200 || inspected.body["kind"] != "execs" || inspected.body["limit"] != "5" {
		t.Fatalf("inspect history: %s", inspected.raw)
	}
	released := h.control("alpha", "DELETE", "/v1/sandboxes/"+id, nil)
	if released.status != 200 || released.body["released"] != true {
		t.Fatalf("delete: %s", released.raw)
	}
	expectError(t, h.control("alpha", "DELETE", "/v1/sandboxes/"+id, nil), 410, "SANDBOX_GONE")
	if !strings.Contains(h.audit.String(), `"event":"released"`) || !strings.Contains(h.audit.String(), `"event":"created"`) {
		t.Fatal("lifecycle lines missing")
	}
}

func TestAllocationSkipsBusyRunners(t *testing.T) {
	h := newHarness(t, harnessOptions{runners: 3})
	// runner 0 says idle in its status but refuses every bind (a race with another replica); runner 1 is busy
	h.runners[0].refuseBind = true
	h.create("beta", "occupy")
	occupied := 0
	for _, runner := range h.runners {
		if runner.sandbox != nil {
			occupied++
		}
	}
	if occupied != 1 {
		t.Fatalf("first create bound %d runners", occupied)
	}
	h.broker.table.refresh(context.Background())
	id, _ := h.create("alpha", "space-1")
	holders := 0
	for _, runner := range h.runners {
		if runner.sandbox != nil {
			holders++
		}
		if runner.sandbox != nil && runner == h.runners[0] {
			t.Fatal("the refusing runner holds a sandbox")
		}
	}
	if holders != 2 || h.broker.table.sandbox(id) == nil {
		t.Fatalf("second create: %d holders", holders)
	}
	// all three taken now (one refuses): no capacity
	h.broker.table.refresh(context.Background())
	got := h.control("alpha", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "space-2"})
	expectError(t, got, 503, "CAPACITY_EXHAUSTED")
	if got.header.Get("Retry-After") == "" {
		t.Fatal("CAPACITY_EXHAUSTED without Retry-After")
	}
}

func TestWaitForCapacity(t *testing.T) {
	h := newHarness(t, harnessOptions{runners: 1})
	firstID, _ := h.create("alpha", "space-1")
	go func() {
		time.Sleep(600 * time.Millisecond)
		h.control("alpha", "DELETE", "/v1/sandboxes/"+firstID, nil)
	}()
	started := time.Now()
	got := h.control("alpha", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "space-2", "waitSeconds": 5})
	if got.status != 201 {
		t.Fatalf("wait for capacity: %d %s", got.status, got.raw)
	}
	if waited := time.Since(started); waited < 500*time.Millisecond || waited > 4*time.Second {
		t.Fatalf("waited %s", waited)
	}
	started = time.Now()
	got = h.control("alpha", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "space-3", "waitSeconds": 1})
	expectError(t, got, 503, "CAPACITY_EXHAUSTED")
	if waited := time.Since(started); waited < 900*time.Millisecond {
		t.Fatalf("gave up after %s, before waitSeconds", waited)
	}
}

func TestQuota(t *testing.T) {
	h := newHarness(t, harnessOptions{runners: 3, tenantYAML: func(keys map[string]testKey) string {
		return strings.Replace(defaultTenants(keys), "liveSandboxes: 4", "liveSandboxes: 1", 1)
	}})
	h.create("alpha", "space-1")
	got := h.control("alpha", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "space-2"})
	expectError(t, got, 429, "TENANT_QUOTA_EXCEEDED")
	if got.header.Get("Retry-After") == "" {
		t.Fatal("no Retry-After")
	}
	// the live key itself still answers (no new sandbox), and beta is not limited by alpha's quota
	if again := h.control("alpha", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "space-1"}); again.status != 200 {
		t.Fatalf("live key under quota: %s", again.raw)
	}
	h.create("beta", "space-2")
}

func TestRateLimit(t *testing.T) {
	h := newHarness(t, harnessOptions{runners: 3, tenantYAML: func(keys map[string]testKey) string {
		return strings.Replace(defaultTenants(keys), "createPerMinute: 60", "createPerMinute: 2", 1)
	}})
	h.create("alpha", "space-1")
	h.create("alpha", "space-1")
	got := h.control("alpha", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "space-1"})
	expectError(t, got, 429, "RATE_LIMITED")
	for _, name := range []string{"Retry-After", "RateLimit-Limit", "RateLimit-Remaining", "RateLimit-Reset"} {
		if got.header.Get(name) == "" {
			t.Fatalf("missing %s", name)
		}
	}
	if got.header.Get("RateLimit-Limit") != "2" {
		t.Fatalf("RateLimit-Limit %s", got.header.Get("RateLimit-Limit"))
	}
	// reads use their own bucket
	if listed := h.control("alpha", "GET", "/v1/sandboxes", nil); listed.status != 200 {
		t.Fatalf("list after create limit: %d", listed.status)
	}
	// the bucket refills
	limiter := newRateLimiter()
	clock := time.Now()
	limiter.now = func() time.Time { return clock }
	limiter.take("k", 60)
	for range 59 {
		limiter.take("k", 60)
	}
	if limiter.take("k", 60).allowed {
		t.Fatal("bucket not empty after 60")
	}
	clock = clock.Add(time.Second)
	if !limiter.take("k", 60).allowed {
		t.Fatal("bucket did not refill")
	}
}

func TestEdgeRouteAllowList(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	id, token := h.create("alpha", "space-1")
	base := "/v1/sandboxes/" + id
	allowed := []struct{ method, path string }{
		{"POST", "/restore"}, {"GET", "/execs"}, {"GET", "/execs/ex_1"}, {"POST", "/execs/ex_1/continue"},
		{"POST", "/execs/ex_1/kill"}, {"GET", "/files?path=out"}, {"GET", "/manifest"}, {"GET", "/drive/status"},
		{"POST", "/drive/commit"}, {"POST", "/drive/pin"}, {"GET", "/drive/blobs/abc"},
	}
	for _, probe := range allowed {
		got := h.data(token, probe.method, base+probe.path, "{}")
		if got.status != 200 {
			t.Errorf("%s %s: %d %s", probe.method, probe.path, got.status, got.raw)
		}
	}
	calls := h.runners[0].dataCalls.Load()
	refused := []struct{ method, path string }{
		{"GET", "/healthz"}, {"GET", "/internal/v1/status"}, {"GET", "/v1/sessions"}, {"GET", base + "/processes2"},
		{"DELETE", base + "/execs/ex_1"}, {"POST", base + "/drive/delete"}, {"GET", base + "/files/../../internal/v1/status"},
		{"POST", base + "/manifest"}, {"GET", "/v1/sandboxes/" + id + "/execs/ex_1/events/more"}, {"GET", base + "/admin"},
		{"PUT", "/v1/sandboxes"},
	}
	for _, probe := range refused {
		path := probe.path
		if path == "/healthz" {
			path = base + "/healthz"
		}
		got := h.data(token, probe.method, path, nil)
		if got.status != 404 || got.body["error"] != "ROUTE_NOT_FOUND" {
			t.Errorf("%s %s: want 404 ROUTE_NOT_FOUND, got %d %s", probe.method, path, got.status, got.raw)
		}
	}
	if h.runners[0].dataCalls.Load() != calls {
		t.Fatal("a refused route reached the runner")
	}
	// an unchecked token never reaches the runner either
	expectError(t, h.data("not-a-token", "GET", base+"/manifest", nil), 401, "TOKEN_INVALID")
	expectError(t, h.call("GET", base+"/manifest", nil, nil), 401, "TOKEN_INVALID")
	// runner answers that are not about the sandbox pass unchanged
	got := h.data(token, "GET", base+"/files/missing.txt", nil)
	if got.status != 404 || got.body["error"] != "FILE_NOT_FOUND" {
		t.Fatalf("FILE_NOT_FOUND passthrough: %d %s", got.status, got.raw)
	}
}

func TestEdgeHeaderRemovalAndAudit(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	id, token := h.create("alpha", "space-1")
	got := h.data(token, "POST", "/v1/sandboxes/"+id+"/execs", map[string]any{"command": "echo very-secret-output"},
		"X-API-Key", h.apiKeys["alpha"].value, "X-Gateway-Token", "gw", "X-Sandbox-Tenant", "beta", "X-Sandbox-Id", "other",
		"X-Request-Id", "req-123", "X-Forwarded-For", "1.2.3.4", "Cookie", "a=b")
	if got.status != 201 || got.header.Get("X-Request-Id") != "req-123" {
		t.Fatalf("exec: %d %s", got.status, got.raw)
	}
	seen := h.runners[0].lastHeaders
	for _, name := range []string{"X-Api-Key", "X-Gateway-Token", "X-Sandbox-Tenant", "X-Sandbox-Id", "X-Forwarded-For", "Cookie"} {
		if seen.Get(name) != "" {
			t.Errorf("%s reached the runner", name)
		}
	}
	if seen.Get("Authorization") != "Bearer "+token || seen.Get("X-Request-Id") != "req-123" {
		t.Fatalf("token or request id not forwarded: %v", seen)
	}
	line := waitAudit(t, h.audit, byRoute("POST /v1/sandboxes/{id}/execs"))
	audit := h.audit.String()
	if strings.Contains(audit, "very-secret-output") || strings.Contains(audit, token) || strings.Contains(audit, h.apiKeys["alpha"].value) {
		t.Fatal("the audit line holds command text, a token or a key")
	}
	if line.CommandSHA256 == "" || line.ExecID != "ex_42" || line.Tenant != "alpha" || line.TokenID == "" || line.SandboxID != id ||
		line.Status != 201 || line.Role != "edge" || line.RequestID != "req-123" {
		t.Fatalf("audit line: %+v", line)
	}
	// file names appear as a hash only
	h.data(token, "GET", "/v1/sandboxes/"+id+"/files/private/plan.txt", nil)
	fileLine := waitAudit(t, h.audit, byRoute("GET /v1/sandboxes/{id}/files/{path...}"))
	if fileLine.PathSHA256 == "" {
		t.Fatal("the file route's line has no path hash")
	}
	if strings.Contains(h.audit.String(), "plan.txt") {
		t.Fatal("a file name reached the audit log")
	}
}

func TestEdgeBodyLimits(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	id, token := h.create("alpha", "space-1")
	// PUT without Content-Length (chunked)
	request, _ := http.NewRequest("PUT", h.server.URL+"/v1/sandboxes/"+id+"/files/out/a.bin", io.NopCloser(strings.NewReader("data")))
	request.Header.Set("Authorization", "Bearer "+token)
	request.ContentLength = -1
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode != 411 || !strings.Contains(string(body), "LENGTH_REQUIRED") {
		t.Fatalf("chunked PUT: %d %s", response.StatusCode, body)
	}
	if got := h.data(token, "PUT", "/v1/sandboxes/"+id+"/files/out/a.bin", "data"); got.status != 200 || got.body["bodyBytes"].(float64) != 4 {
		t.Fatalf("PUT with length: %d %s", got.status, got.raw)
	}
	big := `{"command":"` + strings.Repeat("x", mebibyte) + `"}`
	expectError(t, h.data(token, "POST", "/v1/sandboxes/"+id+"/execs", big), 413, "BODY_TOO_LARGE")
	expectError(t, h.data(token, "POST", "/v1/sandboxes/"+id+"/execs/ex_1/kill", strings.Repeat("x", 70<<10)), 413, "BODY_TOO_LARGE")
}

func TestEdgeStreamsUnbuffered(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	id, token := h.create("alpha", "space-1")
	request, _ := http.NewRequest("GET", h.server.URL+"/v1/sandboxes/"+id+"/execs/ex_1/events?after=0&waitSeconds=5", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	started := time.Now()
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	reader := bufio.NewReader(response.Body)
	first, err := reader.ReadString('\n')
	if err != nil || !strings.Contains(first, `"first"`) {
		t.Fatalf("first line: %q %v", first, err)
	}
	if elapsed := time.Since(started); elapsed > 300*time.Millisecond {
		t.Fatalf("first line arrived after %s: buffered", elapsed)
	}
	second, _ := reader.ReadString('\n')
	if !strings.Contains(second, `"end"`) || time.Since(started) < 350*time.Millisecond {
		t.Fatalf("second line: %q", second)
	}
	if response.Header.Get("X-Accel-Buffering") != "no" || response.Header.Get("Content-Type") != "application/x-ndjson" {
		t.Fatalf("stream headers: %v", response.Header)
	}
}

func TestReusedPodAddress404Then410(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	id, token := h.create("alpha", "space-1")
	if got := h.data(token, "GET", "/v1/sandboxes/"+id+"/manifest", nil); got.status != 200 {
		t.Fatalf("before: %d", got.status)
	}
	// the pod behind the address no longer holds the sandbox (replaced pod, same address); the table still says so
	h.runners[0].releaseOutOfBand()
	polls := h.runners[0].statusCalls.Load()
	got := h.data(token, "GET", "/v1/sandboxes/"+id+"/manifest", nil)
	expectError(t, got, 410, "SANDBOX_GONE")
	if h.runners[0].statusCalls.Load() <= polls {
		t.Fatal("the edge answered 410 without refreshing the table")
	}
	if h.broker.table.sandbox(id) != nil {
		t.Fatal("the table still holds the sandbox")
	}
	// a lost pod (connection refused): refresh, then 410
	h2 := newHarness(t, harnessOptions{})
	id2, token2 := h2.create("alpha", "space-1")
	h2.runners[0].data.Close()
	h2.runners[0].internal.Close()
	h2.broker.table.lostAfter = 0
	expectError(t, h2.data(token2, "GET", "/v1/sandboxes/"+id2+"/manifest", nil), 410, "SANDBOX_GONE")
}

func TestRunnerGonePassesThrough(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	id, token := h.create("alpha", "space-1")
	h.runners[0].mutex.Lock()
	h.runners[0].released[id] = true
	h.runners[0].mutex.Unlock()
	expectError2 := h.data(token, "GET", "/v1/sandboxes/"+id+"/manifest", nil)
	if expectError2.status != 410 || expectError2.body["error"] != "SANDBOX_GONE" {
		t.Fatalf("410 passthrough: %d %s", expectError2.status, expectError2.raw)
	}
}

func TestRevokeOlder(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	id, oldToken := h.create("alpha", "space-1")
	minted := h.control("alpha", "POST", "/v1/sandboxes/"+id+"/token", map[string]any{"revokeOlder": true, "ttlSeconds": 600})
	if minted.status != 200 || minted.body["generation"].(float64) != 2 {
		t.Fatalf("revokeOlder: %d %s", minted.status, minted.raw)
	}
	expectError(t, h.data(oldToken, "GET", "/v1/sandboxes/"+id+"/manifest", nil), 401, "TOKEN_INVALID")
	if got := h.data(minted.body["token"].(string), "GET", "/v1/sandboxes/"+id+"/manifest", nil); got.status != 200 {
		t.Fatalf("new token: %d %s", got.status, got.raw)
	}
	expectError(t, h.control("alpha", "POST", "/v1/sandboxes/"+id+"/token", map[string]any{"ttlSeconds": 10}), 400, "INVALID_LIMITS")
}

func TestTokenChecksAndRotationWithTwoKeyIDs(t *testing.T) {
	_, firstKey, _ := ed25519.GenerateKey(rand.Reader)
	_, secondKey, _ := ed25519.GenerateKey(rand.Reader)
	now := time.Now()
	first, second := newSigner("k1", firstKey, "iss"), newSigner("k2", secondKey, "iss")
	claims := Claims{Audience: AudienceData, Subject: "sbx_a", Tenant: "alpha", Gen: 1, Scopes: []string{"exec"}, ExpiresAt: now.Add(time.Hour).Unix()}
	oldToken := first.sign(claims, now)
	// phase 1: both key ids verify, k1 signs
	both := newVerifier("iss", map[string]ed25519.PublicKey{"k1": first.publicKey(), "k2": second.publicKey()})
	if _, err := both.verify(oldToken, AudienceData, now); err != nil {
		t.Fatalf("k1 token: %v", err)
	}
	// phase 2: k2 signs; old tokens still verify
	newToken := second.sign(claims, now)
	for _, token := range []string{oldToken, newToken} {
		if _, err := both.verify(token, AudienceData, now); err != nil {
			t.Fatalf("during rotation: %v", err)
		}
	}
	// phase 3: k1 removed
	onlySecond := newVerifier("iss", map[string]ed25519.PublicKey{"k2": second.publicKey()})
	if _, err := onlySecond.verify(oldToken, AudienceData, now); err != errTokenInvalid {
		t.Fatalf("k1 token after removal: %v", err)
	}
	if _, err := onlySecond.verify(newToken, AudienceData, now); err != nil {
		t.Fatalf("k2 token: %v", err)
	}
	// refusals
	parts := strings.Split(newToken, ".")
	none := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","kid":"k2"}`)) + "." + parts[1] + "."
	tampered := parts[0] + "." + base64.RawURLEncoding.EncodeToString([]byte(`{"iss":"iss","aud":"sandbox-data","sub":"sbx_b","tid":"alpha","exp":9999999999}`)) + "." + parts[2]
	expired := second.sign(Claims{Audience: AudienceData, Subject: "sbx_a", ExpiresAt: now.Add(-time.Minute).Unix()}, now.Add(-time.Hour))
	otherIssuer := newSigner("k2", secondKey, "elsewhere").sign(claims, now)
	for name, token := range map[string]string{"alg none": none, "tampered": tampered, "wrong issuer": otherIssuer, "garbage": "a.b.c", "empty": ""} {
		if _, err := onlySecond.verify(token, AudienceData, now); err != errTokenInvalid {
			t.Errorf("%s: want TOKEN_INVALID, got %v", name, err)
		}
	}
	if _, err := onlySecond.verify(newToken, AudienceTransfer, now); err != errTokenInvalid {
		t.Errorf("wrong audience: %v", err)
	}
	if _, err := onlySecond.verify(expired, AudienceData, now); err != errTokenExpired {
		t.Errorf("expired: %v", err)
	}
	// the public-keys file round trip (shared format with the runner)
	loaded, err := parsePublicKeys(encodePublicKeys(map[string]ed25519.PublicKey{"k1": first.publicKey(), "k2": second.publicKey()}))
	if err != nil || len(loaded) != 2 || !loaded["k2"].Equal(second.publicKey()) {
		t.Fatalf("public keys: %v", err)
	}
	// the broker verifies with the file's keys plus its own signing key
	directory := t.TempDir()
	os.WriteFile(filepath.Join(directory, "signing.pem"), encodePrivateKeyPEM(secondKey), 0o600)
	os.WriteFile(filepath.Join(directory, "public.json"), encodePublicKeys(map[string]ed25519.PublicKey{"k1": first.publicKey()}), 0o644)
	audienceKeys := writeAudienceKeys(t, directory)
	audienceKeys[AudienceData] = AudienceKeyConfig{SigningKeyFile: filepath.Join(directory, "signing.pem"), SigningKeyID: "k2",
		PublicKeysFile: filepath.Join(directory, "public.json")}
	ring, err := loadKeyRing(Config{Roles: map[string]bool{"api": true, "edge": true}, AudienceKeys: audienceKeys}, "iss")
	if err != nil || ring.signers[AudienceData].keyID != "k2" || len(ring.verifiers[AudienceData].keys) != 2 {
		t.Fatalf("loadKeyRing: %v", err)
	}
	if _, err := ring.verify(oldToken, AudienceData, now); err != nil {
		t.Fatalf("old kid after loadKeyRing: %v", err)
	}
	if _, err := ring.verify(oldToken, AudienceInternal, now); err == nil {
		t.Fatal("a data key verifies the internal audience")
	}
	// expired data token at the edge
	h := newHarness(t, harnessOptions{})
	id, _ := h.create("alpha", "space-1")
	stale := h.signer.sign(Claims{Audience: AudienceData, Subject: id, Tenant: "alpha", Gen: 1, Scopes: []string{"files"},
		ExpiresAt: time.Now().Add(-time.Minute).Unix()}, time.Now().Add(-time.Hour))
	expectError(t, h.data(stale, "GET", "/v1/sandboxes/"+id+"/manifest", nil), 401, "TOKEN_EXPIRED")
}

func TestTransfer(t *testing.T) {
	type seen struct {
		path, host, authorization, transferToken, driveToken, sandboxHeader string
		bodyBytes                                                           int64
	}
	requests := make(chan seen, 10)
	drive := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		size, _ := io.Copy(io.Discard, request.Body)
		requests <- seen{request.URL.Path, request.Host, request.Header.Get("Authorization"), request.Header.Get("X-Transfer-Token"),
			request.Header.Get("X-Drive-Token"), request.Header.Get("X-Sandbox-Tenant"), size}
		writer.Header().Set("ETag", `"etag-1"`)
		writer.Write([]byte("blob-bytes"))
	}))
	defer drive.Close()
	directory := t.TempDir()
	os.WriteFile(filepath.Join(directory, "alpha"), []byte("alpha-credential\n"), 0o600)
	tenantFile := `apiVersion: v1
issuer: sandbox.test
pools: {default: {service: runner.svc}}
tenants:
  - id: alpha
    pools: [default]
    keys: [{id: alphakey0001, sha256: ` + strings.Repeat("a", 64) + `, scopes: [sandboxes:create]}]
    drive: {upstream: "` + drive.URL + `", credentialFile: ` + filepath.Join(directory, "alpha") + `, hosts: [drive-a.test]}
  - id: beta
    pools: [default]
    keys: [{id: betakey00001, sha256: ` + strings.Repeat("b", 64) + `, scopes: [sandboxes:create]}]
`
	tenants, err := parseTenantFile([]byte(tenantFile))
	if err != nil {
		t.Fatal(err)
	}
	keys := newTestKeys(t, "sandbox.test")
	signer := ringSigner{keys.ring}
	audit := &syncBuffer{}
	broker := newBroker(Config{Roles: map[string]bool{"transfer": true}, APIURL: "http://api.invalid"}, tenants, keys.ring, nil, nil, audit, slog.New(slog.NewTextHandler(io.Discard, nil)))
	injectFeed(broker, feedBinding{Tenant: "alpha", SandboxID: "sbx_one", Generation: 1, RevokedBefore: 1}, feedBinding{Tenant: "beta", SandboxID: "sbx_two", Generation: 1, RevokedBefore: 1})
	if err := broker.loadCredentials(); err != nil {
		t.Fatal(err)
	}
	transfer := httptest.NewServer(broker.transferHandler())
	defer transfer.Close()
	proxyURL, _ := url.Parse(transfer.URL)
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}}
	now := time.Now()
	token := signer.sign(Claims{Audience: AudienceTransfer, Subject: "sbx_one", Tenant: "alpha", Gen: 1, Scopes: []string{"transfer"}, ExpiresAt: now.Add(time.Hour).Unix()}, now)
	send := func(method, target, transferToken string, body string) (int, string) {
		var reader io.Reader
		if body != "" {
			reader = strings.NewReader(body)
		}
		request, _ := http.NewRequest(method, target, reader)
		if transferToken != "" {
			request.Header.Set("X-Transfer-Token", transferToken)
		}
		request.Header.Set("X-Drive-Token", "wc-token")
		request.Header.Set("Authorization", "Bearer runner-must-not-pass")
		request.Header.Set("X-Sandbox-Tenant", "beta")
		response, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		content, _ := io.ReadAll(response.Body)
		return response.StatusCode, string(content)
	}
	_, drivePort, _ := net.SplitHostPort(strings.TrimPrefix(drive.URL, "http://"))
	good := "http://drive-a.test:" + drivePort + "/drive-content/workingCopies/blobs/abc"
	status, body := send("GET", good, token, "")
	if status != 200 || body != "blob-bytes" {
		t.Fatalf("GET: %d %s", status, body)
	}
	got := <-requests
	if got.authorization != "Bearer alpha-credential" || got.transferToken != "" || got.driveToken != "wc-token" ||
		got.host != "drive-a.test:"+drivePort || got.sandboxHeader != "" || got.path != "/drive-content/workingCopies/blobs/abc" {
		t.Fatalf("forwarded: %+v", got)
	}
	if status, _ := send("PUT", good, token, "0123456789"); status != 200 {
		t.Fatalf("PUT: %d", status)
	}
	if got := <-requests; got.bodyBytes != 10 {
		t.Fatalf("PUT body: %d", got.bodyBytes)
	}
	expired := signer.sign(Claims{Audience: AudienceTransfer, Subject: "sbx_one", Tenant: "alpha", ExpiresAt: now.Add(-time.Minute).Unix()}, now.Add(-time.Hour))
	dataToken := signer.sign(Claims{Audience: AudienceData, Subject: "sbx_one", Tenant: "alpha", ExpiresAt: now.Add(time.Hour).Unix()}, now)
	betaToken := signer.sign(Claims{Audience: AudienceTransfer, Subject: "sbx_two", Tenant: "beta", Gen: 1, ExpiresAt: now.Add(time.Hour).Unix()}, now)
	for name, probe := range map[string][3]string{
		"no token":        {"GET", good, ""},
		"expired":         {"GET", good, expired},
		"data audience":   {"GET", good, dataToken},
		"tenant no drive": {"GET", good, betaToken},
		"DELETE":          {"DELETE", good, token},
		"other path":      {"GET", "http://drive-a.test:" + drivePort + "/drive-content/deliveries?token=x", token},
		"dot segments":    {"GET", "http://drive-a.test:" + drivePort + "/drive-content/workingCopies/../system/status", token},
		"encoded slash":   {"GET", "http://drive-a.test:" + drivePort + "/drive-content/workingCopies/a%2F..%2F..%2Fsystem", token},
		"other host":      {"GET", "http://drive-b.test:" + drivePort + "/drive-content/workingCopies/blobs/abc", token},
		"prefix only":     {"GET", "http://drive-a.test:" + drivePort + "/drive-content/workingCopies/", token},
	} {
		if status, body := send(probe[0], probe[1], probe[2], ""); status != 403 {
			t.Errorf("%s: want 403, got %d %s", name, status, body)
		}
	}
	select {
	case leaked := <-requests:
		t.Fatalf("a refused request reached the drive: %+v", leaked)
	default:
	}
	// every probe above (2 forwarded, 10 refused) has its line before the negative check reads the buffer
	deadline := time.Now().Add(2 * time.Second)
	for len(auditLines(audit)) < 12 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if count := len(auditLines(audit)); count < 12 {
		t.Fatalf("transfer audit lines: %d of 12", count)
	}
	if strings.Contains(audit.String(), "alpha-credential") || strings.Contains(audit.String(), token) || strings.Contains(audit.String(), "wc-token") {
		t.Fatal("the audit log holds a credential or token")
	}
}

func TestTableKeepsAnUnreachableRunnerForAGrace(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	id, _ := h.create("alpha", "space-1")
	h.broker.table.refresh(context.Background())
	h.runners[0].internal.Close()
	h.broker.table.refresh(context.Background())
	if h.broker.table.sandbox(id) == nil {
		t.Fatal("one missed poll dropped the sandbox")
	}
	if idle := h.broker.table.idleRunners("default"); len(idle) != 0 {
		t.Fatal("an unreachable runner is offered for a bind")
	}
	h.broker.table.lostAfter = 0
	h.broker.table.refresh(context.Background())
	if h.broker.table.sandbox(id) != nil {
		t.Fatal("the sandbox outlived the grace")
	}
}

func TestPoolsHealthOpenAPIAndMetrics(t *testing.T) {
	h := newHarness(t, harnessOptions{runners: 2})
	h.create("alpha", "space-1")
	h.broker.table.refresh(context.Background())
	pools := h.control("alpha", "GET", "/v1/pools", nil)
	list := pools.body["pools"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["total"].(float64) != 2 || list[0].(map[string]any)["idle"].(float64) != 1 ||
		list[0].(map[string]any)["runtimeClass"] != "gvisor" {
		t.Fatalf("pools: %s", pools.raw)
	}
	if health := h.call("GET", "/healthz", nil, nil); health.status != 200 || health.body["status"] != "ok" {
		t.Fatalf("healthz: %s", health.raw)
	}
	for _, path := range []string{"/openapi.json", "/swagger.json"} {
		document := h.call("GET", path, nil, nil)
		if document.status != 200 || document.body["openapi"] != "3.1.0" {
			t.Fatalf("%s: %d", path, document.status)
		}
		paths := document.body["paths"].(map[string]any)
		for _, required := range []string{"/v1/sandboxes", "/v1/sandboxes/{id}", "/v1/sandboxes/{id}/token", "/v1/me", "/v1/pools",
			"/v1/sandboxes/{id}/execs/{execId}/events", "/v1/sandboxes/{id}/files/{path}"} {
			if paths[required] == nil {
				t.Errorf("%s misses %s", path, required)
			}
		}
		for name := range paths {
			if strings.Contains(name, "internal") || strings.Contains(name, "sessions") {
				t.Errorf("internal route %s in the document", name)
			}
		}
	}
	recorder := httptest.NewRecorder()
	h.broker.serveMetrics(recorder, httptest.NewRequest("GET", "/metrics", nil))
	metricsText := recorder.Body.String()
	for _, series := range []string{`sandbox_broker_live_sandboxes{tenant="alpha",pool="default"} 1`, `sandbox_broker_runners{pool="default",state="idle"} 1`,
		`sandbox_broker_creations_total{tenant="alpha",pool="default",created="true"} 1`, "sandbox_broker_requests_total"} {
		if !strings.Contains(metricsText, series) {
			t.Errorf("metrics miss %s:\n%s", series, metricsText)
		}
	}
	if strings.Contains(metricsText, "sbx_") {
		t.Error("metrics carry a sandbox id")
	}
}

// A create on a live workspace key mints a token of the bound generation and never raises it: the token of the
// first create stays valid (only POST …/token with revokeOlder raises the generation).
func TestCreatedFalseKeepsTheGeneration(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	id, firstToken := h.create("alpha", "space-1")
	again := h.control("alpha", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "space-1"})
	if again.status != 200 || again.body["created"] != false || again.body["sandboxId"] != id {
		t.Fatalf("live key: %d %s", again.status, again.raw)
	}
	secondToken := again.body["token"].(string)
	if secondToken == firstToken {
		t.Fatal("no fresh token")
	}
	for name, token := range map[string]string{"created:true": firstToken, "created:false": secondToken} {
		claims, err := h.verifier.verify(token, AudienceData, time.Now())
		if err != nil || claims.Gen != 1 {
			t.Fatalf("%s token: gen %v, %v", name, claims, err)
		}
		if got := h.data(token, "GET", "/v1/sandboxes/"+id+"/manifest", nil); got.status != 200 {
			t.Fatalf("%s token refused: %d %s", name, got.status, got.raw)
		}
	}
	h.runners[0].mutex.Lock()
	patches, generation := len(h.runners[0].patches), h.runners[0].sandbox.Generation
	h.runners[0].mutex.Unlock()
	if patches != 0 || generation != 1 {
		t.Fatalf("the runner's generation changed: %d patches, generation %d", patches, generation)
	}
	if entry := h.broker.table.sandbox(id); entry == nil || entry.View.Generation != 1 {
		t.Fatal("the table's generation changed")
	}
}

// A client that breaks off an event stream still gets its audit line (status as the runner answered, clientCanceled).
func TestAuditLineOfAnAbortedStream(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	id, token := h.create("alpha", "space-1")
	ctx, cancel := context.WithCancel(context.Background())
	request, _ := http.NewRequestWithContext(ctx, "GET", h.server.URL+"/v1/sandboxes/"+id+"/execs/ex_1/events?after=0&waitSeconds=5", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bufio.NewReader(response.Body).ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	cancel()
	response.Body.Close()
	line := waitAudit(t, h.audit, byRoute("GET /v1/sandboxes/{id}/execs/{execId}/events"))
	if line.Status != 200 || !line.CanceledByCli || line.ExecID != "ex_1" || line.TokenID == "" || line.BytesOut == 0 {
		t.Fatalf("aborted stream line: %+v", line)
	}
}

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// serviceRunner is a runner in service mode with its public and internal servers and a broker key.
type serviceRunner struct {
	*testRunner
	signer   *testSigner
	public   *httptest.Server
	internal *httptest.Server
}

func newServiceRunner(t *testing.T, mode string, adjust func(*Config)) *serviceRunner {
	t.Helper()
	tr := newTestRunner(t, func(config *Config) {
		config.APIMode = mode
		config.AuthIssuer = "sandbox.test"
		if adjust != nil {
			adjust(config)
		}
	})
	signer := newTestSigner(t, "k1")
	tr.runner.auth = newLegacyServiceAuth(signer.keySet(t))
	public := httptest.NewServer(PublicHandler(tr.runner))
	internal := httptest.NewServer(InternalHandler(tr.runner))
	t.Cleanup(public.Close)
	t.Cleanup(internal.Close)
	return &serviceRunner{testRunner: tr, signer: signer, public: public, internal: internal}
}

// do sends a request with a bearer token and answers status, JSON body and headers.
func (sr *serviceRunner) do(server *httptest.Server, method, path, token string, body any) (int, map[string]any, http.Header) {
	sr.t.Helper()
	var reader io.Reader
	switch value := body.(type) {
	case nil:
	case []byte:
		reader = bytes.NewReader(value)
	default:
		encoded, _ := json.Marshal(value)
		reader = bytes.NewReader(encoded)
	}
	request, _ := http.NewRequest(method, server.URL+path, reader)
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		sr.t.Fatal(err)
	}
	defer response.Body.Close()
	content, _ := io.ReadAll(response.Body)
	var answer map[string]any
	json.Unmarshal(content, &answer)
	return response.StatusCode, answer, response.Header
}

// current answers the effective configuration and the transfer client of the bound session, read under the lock.
func (sr *serviceRunner) current() (Config, *transferClient) {
	sr.runner.mutex.Lock()
	defer sr.runner.mutex.Unlock()
	if sr.runner.session == nil {
		return sr.runner.config, nil
	}
	return sr.runner.session.config, sr.runner.session.transfer
}

func (sr *serviceRunner) counted(values map[string]int64, key string) int64 {
	sr.runner.metrics.mutex.Lock()
	defer sr.runner.metrics.mutex.Unlock()
	return values[key]
}

func (sr *serviceRunner) internalToken() string {
	return sr.signer.token(AudienceInternal, "broker", func(claims map[string]any) { delete(claims, "scp") })
}

func (sr *serviceRunner) dataToken(sandbox string, adjust func(map[string]any)) string {
	return sr.signer.token(AudienceData, sandbox, adjust)
}

func (sr *serviceRunner) bind(body map[string]any) (int, map[string]any) {
	sr.t.Helper()
	status, answer, _ := sr.do(sr.internal, "POST", "/internal/v1/bind", sr.internalToken(), body)
	return status, answer
}

func (sr *serviceRunner) mustBind(sandbox string, extra map[string]any) map[string]any {
	sr.t.Helper()
	body := map[string]any{"sandboxId": sandbox, "tenant": "tenant-a", "workspaceKey": "space-" + sandbox}
	for key, value := range extra {
		body[key] = value
	}
	status, answer := sr.bind(body)
	if status != http.StatusCreated {
		sr.t.Fatalf("bind: %d %v", status, answer)
	}
	return answer
}

func TestServiceTokenChecksOnDataRoutes(t *testing.T) {
	sr := newServiceRunner(t, ModeService, nil)
	sr.mustBind("sbx_a", nil)
	manifest := "/v1/sandboxes/sbx_a/manifest"
	valid := sr.dataToken("sbx_a", nil)
	if status, answer, _ := sr.do(sr.public, "GET", manifest, valid, nil); status != 200 {
		t.Fatalf("valid token: %d %v", status, answer)
	}
	cases := []struct {
		name, method, path, token string
		status                    int
		code                      string
	}{
		{"no token", "GET", manifest, "", 401, "TOKEN_INVALID"},
		{"internal audience", "GET", manifest, sr.internalToken(), 401, "TOKEN_INVALID"},
		{"other key", "GET", manifest, newTestSigner(t, "k1").token(AudienceData, "sbx_a", nil), 401, "TOKEN_INVALID"},
		{"expired", "GET", manifest, sr.dataToken("sbx_a", func(c map[string]any) { c["exp"] = time.Now().Add(-time.Minute).Unix() }), 401, "TOKEN_EXPIRED"},
		{"token of another sandbox", "GET", manifest, sr.dataToken("sbx_b", nil), 404, "SANDBOX_NOT_FOUND"},
		{"token on another path", "GET", "/v1/sandboxes/sbx_b/manifest", valid, 404, "SANDBOX_NOT_FOUND"},
		{"unknown sandbox", "GET", "/v1/sandboxes/sbx_b/manifest", sr.dataToken("sbx_b", nil), 404, "SANDBOX_NOT_FOUND"},
		{"other tenant", "GET", manifest, sr.dataToken("sbx_a", func(c map[string]any) { c["tid"] = "tenant-b" }), 404, "SANDBOX_NOT_FOUND"},
		{"read scope writes", "PUT", "/v1/sandboxes/sbx_a/files/a.txt", sr.dataToken("sbx_a", func(c map[string]any) { c["scp"] = []string{ScopeRead} }), 403, "FORBIDDEN"},
		{"files scope runs", "POST", "/v1/sandboxes/sbx_a/execs", sr.dataToken("sbx_a", func(c map[string]any) { c["scp"] = []string{ScopeFiles} }), 403, "FORBIDDEN"},
		{"exec scope drives", "GET", "/v1/sandboxes/sbx_a/drive/status", sr.dataToken("sbx_a", func(c map[string]any) { c["scp"] = []string{ScopeExec} }), 403, "FORBIDDEN"},
		{"direct route", "GET", "/v1/sessions", valid, 404, "ROUTE_NOT_FOUND"},
		{"healthz leaves the public port", "GET", "/healthz", "", 404, "ROUTE_NOT_FOUND"},
		{"internal route on the public port", "GET", "/internal/v1/status", sr.internalToken(), 404, "ROUTE_NOT_FOUND"},
	}
	for _, testCase := range cases {
		status, answer, _ := sr.do(sr.public, testCase.method, testCase.path, testCase.token, []byte("x"))
		if status != testCase.status || answer["error"] != testCase.code {
			t.Errorf("%s: want %d %s, got %d %v", testCase.name, testCase.status, testCase.code, status, answer)
		}
	}
	// the read scope reads
	if status, _, _ := sr.do(sr.public, "GET", manifest, sr.dataToken("sbx_a", func(c map[string]any) { c["scp"] = []string{ScopeRead} }), nil); status != 200 {
		t.Fatalf("read scope on the manifest: %d", status)
	}

	// revokeOlder: the broker raises the generation, every older token stops at once
	status, view, _ := sr.do(sr.internal, "PATCH", "/internal/v1/sandboxes/sbx_a", sr.internalToken(), map[string]any{"generation": 2})
	if status != 200 || view["generation"].(float64) != 2 {
		t.Fatalf("patch generation: %d %v", status, view)
	}
	if status, answer, _ := sr.do(sr.public, "GET", manifest, valid, nil); status != 401 || answer["error"] != "TOKEN_INVALID" {
		t.Fatalf("old generation: %d %v", status, answer)
	}
	if status, _, _ := sr.do(sr.public, "GET", manifest, sr.dataToken("sbx_a", func(c map[string]any) { c["gen"] = 2 }), nil); status != 200 {
		t.Fatalf("current generation: %d", status)
	}
	// a lower generation never lowers it again
	sr.do(sr.internal, "PATCH", "/internal/v1/sandboxes/sbx_a", sr.internalToken(), map[string]any{"generation": 1})
	if status, _, _ := sr.do(sr.public, "GET", manifest, sr.dataToken("sbx_a", func(c map[string]any) { c["gen"] = 1 }), nil); status != 401 {
		t.Fatalf("generation went down: %d", status)
	}

	// after the release: 410, also for the internal routes of the sandbox
	if status, answer, _ := sr.do(sr.internal, "POST", "/internal/v1/sandboxes/sbx_a/release", sr.internalToken(), nil); status != 200 || answer["released"] != true {
		t.Fatalf("release: %d %v", status, answer)
	}
	token := sr.dataToken("sbx_a", func(c map[string]any) { c["gen"] = 2 })
	if status, answer, _ := sr.do(sr.public, "GET", manifest, token, nil); status != 410 || answer["error"] != "SANDBOX_GONE" {
		t.Fatalf("after release: %d %v", status, answer)
	}
	if status, _, _ := sr.do(sr.internal, "POST", "/internal/v1/sandboxes/sbx_a/release", sr.internalToken(), nil); status != 410 {
		t.Fatalf("second release: %d", status)
	}
	if status, _, _ := sr.do(sr.internal, "POST", "/internal/v1/sandboxes/sbx_never/release", sr.internalToken(), nil); status != 404 {
		t.Fatalf("release of an unknown sandbox: %d", status)
	}
	if got := sr.counted(sr.runner.metrics.tokenRefusals, "TOKEN_INVALID"); got == 0 {
		t.Fatal("token refusals are not counted")
	}
}

func TestServiceInternalRoutesNeedTheInternalAudience(t *testing.T) {
	sr := newServiceRunner(t, ModeService, nil)
	for name, token := range map[string]string{"none": "", "data audience": sr.dataToken("sbx_a", nil),
		"expired": sr.signer.token(AudienceInternal, "broker", func(c map[string]any) { c["exp"] = time.Now().Add(-time.Second).Unix() })} {
		for _, route := range []string{"/internal/v1/status", "/metrics", "/internal/v1/sessions"} {
			if status, _, _ := sr.do(sr.internal, "GET", route, token, nil); status != 401 {
				t.Errorf("%s on %s: %d", name, route, status)
			}
		}
		if status, _ := sr.statusBind(token); status != 401 {
			t.Errorf("%s on bind: %d", name, status)
		}
	}
	// the probes need no token
	if status, answer, _ := sr.do(sr.internal, "GET", "/healthz", "", nil); status != 200 || answer["state"] != StateIdle {
		t.Fatalf("internal healthz: %d %v", status, answer)
	}
	status, answer, _ := sr.do(sr.internal, "GET", "/internal/v1/status", sr.internalToken(), nil)
	if status != 200 || answer["state"] != StateIdle || answer["sandbox"] != nil {
		t.Fatalf("status idle: %d %v", status, answer)
	}
	sr.mustBind("sbx_a", map[string]any{"metadata": map[string]string{"conversation": "c1"}})
	status, answer, _ = sr.do(sr.internal, "GET", "/internal/v1/status", sr.internalToken(), nil)
	sandbox, _ := answer["sandbox"].(map[string]any)
	if status != 200 || answer["state"] != StateBusy || sandbox["sandboxId"] != "sbx_a" || sandbox["tenant"] != "tenant-a" ||
		sandbox["workspaceKey"] != "space-sbx_a" || sandbox["idleTimeoutSeconds"].(float64) != 900 {
		t.Fatalf("status bound: %d %v", status, answer)
	}
	// the administration reads moved to the internal port
	if status, answer, _ := sr.do(sr.internal, "GET", "/internal/v1/sandboxes/sbx_a/events", sr.internalToken(), nil); status != 200 || answer["events"] == nil {
		t.Fatalf("admin events: %d %v", status, answer)
	}
	if status, answer, _ := sr.do(sr.internal, "GET", "/internal/v1/sessions", sr.internalToken(), nil); status != 200 || len(answer["sessions"].([]any)) != 1 {
		t.Fatalf("admin sessions: %d %v", status, answer)
	}
	request, _ := http.NewRequest("GET", sr.internal.URL+"/metrics", nil)
	request.Header.Set("Authorization", "Bearer "+sr.internalToken())
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	content, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if !strings.Contains(string(content), `sandbox_runner_state{state="busy"} 1`) || !strings.Contains(string(content), "sandbox_runner_binds_total 1") {
		t.Fatalf("metrics: %s", content)
	}
}

func (sr *serviceRunner) statusBind(token string) (int, map[string]any) {
	status, answer, _ := sr.do(sr.internal, "POST", "/internal/v1/bind", token, map[string]any{"sandboxId": "sbx_x", "tenant": "tenant-a", "workspaceKey": "k"})
	return status, answer
}

func TestServiceBindIsAtomic(t *testing.T) {
	sr := newServiceRunner(t, ModeService, nil)
	const callers = 8
	statuses := make([]int, callers)
	var wait sync.WaitGroup
	start := make(chan struct{})
	for index := range callers {
		wait.Add(1)
		go func() {
			defer wait.Done()
			<-start
			status, _ := sr.bind(map[string]any{"sandboxId": "sbx_" + string(rune('a'+index)), "tenant": "tenant-a", "workspaceKey": "k"})
			statuses[index] = status
		}()
	}
	close(start)
	wait.Wait()
	won, busy := 0, 0
	for _, status := range statuses {
		switch status {
		case http.StatusCreated:
			won++
		case http.StatusServiceUnavailable:
			busy++
		}
	}
	if won != 1 || busy != callers-1 {
		t.Fatalf("concurrent binds: %v", statuses)
	}
	// a retry of the winning bind answers 200 created false; another sandbox stays refused
	bound := sr.runner.boundSession().ID
	status, answer := sr.bind(map[string]any{"sandboxId": bound, "tenant": "tenant-a", "workspaceKey": "k"})
	if status != http.StatusOK || answer["created"] != false {
		t.Fatalf("repeated bind: %d %v", status, answer)
	}
	if status, answer := sr.bind(map[string]any{"sandboxId": bound, "tenant": "tenant-b", "workspaceKey": "k"}); status != 503 || answer["error"] != "RUNNER_BUSY" {
		t.Fatalf("bind of another tenant: %d %v", status, answer)
	}
	for name, body := range map[string]map[string]any{
		"bad id":       {"sandboxId": "a/b", "tenant": "tenant-a", "workspaceKey": "k"},
		"bad tenant":   {"sandboxId": "sbx_z", "tenant": "T", "workspaceKey": "k"},
		"no key":       {"sandboxId": "sbx_z", "tenant": "tenant-a"},
		"bad env":      {"sandboxId": "sbx_z", "tenant": "tenant-a", "workspaceKey": "k", "env": map[string]string{"LD_PRELOAD": "x"}},
		"unknown":      {"sandboxId": "sbx_z", "tenant": "tenant-a", "workspaceKey": "k", "pool": "x"},
		"negative":     {"sandboxId": "sbx_z", "tenant": "tenant-a", "workspaceKey": "k", "idleTimeoutSeconds": -1},
		"bad transfer": {"sandboxId": "sbx_z", "tenant": "tenant-a", "workspaceKey": "k", "transfer": map[string]string{"url": "https://x", "token": "t"}},
		"no token":     {"sandboxId": "sbx_z", "tenant": "tenant-a", "workspaceKey": "k", "transfer": map[string]string{"url": "http://x:1"}},
		"network":      {"sandboxId": "sbx_z", "tenant": "tenant-a", "workspaceKey": "k", "network": map[string]string{"mode": "allowList"}},
		"past expiry":  {"sandboxId": "sbx_z", "tenant": "tenant-a", "workspaceKey": "k", "expiresAt": "2020-01-01T00:00:00Z"},
	} {
		if status, _ := sr.bind(body); status != 400 {
			t.Errorf("%s: %d", name, status)
		}
	}
}

func TestServiceBindLimitsAndTransfer(t *testing.T) {
	sr := newServiceRunner(t, ModeBoth, func(config *Config) {
		config.QuotaBytes = 1 << 30
		config.MemoryLimitBytes = 1 << 30
		config.ServiceMaxIdle = time.Hour
	})
	answer := sr.mustBind("sbx_a", map[string]any{
		"limits":             map[string]any{"workspaceBytes": 2 << 30, "memoryBytes": 256 << 20, "maxExecSeconds": 900},
		"idleTimeoutSeconds": 99999, "maxLifetimeSeconds": 600, "generation": 3,
		"transfer": map[string]string{"url": "http://transfer.test:8080", "token": "transfer-secret"},
		"network":  map[string]string{"mode": "none"},
		"env":      map[string]string{"TZ": "Europe/Berlin"},
	})
	limits := answer["limits"].(map[string]any)
	if limits["workspaceBytes"].(float64) != 1<<30 || limits["memoryBytes"].(float64) != 256<<20 ||
		limits["maxExecSeconds"].(float64) != 900 || limits["maxJobSeconds"].(float64) != 900 {
		t.Fatalf("limits: %v", limits)
	}
	if answer["idleTimeoutSeconds"].(float64) != 3600 || answer["generation"].(float64) != 3 {
		t.Fatalf("idle ceiling or generation: %v", answer)
	}
	expires, _ := time.Parse(time.RFC3339, answer["expiresAt"].(string))
	if until := time.Until(expires); until < 590*time.Second || until > 610*time.Second {
		t.Fatalf("expiresAt: %v", answer["expiresAt"])
	}
	if !answer["runner"].(map[string]any)["capabilities"].(map[string]any)["transfer"].(bool) {
		t.Fatalf("transfer capability: %v", answer["runner"])
	}
	// the transfer token lives in the runner's memory only: not in the session's environment
	session := sr.runner.boundSession()
	config, transfer := sr.current()
	if transfer == nil || transfer.token != "transfer-secret" {
		t.Fatal("the bind's transfer client is not in place")
	}
	for _, entry := range session.env {
		if strings.Contains(entry, "transfer-secret") {
			t.Fatal("the transfer token reached the session environment")
		}
	}
	// PATCH with a fresh transfer token keeps the address
	if status, _, _ := sr.do(sr.internal, "PATCH", "/internal/v1/sandboxes/sbx_a", sr.internalToken(), map[string]any{"transfer": map[string]string{"token": "fresh"}}); status != 200 {
		t.Fatalf("patch transfer: %d", status)
	}
	if _, transfer := sr.current(); transfer.token != "fresh" || transfer.proxy.Host != "transfer.test:8080" {
		t.Fatalf("patched transfer client: %v", transfer.proxy)
	}
	// a foreground exec may take up to the sandbox's ceiling, never the 180 s of direct mode only
	if config.MaxTimeout != 900*time.Second {
		t.Fatalf("foreground ceiling: %v", config.MaxTimeout)
	}
	if status, _, _ := sr.do(sr.internal, "POST", "/internal/v1/sandboxes/sbx_a/release", sr.internalToken(), nil); status != 200 {
		t.Fatalf("release: %d", status)
	}
	// mode both: a direct claim afterwards runs with the pod's limits and without the bind's transfer client
	direct := sr.claim("direct-space")
	if config, transfer := sr.current(); transfer != nil || config.MaxTimeout != sr.runner.config.MaxTimeout || config.QuotaBytes != 1<<30 {
		t.Fatal("a direct claim kept the limits or the transfer client of the sandbox")
	}
	status, view, _ := sr.do(sr.internal, "GET", "/internal/v1/status", sr.internalToken(), nil)
	if status != 200 || view["directSession"] != true || view["sandbox"] != nil {
		t.Fatalf("status with a direct session: %v", view)
	}
	if status, answer := sr.bind(map[string]any{"sandboxId": "sbx_b", "tenant": "tenant-a", "workspaceKey": "k"}); status != 503 {
		t.Fatalf("bind beside a direct session: %d %v", status, answer)
	}
	sr.call("DELETE", "/v1/sessions/"+direct, nil)
}

func TestServiceRestoreOnce(t *testing.T) {
	sr := newServiceRunner(t, ModeService, nil)
	sr.mustBind("sbx_a", nil)
	token := sr.dataToken("sbx_a", nil)
	restore := "/v1/sandboxes/sbx_a/restore"
	if status, answer, _ := sr.do(sr.public, "POST", restore, token, map[string]any{"files": []map[string]any{{"path": "../x", "contentBase64": ""}}}); status != 400 || answer["error"] != "PATH_REFUSED" {
		t.Fatalf("refused path: %d %v", status, answer)
	}
	if status, answer, _ := sr.do(sr.public, "POST", restore, token, map[string]any{"mode": "legacy"}); status != 400 || answer["error"] != "INVALID_MODE" {
		t.Fatalf("legacy mode: %d %v", status, answer)
	}
	status, answer, _ := sr.do(sr.public, "POST", restore, token, map[string]any{"files": []map[string]any{{"path": "in/a.txt", "contentBase64": "aGVsbG8="}}})
	if status != 200 || answer["restoredFiles"].(float64) != 1 || answer["mode"] != "files" {
		t.Fatalf("restore: %d %v", status, answer)
	}
	if status, answer, _ := sr.do(sr.public, "POST", restore, token, map[string]any{}); status != 409 || answer["error"] != "ALREADY_RESTORED" {
		t.Fatalf("second restore: %d %v", status, answer)
	}
	request, _ := http.NewRequest("GET", sr.public.URL+"/v1/sandboxes/sbx_a/files/in/a.txt", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	content, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode != 200 || string(content) != "hello" {
		t.Fatalf("restored file: %d %q", response.StatusCode, content)
	}
	// a restore that fails while writing releases the sandbox (410 afterwards)
	sr.do(sr.internal, "POST", "/internal/v1/sandboxes/sbx_a/release", sr.internalToken(), nil)
	sr.mustBind("sbx_b", nil)
	tokenB := sr.dataToken("sbx_b", nil)
	if status, _, _ := sr.do(sr.public, "POST", "/v1/sandboxes/sbx_b/restore", tokenB, map[string]any{"files": []map[string]any{{"path": "a", "contentBase64": "", "mode": "9999"}}}); status != 400 {
		t.Fatalf("failing restore: %d", status)
	}
	if status, _, _ := sr.do(sr.public, "GET", "/v1/sandboxes/sbx_b/manifest", tokenB, nil); status != 410 {
		t.Fatalf("after a failed restore: %d", status)
	}
}

func TestServiceIdleAndDeadline(t *testing.T) {
	sr := newServiceRunner(t, ModeService, nil)
	// idle: no call for the idle timeout and nothing running releases it
	sr.mustBind("sbx_idle", map[string]any{"idleTimeoutSeconds": 1})
	session := sr.runner.boundSession()
	job, err := session.StartJob("default", "sleep 30", "", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	session.lastActivity.Store(time.Now().Add(-time.Hour).UnixNano())
	sr.runner.ReapIdle()
	if sr.runner.boundSession() == nil {
		t.Fatal("a running job must count as activity")
	}
	job.Kill(JobKilled)
	<-job.done
	session.lastActivity.Store(time.Now().Add(-time.Hour).UnixNano())
	sr.runner.ReapIdle()
	if sr.runner.boundSession() != nil || sr.runner.State() != StateIdle {
		t.Fatal("the idle sandbox was not released")
	}
	if status, answer, _ := sr.do(sr.public, "GET", "/v1/sandboxes/sbx_idle/manifest", sr.dataToken("sbx_idle", nil), nil); status != 410 {
		t.Fatalf("after the idle release: %d %v", status, answer)
	}

	// deadline: released at the hard deadline even while a job runs and calls come in
	sr.mustBind("sbx_deadline", map[string]any{"maxLifetimeSeconds": 1})
	session = sr.runner.boundSession()
	if _, err := session.StartJob("default", "sleep 30", "", time.Minute); err != nil {
		t.Fatal(err)
	}
	sr.runner.ReapIdle()
	if sr.runner.boundSession() == nil {
		t.Fatal("released before the deadline")
	}
	time.Sleep(1100 * time.Millisecond)
	session.touch()
	sr.runner.ReapIdle()
	if sr.runner.boundSession() != nil {
		t.Fatal("the deadline did not release the sandbox")
	}
	if sr.counted(sr.runner.metrics.releases, "deadline") != 1 || sr.counted(sr.runner.metrics.releases, "idle") != 1 {
		t.Fatalf("release reasons: %v", sr.runner.metrics.releases)
	}

	// PATCH extends the deadline, never past the ceiling from the bind
	sr.mustBind("sbx_patch", map[string]any{"expiresAt": time.Now().Add(time.Minute).UTC().Format(time.RFC3339)})
	status, view, _ := sr.do(sr.internal, "PATCH", "/internal/v1/sandboxes/sbx_patch", sr.internalToken(),
		map[string]any{"extendLifetimeSeconds": 60, "idleTimeoutSeconds": 120})
	expires, _ := time.Parse(time.RFC3339, view["expiresAt"].(string))
	if status != 200 || time.Until(expires) < 110*time.Second || view["idleTimeoutSeconds"].(float64) != 120 {
		t.Fatalf("patch: %d %v", status, view)
	}
	_, view, _ = sr.do(sr.internal, "PATCH", "/internal/v1/sandboxes/sbx_patch", sr.internalToken(),
		map[string]any{"extendLifetimeSeconds": 30 * 86400})
	expires, _ = time.Parse(time.RFC3339, view["expiresAt"].(string))
	if time.Until(expires) > sr.runner.config.ServiceMaxLifetime {
		t.Fatalf("deadline past the ceiling: %v", view["expiresAt"])
	}
	if status, _, _ := sr.do(sr.internal, "PATCH", "/internal/v1/sandboxes/sbx_other", sr.internalToken(), map[string]any{}); status != 404 {
		t.Fatalf("patch of another sandbox: %d", status)
	}
}

func TestServiceDrain(t *testing.T) {
	sr := newServiceRunner(t, ModeService, nil)
	sr.mustBind("sbx_a", nil)
	token := sr.dataToken("sbx_a", nil)
	drained := make(chan struct{})
	go func() {
		sr.runner.Drain(30 * time.Second)
		close(drained)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for sr.runner.drainingUntil().IsZero() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	status, answer, _ := sr.do(sr.internal, "GET", "/internal/v1/status", sr.internalToken(), nil)
	if status != 200 || answer["state"] != StateDraining || answer["draining"] != true || answer["sandbox"] == nil || answer["drainingUntil"] == nil {
		t.Fatalf("status while draining: %v", answer)
	}
	if status, answer, headers := sr.do(sr.public, "GET", "/v1/sandboxes/sbx_a/manifest", token, nil); status != 200 || headers.Get("Sandbox-Draining") == "" {
		t.Fatalf("data call while draining: %d %v %v", status, answer, headers)
	}
	if status, answer := sr.bind(map[string]any{"sandboxId": "sbx_b", "tenant": "tenant-a", "workspaceKey": "k"}); status != 503 || answer["error"] != "RUNNER_DRAINING" {
		t.Fatalf("bind while busy and draining: %d %v", status, answer)
	}
	// the client releases early: the drain ends at once, not at the end of the grace
	sr.do(sr.internal, "POST", "/internal/v1/sandboxes/sbx_a/release", sr.internalToken(), nil)
	select {
	case <-drained:
	case <-time.After(5 * time.Second):
		t.Fatal("the drain did not end after the release")
	}
	if status, answer := sr.bind(map[string]any{"sandboxId": "sbx_b", "tenant": "tenant-a", "workspaceKey": "k"}); status != 503 || answer["error"] != "RUNNER_DRAINING" {
		t.Fatalf("bind of an idle draining runner: %d %v", status, answer)
	}
	if sr.runner.State() != StateDraining {
		t.Fatalf("state: %s", sr.runner.State())
	}
}

func TestServiceDrainGraceReleases(t *testing.T) {
	sr := newServiceRunner(t, ModeService, nil)
	sr.mustBind("sbx_a", nil)
	started := time.Now()
	sr.runner.Drain(300 * time.Millisecond)
	if sr.runner.boundSession() != nil {
		t.Fatal("the grace ended without a release")
	}
	if elapsed := time.Since(started); elapsed < 300*time.Millisecond {
		t.Fatalf("released before the grace ended: %v", elapsed)
	}
	if sr.counted(sr.runner.metrics.releases, "drain") != 1 {
		t.Fatalf("release reasons: %v", sr.runner.metrics.releases)
	}
}

func TestDriveStateDirectoryIsClosed(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "state")
	os.Mkdir(directory, 0o755)
	os.Chmod(directory, 0o755)
	if err := ensureDriveStateDir(directory); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(directory); info.Mode().Perm() != 0o700 {
		t.Fatalf("mode after start: %o", info.Mode().Perm())
	}
	os.Chmod(directory, 0o755)
	os.WriteFile(filepath.Join(directory, "state.json"), []byte("{}"), 0o600)
	if _, err := clearStateDir(directory); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(directory); info.Mode().Perm() != 0o700 {
		t.Fatalf("mode after a wipe: %o", info.Mode().Perm())
	}
	missing := filepath.Join(t.TempDir(), "a", "b")
	if err := ensureDriveStateDir(missing); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(missing); info.Mode().Perm() != 0o700 {
		t.Fatalf("mode of a created directory: %o", info.Mode().Perm())
	}
}

func TestServiceModeConfiguration(t *testing.T) {
	t.Setenv("RUNNER_API_MODE", "service")
	t.Setenv("RUNNER_AUTH_PUBLIC_KEYS_FILE", "")
	if _, err := LoadConfig(); err == nil {
		t.Fatal("service mode without a key file was accepted")
	}
	t.Setenv("RUNNER_API_MODE", "proxy")
	if _, err := LoadConfig(); err == nil {
		t.Fatal("an unknown mode was accepted")
	}
	t.Setenv("RUNNER_API_MODE", "")
	config, err := LoadConfig()
	if err != nil || config.APIMode != ModeDirect || config.servesService() {
		t.Fatalf("default mode: %v %v", config.APIMode, err)
	}
	t.Setenv("RUNNER_API_MODE", "both")
	t.Setenv("RUNNER_AUTH_PUBLIC_KEYS_FILE", "/keys.json")
	config, err = LoadConfig()
	if err != nil || !config.servesDirect() || !config.servesService() || config.InternalPort != "8081" ||
		config.ServiceIdle != 900*time.Second || config.ServiceLifetime != 24*time.Hour || config.ServiceMaxExec != 1800*time.Second {
		t.Fatalf("both: %+v %v", config, err)
	}
}

// A PATCH with a new transfer token while uploads run: the running upload keeps the client it started with, the next
// one sends the new token, and the swap is free of data races (run with -race).
func TestServiceTransferTokenReplacedDuringUpload(t *testing.T) {
	content := "from the drive\n"
	entered := make(chan struct{}, 64)
	release := make(chan struct{})
	var mutex sync.Mutex
	var tokens []string
	proxy := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.Method {
		case http.MethodGet:
			io.WriteString(writer, content)
		case http.MethodPut:
			io.Copy(io.Discard, request.Body)
			mutex.Lock()
			tokens = append(tokens, request.Header.Get("X-Transfer-Token"))
			mutex.Unlock()
			entered <- struct{}{}
			<-release
			writer.Header().Set("ETag", `"e1"`)
		}
	}))
	defer proxy.Close()
	sr := newServiceRunner(t, ModeService, func(config *Config) {
		base := filepath.Dir(config.Workspace)
		config.DriveStateDir = filepath.Join(base, "drive-state")
		config.DriveSocket = filepath.Join(base, "drive.sock")
		config.Path = filepath.Dir(testExecutable) + ":" + config.Path
	})
	sr.mustBind("sbx_t", map[string]any{"transfer": map[string]string{"url": proxy.URL, "token": "first"}})
	token := sr.dataToken("sbx_t", nil)
	status, answer, _ := sr.do(sr.public, "POST", "/v1/sandboxes/sbx_t/restore", token, map[string]any{"mode": "drive",
		"drive": map[string]any{"spaceId": 7, "entries": []map[string]any{{"path": "store.txt", "nodeId": 1, "versionId": 1,
			"sha256": shaOf(content), "size": len(content), "url": "http://drive.test/drive-content/workingCopies/blobs/1"}}}})
	if status != 200 || answer["transfer"] != "proxy" {
		t.Fatalf("drive restore: %d %v", status, answer)
	}
	if status, answer, _ := sr.do(sr.public, "PUT", "/v1/sandboxes/sbx_t/files/store.txt", token, []byte("changed\n")); status != 200 {
		t.Fatalf("change: %d %v", status, answer)
	}
	_, staged, _ := sr.do(sr.public, "POST", "/v1/sandboxes/sbx_t/drive/stage", token, nil)
	sha := staged["changes"].([]any)[0].(map[string]any)["sha256"].(string)
	upload := map[string]any{"uploads": []map[string]any{{"sha256": sha, "url": "http://drive.test/drive-content/workingCopies/blobs/2"}}}
	uploadResult := func(done chan<- bool) {
		status, answer, _ := sr.do(sr.public, "POST", "/v1/sandboxes/sbx_t/drive/upload", token, upload)
		done <- status == 200 && answer["uploads"].([]any)[0].(map[string]any)["ok"] == true
	}

	// one upload waits inside the proxy; PATCH replaces the token meanwhile
	first := make(chan bool, 1)
	go uploadResult(first)
	<-entered
	if status, _, _ := sr.do(sr.internal, "PATCH", "/internal/v1/sandboxes/sbx_t", sr.internalToken(), map[string]any{"transfer": map[string]string{"token": "second"}}); status != 200 {
		t.Fatalf("patch: %d", status)
	}
	release <- struct{}{}
	if !<-first {
		t.Fatal("the upload under way failed after the token was replaced")
	}

	// uploads and PATCHes side by side
	done := make(chan bool, 8)
	go func() {
		for range 8 {
			<-entered
			release <- struct{}{}
		}
	}()
	for range 8 {
		go uploadResult(done)
	}
	for round := range 8 {
		sr.do(sr.internal, "PATCH", "/internal/v1/sandboxes/sbx_t", sr.internalToken(), map[string]any{"transfer": map[string]string{"token": "round-" + string(rune('a'+round))}})
	}
	for range 8 {
		if !<-done {
			t.Fatal("a concurrent upload failed")
		}
	}
	close(release)
	mutex.Lock()
	defer mutex.Unlock()
	if len(tokens) != 9 || tokens[0] != "first" {
		t.Fatalf("tokens sent: %v", tokens)
	}
	for _, sent := range tokens[1:] {
		if sent == "first" {
			t.Fatalf("an upload after the PATCH still sent the old token: %v", tokens)
		}
	}
}

// The PHP client always restores once right after create, also without files.
func TestServiceRestoreWithoutFiles(t *testing.T) {
	sr := newServiceRunner(t, ModeService, nil)
	sr.mustBind("sbx_e", nil)
	status, answer, _ := sr.do(sr.public, "POST", "/v1/sandboxes/sbx_e/restore", sr.dataToken("sbx_e", nil), map[string]any{"mode": "files", "files": []any{}})
	if status != 200 || answer["restoredFiles"].(float64) != 0 || answer["mode"] != "files" {
		t.Fatalf("empty restore: %d %v", status, answer)
	}
}

// TestHealthReportsAPIMode: /healthz names RUNNER_API_MODE on every port that answers it (data port in direct and
// both, internal port in service and both); in service mode the data port still has no /healthz.
func TestHealthReportsAPIMode(t *testing.T) {
	direct := newTestRunner(t, nil)
	if status, answer := direct.call("GET", "/healthz", nil); status != 200 || answer["apiMode"] != ModeDirect {
		t.Fatalf("direct healthz: %d %v", status, answer["apiMode"])
	}
	for _, mode := range []string{ModeService, ModeBoth} {
		sr := newServiceRunner(t, mode, nil)
		if status, answer, _ := sr.do(sr.internal, "GET", "/healthz", "", nil); status != 200 || answer["apiMode"] != mode {
			t.Fatalf("%s internal healthz: %d %v", mode, status, answer["apiMode"])
		}
		status, answer, _ := sr.do(sr.public, "GET", "/healthz", "", nil)
		switch mode {
		case ModeBoth:
			if status != 200 || answer["apiMode"] != ModeBoth {
				t.Fatalf("both data-port healthz: %d %v", status, answer["apiMode"])
			}
		case ModeService:
			if status != 404 {
				t.Fatalf("service data-port healthz: %d", status)
			}
		}
	}
}

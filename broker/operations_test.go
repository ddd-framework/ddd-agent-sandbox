package main

// Operator findings after 0.7: forwarded headers only from the ingress listener, tenant file reload without a restart.

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// rangedTenants: the default tenants, the read-only key of alpha limited to 203.0.113.0/24.
func rangedTenants(keys map[string]testKey) string {
	return strings.Replace(defaultTenants(keys), "scopes: [sandboxes:read]}", "scopes: [sandboxes:read], sourceRanges: [203.0.113.0/24]}", 1)
}

func callFrom(t *testing.T, server *httptest.Server, key testKey, forwardedFor string) answer {
	t.Helper()
	request, _ := http.NewRequest("GET", server.URL+"/v1/me", nil)
	request.Header.Set("X-API-Key", key.value)
	if forwardedFor != "" {
		request.Header.Set("X-Forwarded-For", forwardedFor)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	content, _ := io.ReadAll(response.Body)
	return answer{status: response.StatusCode, header: response.Header, raw: string(content)}
}

func TestForwardedForWithoutIngressListenerAsInRelease(t *testing.T) {
	// a trusted peer's X-Forwarded-For counts (the test client is 127.0.0.1)
	h := newHarness(t, harnessOptions{tenantYAML: rangedTenants, config: func(config *Config) {
		config.TrustedProxies = []*net.IPNet{mustCIDR(t, "127.0.0.0/8")}
	}})
	if got := callFrom(t, h.server, h.apiKeys["reader"], "203.0.113.7"); got.status != 200 {
		t.Fatalf("trusted proxy, client in range: %d %s", got.status, got.raw)
	}
	if got := callFrom(t, h.server, h.apiKeys["reader"], "198.51.100.7"); got.status != 403 || !strings.Contains(got.raw, "SOURCE_NOT_ALLOWED") {
		t.Fatalf("trusted proxy, client out of range: %d %s", got.status, got.raw)
	}
	// an untrusted peer's header never counts
	plain := newHarness(t, harnessOptions{tenantYAML: rangedTenants})
	if got := callFrom(t, plain.server, plain.apiKeys["reader"], "203.0.113.7"); got.status != 403 || !strings.Contains(got.raw, "SOURCE_NOT_ALLOWED") {
		t.Fatalf("untrusted peer: %d %s", got.status, got.raw)
	}
}

func TestIngressListenerAloneBelievesForwardedFor(t *testing.T) {
	// the pod range as trusted proxies: before the ingress listener, any pod could name a client of its choice
	h := newHarness(t, harnessOptions{tenantYAML: rangedTenants, config: func(config *Config) {
		config.TrustedProxies = []*net.IPNet{mustCIDR(t, "127.0.0.0/8")}
		config.IngressListen = ":8443"
	}})
	ingress := httptest.NewServer(viaIngress(h.broker.publicHandler()))
	t.Cleanup(ingress.Close)
	got := callFrom(t, h.server, h.apiKeys["reader"], "203.0.113.7")
	if got.status != 403 || !strings.Contains(got.raw, "SOURCE_NOT_ALLOWED") {
		t.Fatalf("forged header on the main listener must be ignored: %d %s", got.status, got.raw)
	}
	if got := callFrom(t, ingress, h.apiKeys["reader"], "203.0.113.7"); got.status != 200 {
		t.Fatalf("ingress listener, client in range: %d %s", got.status, got.raw)
	}
	if got := callFrom(t, ingress, h.apiKeys["reader"], "198.51.100.7"); got.status != 403 {
		t.Fatalf("ingress listener, client out of range: %d %s", got.status, got.raw)
	}
	// the audit line names the peer on the main listener, the forwarded client on the ingress listener
	if !strings.Contains(h.audit.String(), `"source":"127.0.0.1"`) || !strings.Contains(h.audit.String(), `"source":"203.0.113.7"`) {
		t.Fatalf("audit sources: %s", h.audit.String())
	}

	// with trusted proxies set, the ingress listener still asks for a trusted peer
	strict := newHarness(t, harnessOptions{tenantYAML: rangedTenants, config: func(config *Config) {
		config.TrustedProxies = []*net.IPNet{mustCIDR(t, "10.0.0.0/8")}
		config.IngressListen = ":8443"
	}})
	strictIngress := httptest.NewServer(viaIngress(strict.broker.publicHandler()))
	t.Cleanup(strictIngress.Close)
	if got := callFrom(t, strictIngress, strict.apiKeys["reader"], "203.0.113.7"); got.status != 403 {
		t.Fatalf("ingress listener, peer outside the trusted proxies: %d %s", got.status, got.raw)
	}

	// without trusted proxies the ingress listener believes its peer (the NetworkPolicy admits only the ingress)
	open := newHarness(t, harnessOptions{tenantYAML: rangedTenants, config: func(config *Config) { config.IngressListen = ":8443" }})
	openIngress := httptest.NewServer(viaIngress(open.broker.publicHandler()))
	t.Cleanup(openIngress.Close)
	if got := callFrom(t, openIngress, open.apiKeys["reader"], "198.51.100.9, 203.0.113.7"); got.status != 200 {
		t.Fatalf("ingress listener without trusted proxies, rightmost hop in range: %d %s", got.status, got.raw)
	}
	if got := callFrom(t, open.server, open.apiKeys["reader"], "203.0.113.7"); got.status != 403 {
		t.Fatalf("main listener without trusted proxies: %d %s", got.status, got.raw)
	}
}

func TestIngressListenerForwardedProto(t *testing.T) {
	broker := &Broker{config: Config{IngressListen: ":8443", TrustedProxies: []*net.IPNet{mustCIDR(t, "127.0.0.0/8")}}}
	request := httptest.NewRequest("POST", "/v1/sandboxes", nil)
	request.RemoteAddr = "127.0.0.1:5000"
	request.Host = "sandbox.example.test"
	request.Header.Set("X-Forwarded-Proto", "https")
	if got := broker.sandboxURL(request, "sbx_a"); got != "http://sandbox.example.test/v1/sandboxes/sbx_a" {
		t.Fatalf("main listener believed X-Forwarded-Proto: %s", got)
	}
	var onIngress string
	viaIngress(http.HandlerFunc(func(_ http.ResponseWriter, inner *http.Request) {
		onIngress = broker.sandboxURL(inner, "sbx_a")
	})).ServeHTTP(httptest.NewRecorder(), request)
	if onIngress != "https://sandbox.example.test/v1/sandboxes/sbx_a" {
		t.Fatalf("ingress listener: %s", onIngress)
	}
}

func TestReadConfigIngressAndReload(t *testing.T) {
	t.Setenv("BROKER_SIGNING_KEY_FILE", "/dev/null")
	t.Setenv("BROKER_SIGNING_KEY_ID", "k1")
	t.Setenv("BROKER_LEDGER", "file")
	t.Setenv("BROKER_LEDGER_DIR", t.TempDir())
	config, err := readConfig(nil)
	if err != nil || config.IngressListen != "" || config.TenantsReloadInterval != 3*time.Second {
		t.Fatalf("defaults: %+v %v", config, err)
	}
	for _, arguments := range [][]string{{"-ingress-listen", ":8080"}, {"-roles", "transfer", "-ingress-listen", ":8443"},
		{"-tenants-reload-interval", "100ms"}, {"-tenants-reload-interval", "soon"}} {
		if _, err := readConfig(arguments); err == nil {
			t.Errorf("%v: accepted", arguments)
		}
	}
	config, err = readConfig([]string{"-ingress-listen", ":8443", "-tenants-reload-interval", "off"})
	if err != nil || config.IngressListen != ":8443" || config.TenantsReloadInterval != 0 {
		t.Fatalf("ingress and off: %+v %v", config, err)
	}
}

func mustCIDR(t *testing.T, cidr string) *net.IPNet {
	t.Helper()
	_, network, err := net.ParseCIDR(cidr)
	if err != nil {
		t.Fatal(err)
	}
	return network
}

// reloadHarness: a harness whose broker reads its tenant file from disk (written with the harness's keys).
func reloadHarness(t *testing.T) (*harness, string) {
	t.Helper()
	h := newHarness(t, harnessOptions{})
	path := filepath.Join(t.TempDir(), "tenants.yaml")
	writeFile(t, path, defaultTenants(h.apiKeys))
	h.broker.config.TenantsFile = path
	if _, err := h.broker.reloadTenants(true, "test"); err != nil {
		t.Fatal(err)
	}
	return h, path
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// withoutKey drops the line of one key from a tenant file.
func withoutKey(content string, key testKey) string {
	var lines []string
	for _, line := range strings.Split(content, "\n") {
		if !strings.Contains(line, key.id) {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

func TestReloadRevokesKeyWithoutRestart(t *testing.T) {
	h, path := reloadHarness(t)
	id, token := h.create("alpha", "space-1")
	if got := h.control("reader", "GET", "/v1/me", nil); got.status != 200 {
		t.Fatalf("before: %d", got.status)
	}
	// unchanged content: nothing reloads
	if reloaded, err := h.broker.reloadTenants(false, "test"); reloaded || err != nil {
		t.Fatalf("unchanged file reloaded: %v %v", reloaded, err)
	}
	writeFile(t, path, withoutKey(withoutKey(defaultTenants(h.apiKeys), h.apiKeys["reader"]), h.apiKeys["alpha"]))
	// alpha keeps no key: refused, the file in force stays
	if reloaded, err := h.broker.reloadTenants(false, "test"); reloaded || err == nil {
		t.Fatalf("a tenant without keys must be refused: %v %v", reloaded, err)
	}
	writeFile(t, path, withoutKey(defaultTenants(h.apiKeys), h.apiKeys["reader"]))
	if reloaded, err := h.broker.reloadTenants(false, "test"); !reloaded || err != nil {
		t.Fatalf("revocation not reloaded: %v %v", reloaded, err)
	}
	expectError(t, h.control("reader", "GET", "/v1/me", nil), 401, "UNAUTHENTICATED")
	if got := h.control("alpha", "GET", "/v1/me", nil); got.status != 200 {
		t.Fatalf("other key after reload: %d %s", got.status, got.raw)
	}
	// a token minted before the reload works until it expires
	if got := h.data(token, "GET", "/v1/sandboxes/"+id+"/manifest", nil); got.status != 200 {
		t.Fatalf("token minted before the reload: %d %s", got.status, got.raw)
	}
	metrics := httptest.NewRecorder()
	h.broker.serveMetrics(metrics, httptest.NewRequest("GET", "/metrics", nil))
	for _, line := range []string{`sandbox_broker_tenant_reloads_total{result="ok"} 2`, `sandbox_broker_tenant_reloads_total{result="error"} 1`,
		"sandbox_broker_tenant_file_invalid 0"} {
		if !strings.Contains(metrics.Body.String(), line) {
			t.Errorf("metrics lack %q:\n%s", line, metrics.Body.String())
		}
	}
}

func TestReloadRemovedTenant(t *testing.T) {
	h, path := reloadHarness(t)
	id, token := h.create("beta", "space-1")
	content := defaultTenants(h.apiKeys)
	writeFile(t, path, content[:strings.Index(content, "  - id: beta")])
	if reloaded, err := h.broker.reloadTenants(false, "test"); !reloaded || err != nil {
		t.Fatalf("reload: %v %v", reloaded, err)
	}
	expectError(t, h.control("beta", "GET", "/v1/me", nil), 401, "UNAUTHENTICATED")
	// as for any unknown tenant: its data tokens end at the edge; the sandbox stays bound on its runner
	expectError(t, h.data(token, "GET", "/v1/sandboxes/"+id+"/manifest", nil), 404, "SANDBOX_NOT_FOUND")
	if h.broker.ledger.countLive("beta") != 1 {
		t.Fatalf("the broker released the sandbox of a removed tenant")
	}
}

func TestReloadKeepsConfigurationOnInvalidFile(t *testing.T) {
	h, path := reloadHarness(t)
	before := h.broker.tenantFile()
	for _, broken := range []string{"apiVersion: v1\nissuer: [", strings.Replace(defaultTenants(h.apiKeys), "issuer: sandbox.test", "issuer: other.test", 1), ""} {
		writeFile(t, path, broken)
		if reloaded, err := h.broker.reloadTenants(false, "test"); reloaded || err == nil {
			t.Fatalf("invalid file accepted: %q", broken)
		}
		if h.broker.tenantFile() != before {
			t.Fatal("an invalid file replaced the configuration in force")
		}
		if got := h.control("reader", "GET", "/v1/me", nil); got.status != 200 {
			t.Fatalf("old configuration lost: %d", got.status)
		}
		// the same invalid content is reported once, not on every check
		if reloaded, err := h.broker.reloadTenants(false, "test"); reloaded || err != nil {
			t.Fatalf("same invalid content checked again: %v %v", reloaded, err)
		}
	}
	os.Remove(path)
	if _, err := h.broker.reloadTenants(false, "test"); err == nil || h.broker.tenantFile() != before {
		t.Fatalf("a missing file: %v", err)
	}
	metrics := httptest.NewRecorder()
	h.broker.serveMetrics(metrics, httptest.NewRequest("GET", "/metrics", nil))
	if !strings.Contains(metrics.Body.String(), "sandbox_broker_tenant_file_invalid 1") {
		t.Fatalf("invalid gauge:\n%s", metrics.Body.String())
	}
	writeFile(t, path, defaultTenants(h.apiKeys))
	if reloaded, err := h.broker.reloadTenants(false, "test"); !reloaded || err != nil {
		t.Fatalf("valid file again: %v %v", reloaded, err)
	}
}

// TestReloadFollowsConfigMapSwap: a ConfigMap volume swaps the `..data` symlink to a new directory; the file's inode
// changes under a stable path. The periodic check notices it by content.
func TestReloadFollowsConfigMapSwap(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	volume := t.TempDir()
	os.Mkdir(filepath.Join(volume, "..v1"), 0o755)
	writeFile(t, filepath.Join(volume, "..v1", "tenants.yaml"), defaultTenants(h.apiKeys))
	os.Symlink("..v1", filepath.Join(volume, "..data"))
	os.Symlink(filepath.Join("..data", "tenants.yaml"), filepath.Join(volume, "tenants.yaml"))
	h.broker.config.TenantsFile = filepath.Join(volume, "tenants.yaml")
	h.broker.reloadTenants(true, "test")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h.broker.watchTenants(ctx, 50*time.Millisecond)

	os.Mkdir(filepath.Join(volume, "..v2"), 0o755)
	writeFile(t, filepath.Join(volume, "..v2", "tenants.yaml"), withoutKey(defaultTenants(h.apiKeys), h.apiKeys["reader"]))
	os.Symlink("..v2", filepath.Join(volume, "..data_tmp"))
	if err := os.Rename(filepath.Join(volume, "..data_tmp"), filepath.Join(volume, "..data")); err != nil {
		t.Fatal(err)
	}
	if !waitFor(func() bool { return h.control("reader", "GET", "/v1/me", nil).status == 401 }) {
		t.Fatal("the swapped ConfigMap was not reloaded")
	}
}

func TestReloadOnSIGHUP(t *testing.T) {
	h, path := reloadHarness(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// no periodic check: only the signal reloads
	h.broker.watchTenants(ctx, 0)
	writeFile(t, path, withoutKey(defaultTenants(h.apiKeys), h.apiKeys["reader"]))
	time.Sleep(100 * time.Millisecond)
	if got := h.control("reader", "GET", "/v1/me", nil); got.status != 200 {
		t.Fatalf("reloaded without a signal: %d", got.status)
	}
	if err := syscall.Kill(os.Getpid(), syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	if !waitFor(func() bool { return h.control("reader", "GET", "/v1/me", nil).status == 401 }) {
		t.Fatal("SIGHUP did not reload")
	}
}

func TestReloadRotatesDriveCredential(t *testing.T) {
	directory := t.TempDir()
	credential := filepath.Join(directory, "alpha")
	writeFile(t, credential, "first\n")
	path := filepath.Join(directory, "tenants.yaml")
	writeFile(t, path, `apiVersion: v1
issuer: sandbox.test
pools: {default: {service: runner.svc}}
tenants:
  - id: alpha
    pools: [default]
    keys: [{id: alphakey0001, sha256: `+strings.Repeat("a", 64)+`, scopes: [sandboxes:create]}]
    drive: {upstream: "http://drive.test:8080", credentialFile: `+credential+`}
`)
	content, _ := os.ReadFile(path)
	tenants, err := parseTenantFile(content)
	if err != nil {
		t.Fatal(err)
	}
	broker := newBroker(Config{Roles: map[string]bool{"transfer": true}, TenantsFile: path, APIURL: "http://api.invalid"}, tenants,
		newTestKeys(t, "sandbox.test").ring, nil, nil, &syncBuffer{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := broker.loadCredentials(); err != nil {
		t.Fatal(err)
	}
	broker.tenantsDigest = broker.sourceDigest(content, tenants)
	if reloaded, _ := broker.reloadTenants(false, "test"); reloaded {
		t.Fatal("reloaded without a change")
	}
	writeFile(t, credential, "second\n")
	if reloaded, err := broker.reloadTenants(false, "test"); !reloaded || err != nil {
		t.Fatalf("rotated credential not reloaded: %v %v", reloaded, err)
	}
	if got := broker.tenantFile().credentials["alpha"]; got != "second" {
		t.Fatalf("credential: %q", got)
	}
	writeFile(t, credential, "")
	if reloaded, err := broker.reloadTenants(false, "test"); reloaded || err == nil || broker.tenantFile().credentials["alpha"] != "second" {
		t.Fatalf("an empty credential must keep the previous one: %v %v", reloaded, err)
	}
}

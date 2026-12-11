package main

// Test harness: fake runners after the contract, a
// static discoverer, generated keys and a broker serving api+edge on an httptest server.

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type staticDiscoverer struct {
	mutex sync.Mutex
	pools map[string][]RunnerAddress
}

func (discoverer *staticDiscoverer) Resolve(_ context.Context, pool *PoolConfig) ([]RunnerAddress, error) {
	discoverer.mutex.Lock()
	defer discoverer.mutex.Unlock()
	return append([]RunnerAddress(nil), discoverer.pools[pool.name]...), nil
}

// testKeys: one key per audience, as a broker of the api role holds them.
type testKeys struct {
	ring    *KeyRing
	private map[string]ed25519.PrivateKey
}

func newTestKeys(t *testing.T, issuer string) *testKeys {
	t.Helper()
	keys := &testKeys{ring: newKeyRing(), private: map[string]ed25519.PrivateKey{}}
	for _, audience := range allAudiences {
		_, privateKey, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		signer := newSigner(audienceShortName[audience]+"-k1", privateKey, issuer)
		keys.private[audience] = privateKey
		keys.ring.signers[audience] = signer
		keys.ring.verifiers[audience] = newVerifier(issuer, map[string]ed25519.PublicKey{signer.keyID: signer.publicKey()})
	}
	return keys
}

// ringSigner and ringVerifier: the harness's h.signer and h.verifier (each token with its audience's key).
type ringSigner struct{ ring *KeyRing }

func (signer ringSigner) sign(claims Claims, now time.Time) string {
	return signer.ring.signers[claims.Audience].sign(claims, now)
}

type ringVerifier struct{ ring *KeyRing }

func (verifier ringVerifier) verify(token, audience string, now time.Time) (*Claims, error) {
	return verifier.ring.verify(token, audience, now)
}

// memoryLedgerStore: the ledger store of the tests: versions, every payload size, an unreachable switch and a hook
// before each write (conflicts).
type memoryLedgerStore struct {
	mutex     sync.Mutex
	shards    map[string]StoredShard
	counter   int64
	sizes     []int
	down      atomic.Bool
	beforePut func(name string)
}

func newMemoryLedgerStore() *memoryLedgerStore {
	return &memoryLedgerStore{shards: map[string]StoredShard{}}
}

func (store *memoryLedgerStore) LoadAll(context.Context) ([]StoredShard, error) {
	if store.down.Load() {
		return nil, fmt.Errorf("store down")
	}
	store.mutex.Lock()
	defer store.mutex.Unlock()
	var shards []StoredShard
	for _, shard := range store.shards {
		shards = append(shards, shard)
	}
	return shards, nil
}

func (store *memoryLedgerStore) Get(_ context.Context, name string) (StoredShard, bool, error) {
	if store.down.Load() {
		return StoredShard{}, false, fmt.Errorf("store down")
	}
	store.mutex.Lock()
	defer store.mutex.Unlock()
	shard, found := store.shards[name]
	return shard, found, nil
}

func (store *memoryLedgerStore) Encode(_ string, data []byte, _ string) ([]byte, error) {
	return append([]byte(nil), data...), nil
}

func (store *memoryLedgerStore) Put(_ context.Context, name string, payload []byte, version string) (string, error) {
	if hook := store.beforePut; hook != nil {
		hook(name)
	}
	if store.down.Load() {
		return "", fmt.Errorf("store down")
	}
	store.mutex.Lock()
	defer store.mutex.Unlock()
	current, found := store.shards[name]
	if (version == "") == found || (found && current.Version != version) {
		return "", errLedgerConflict
	}
	store.counter++
	next := fmt.Sprint(store.counter)
	store.shards[name] = StoredShard{Name: name, Data: append([]byte(nil), payload...), Version: next}
	store.sizes = append(store.sizes, len(payload))
	return next, nil
}

func (store *memoryLedgerStore) writeSizes() []int {
	store.mutex.Lock()
	defer store.mutex.Unlock()
	return append([]int(nil), store.sizes...)
}

type fakeRunner struct {
	t         *testing.T
	verifiers map[string]*Verifier

	mutex        sync.Mutex
	state        string
	sandbox      *RunnerSandbox
	restoreState string
	refuseBind   bool
	released     map[string]bool
	binds        []bindRequest
	patches      []fakePatch
	patchDelay   time.Duration
	inspectBytes int
	lastHeaders  http.Header
	lastPath     string
	statusCalls  atomic.Int32
	dataCalls    atomic.Int32
	// identity: the key and boot id of this runner process (a restart makes new ones)
	privateKey ed25519.PrivateKey
	publicKey  ed25519.PublicKey
	bootID     string
	// receipt and receiptVersion: the last receipt the runner accepted for its sandbox
	receipt        string
	receiptVersion int64
	// test hooks: unsigned (no signature), statusHook (change the answer before it is signed), refusals by reason
	unsigned   bool
	statusHook func(answer map[string]any)
	refusals   map[string]int

	internal *httptest.Server
	data     *httptest.Server
	address  RunnerAddress
}

func newFakeRunner(t *testing.T, ring *KeyRing, pool string) *fakeRunner {
	runner := &fakeRunner{t: t, verifiers: map[string]*Verifier{}, state: RunnerIdle, released: map[string]bool{}, refusals: map[string]int{}}
	for _, audience := range []string{AudienceData, AudienceInternal, AudienceReceipt, AudienceStatus} {
		runner.verifiers[audience] = ring.verifiers[audience]
	}
	runner.newIdentity()
	internal := http.NewServeMux()
	internal.HandleFunc("GET /internal/v1/status", runner.withToken([]string{AudienceStatus, AudienceInternal}, runner.status))
	internal.HandleFunc("POST /internal/v1/bind", runner.withToken([]string{AudienceInternal}, runner.bind))
	internal.HandleFunc("POST /internal/v1/sandboxes/{id}/release", runner.withToken([]string{AudienceInternal}, runner.release))
	internal.HandleFunc("PATCH /internal/v1/sandboxes/{id}", runner.withToken([]string{AudienceInternal}, runner.patch))
	internal.HandleFunc("GET /internal/v1/sandboxes/{id}/{kind}", runner.withToken([]string{AudienceInternal}, runner.inspect))
	runner.internal = httptest.NewServer(internal)
	runner.data = httptest.NewServer(http.HandlerFunc(runner.serveData))
	t.Cleanup(func() { runner.internal.Close(); runner.data.Close() })
	runner.address = RunnerAddress{Pool: pool, Host: runner.internal.Listener.Addr().String(), InternalURL: runner.internal.URL, DataURL: runner.data.URL}
	return runner
}

// newIdentity makes a new key and boot id (the start of a runner process).
func (runner *fakeRunner) newIdentity() {
	publicKey, privateKey, _ := ed25519.GenerateKey(rand.Reader)
	runner.privateKey, runner.publicKey, runner.bootID = privateKey, publicKey, randomToken(16)
}

// restart: a new runner process on the same address (new key, new boot, nothing bound).
func (runner *fakeRunner) restart() {
	runner.mutex.Lock()
	defer runner.mutex.Unlock()
	runner.newIdentity()
	runner.sandbox, runner.state, runner.receipt, runner.receiptVersion = nil, RunnerIdle, "", 0
	runner.released = map[string]bool{}
}

func (runner *fakeRunner) identity() RunnerIdentity {
	runner.mutex.Lock()
	defer runner.mutex.Unlock()
	return RunnerIdentity{Fingerprint: keyFingerprint(runner.publicKey), BootID: runner.bootID}
}

func (runner *fakeRunner) refuse(writer http.ResponseWriter, status int, reason, code string) {
	runner.mutex.Lock()
	runner.refusals[reason]++
	runner.mutex.Unlock()
	writeJSON(writer, status, map[string]string{"error": code, "reason": reason})
}

func (runner *fakeRunner) refusalCount(reason string) int {
	runner.mutex.Lock()
	defer runner.mutex.Unlock()
	return runner.refusals[reason]
}

// withToken: a token of one of the audiences, and (data, internal) bound to this runner, as the real runner with
// RUNNER_REQUIRE_BOUND_TOKENS=1.
func (runner *fakeRunner) withToken(audiences []string, next http.HandlerFunc) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		token := bearerToken(request.Header.Get("Authorization"))
		for _, audience := range audiences {
			claims, err := runner.verifiers[audience].verify(token, audience, time.Now())
			if err != nil {
				continue
			}
			if audience == AudienceInternal && !runner.boundToMe(claims) {
				runner.refuse(writer, 401, "RUNNER_MISMATCH", "TOKEN_INVALID")
				return
			}
			next(writer, request)
			return
		}
		runner.refuse(writer, 401, "TOKEN_INVALID", "TOKEN_INVALID")
	}
}

func (runner *fakeRunner) boundToMe(claims *Claims) bool {
	identity := runner.identity()
	return claims.RunnerKey == identity.Fingerprint && claims.Boot == identity.BootID
}

func (runner *fakeRunner) status(writer http.ResponseWriter, request *http.Request) {
	runner.statusCalls.Add(1)
	runner.mutex.Lock()
	answer := map[string]any{"state": runner.state, "runner": map[string]any{"apiVersion": "v1", "contractVersion": "0.7.0-test",
		"capabilities": map[string]bool{"drive": true}}, "limits": map[string]any{"memoryBytes": 2048},
		"runnerKey": base64.RawURLEncoding.EncodeToString(runner.publicKey), "runnerKeyFingerprint": keyFingerprint(runner.publicKey),
		"bootId": runner.bootID, "requireBoundTokens": true}
	if runner.sandbox != nil {
		view := runner.viewLocked()
		if runner.receipt != "" {
			view["receipt"] = runner.receipt
		}
		answer["sandbox"] = view
	}
	hook, unsigned, privateKey := runner.statusHook, runner.unsigned, runner.privateKey
	runner.mutex.Unlock()
	if hook != nil {
		hook(answer)
	}
	body, _ := json.Marshal(answer)
	if nonce := request.URL.Query().Get("nonce"); nonce != "" && !unsigned {
		message := append([]byte(runnerStatusContext+"\n"+nonce+"\n"), body...)
		writer.Header().Set(runnerStatusSignatureHeader, base64.RawURLEncoding.EncodeToString(ed25519.Sign(privateKey, message)))
	}
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(200)
	writer.Write(body)
}

// checkReceipt: the receipt names this runner, the sandbox and tenant (the real runner's check).
func (runner *fakeRunner) checkReceipt(raw, sandboxID, tenant string) (*Claims, bool) {
	claims, err := runner.verifiers[AudienceReceipt].verify(raw, AudienceReceipt, time.Now())
	if err != nil || !runner.boundToMe(claims) || claims.Subject != sandboxID || claims.Tenant != tenant || claims.Version < 1 {
		return nil, false
	}
	return claims, true
}

// viewLocked answers the bound sandbox as the runner's status shows it (with restoreState).
func (runner *fakeRunner) viewLocked() map[string]any {
	encoded, _ := json.Marshal(runner.sandbox)
	view := map[string]any{}
	json.Unmarshal(encoded, &view)
	if runner.restoreState != "" {
		view["restoreState"] = runner.restoreState
	}
	return view
}

// fakePatch is the body of PATCH /internal/v1/sandboxes/{id} as the runner reads it (metadata {} is present and empty).
type fakePatch struct {
	IdleTimeoutSeconds *int              `json:"idleTimeoutSeconds"`
	ExpiresAt          string            `json:"expiresAt"`
	Generation         *int64            `json:"generation"`
	Metadata           map[string]string `json:"metadata"`
	Transfer           *bindTransfer     `json:"transfer"`
	Receipt            string            `json:"receipt"`
}

func (runner *fakeRunner) bind(writer http.ResponseWriter, request *http.Request) {
	var body bindRequest
	decoder := json.NewDecoder(request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil {
		writeJSON(writer, 400, map[string]string{"error": "INVALID_BODY"})
		return
	}
	runner.mutex.Lock()
	defer runner.mutex.Unlock()
	if bound := runner.sandbox; bound != nil && bound.SandboxID == body.SandboxID && bound.Tenant == body.Tenant &&
		bound.WorkspaceKey == body.WorkspaceKey {
		// a repeated bind of the bound sandbox: 200, created false (the real runner's idempotent bind)
		writeJSON(writer, 200, map[string]any{"sandboxId": bound.SandboxID, "created": false, "state": "ready", "uid": *bound.UID,
			"workspace": "/workspace", "generation": bound.Generation, "createdAt": bound.CreatedAt, "expiresAt": bound.ExpiresAt,
			"idleTimeoutSeconds": bound.IdleTimeoutSeconds, "limits": map[string]any{"maxExecSeconds": 1800},
			"runner": map[string]any{"apiVersion": "v1", "contractVersion": "0.7.0-test", "capabilities": map[string]bool{"drive": true}}})
		return
	}
	if runner.state != RunnerIdle || runner.refuseBind {
		writer.Header().Set("Retry-After", "2")
		writeJSON(writer, 503, map[string]string{"error": "RUNNER_BUSY"})
		return
	}
	runner.mutex.Unlock()
	claims, ok := runner.checkReceipt(body.Receipt, body.SandboxID, body.Tenant)
	runner.mutex.Lock()
	if !ok {
		runner.refusals["RECEIPT_INVALID"]++
		writeJSON(writer, 400, map[string]string{"error": "RECEIPT_INVALID"})
		return
	}
	runner.receipt, runner.receiptVersion = body.Receipt, claims.Version
	runner.binds = append(runner.binds, body)
	uid := int64(1001)
	now := time.Now().UTC().Format(time.RFC3339)
	runner.state = RunnerBusy
	runner.restoreState = "none"
	runner.sandbox = &RunnerSandbox{SandboxID: body.SandboxID, Tenant: body.Tenant, WorkspaceKey: body.WorkspaceKey, Generation: 1,
		UID: &uid, CreatedAt: now, LastActivityAt: now, ExpiresAt: body.ExpiresAt, IdleTimeoutSeconds: body.IdleTimeoutSeconds,
		Metadata: body.Metadata, Limits: map[string]any{"maxExecSeconds": 1800}}
	writeJSON(writer, 201, map[string]any{"sandboxId": body.SandboxID, "created": true, "state": "ready", "uid": uid,
		"workspace": "/workspace", "generation": 1, "createdAt": now, "expiresAt": body.ExpiresAt,
		"idleTimeoutSeconds": body.IdleTimeoutSeconds, "limits": map[string]any{"maxExecSeconds": 1800},
		"runner": map[string]any{"apiVersion": "v1", "contractVersion": "0.7.0-test", "capabilities": map[string]bool{"drive": true}}})
}

func (runner *fakeRunner) release(writer http.ResponseWriter, request *http.Request) {
	runner.mutex.Lock()
	defer runner.mutex.Unlock()
	id := request.PathValue("id")
	if runner.released[id] {
		writeJSON(writer, 410, map[string]string{"error": "SANDBOX_GONE"})
		return
	}
	if runner.sandbox == nil || runner.sandbox.SandboxID != id {
		writeJSON(writer, 404, map[string]string{"error": "SANDBOX_NOT_FOUND"})
		return
	}
	runner.released[id] = true
	runner.sandbox, runner.state, runner.receipt, runner.receiptVersion = nil, RunnerIdle, "", 0
	writeJSON(writer, 200, map[string]any{"released": true, "durationMs": 3})
}

// releaseOutOfBand empties the runner as if its pod had been replaced (no 410 memory).
func (runner *fakeRunner) releaseOutOfBand() {
	runner.mutex.Lock()
	defer runner.mutex.Unlock()
	runner.sandbox, runner.state, runner.receipt, runner.receiptVersion = nil, RunnerIdle, "", 0
}

func (runner *fakeRunner) patch(writer http.ResponseWriter, request *http.Request) {
	var body fakePatch
	if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
		writeJSON(writer, 400, map[string]string{"error": "INVALID_BODY"})
		return
	}
	runner.mutex.Lock()
	delay := runner.patchDelay
	runner.mutex.Unlock()
	time.Sleep(delay)
	runner.mutex.Lock()
	defer runner.mutex.Unlock()
	if runner.released[request.PathValue("id")] {
		writeJSON(writer, 410, map[string]string{"error": "SANDBOX_GONE"})
		return
	}
	if runner.sandbox == nil || runner.sandbox.SandboxID != request.PathValue("id") {
		writeJSON(writer, 404, map[string]string{"error": "SANDBOX_NOT_FOUND"})
		return
	}
	runner.patches = append(runner.patches, body)
	var receiptVersion int64
	if body.Receipt != "" {
		runner.mutex.Unlock()
		claims, ok := runner.checkReceipt(body.Receipt, runner.sandbox.SandboxID, runner.sandbox.Tenant)
		runner.mutex.Lock()
		if !ok {
			runner.refusals["RECEIPT_INVALID"]++
			writeJSON(writer, 400, map[string]string{"error": "RECEIPT_INVALID"})
			return
		}
		if claims.Version <= runner.receiptVersion {
			runner.refusals["RECEIPT_STALE"]++
			writeJSON(writer, 409, map[string]string{"error": "RECEIPT_STALE"})
			return
		}
		receiptVersion = claims.Version
	} else if body.ExpiresAt != "" || body.Generation != nil {
		runner.refusals["RECEIPT_REQUIRED"]++
		writeJSON(writer, 400, map[string]string{"error": "RECEIPT_REQUIRED"})
		return
	}
	if receiptVersion > 0 {
		defer func() { runner.receipt, runner.receiptVersion = body.Receipt, receiptVersion }()
	}
	if body.Transfer != nil && (body.Generation == nil || *body.Generation < runner.sandbox.Generation) {
		// the real runner: a transfer of an older generation is refused
		writeJSON(writer, 409, map[string]string{"error": "GENERATION_STALE"})
		return
	}
	if body.Generation != nil && *body.Generation > runner.sandbox.Generation {
		runner.sandbox.Generation = *body.Generation
	}
	if body.IdleTimeoutSeconds != nil {
		runner.sandbox.IdleTimeoutSeconds = *body.IdleTimeoutSeconds
	}
	if body.ExpiresAt != "" {
		runner.sandbox.ExpiresAt = body.ExpiresAt
	}
	if body.Metadata != nil {
		runner.sandbox.Metadata = body.Metadata
	}
	writeJSON(writer, 200, runner.viewLocked())
}

func (runner *fakeRunner) inspect(writer http.ResponseWriter, request *http.Request) {
	runner.mutex.Lock()
	defer runner.mutex.Unlock()
	if runner.sandbox == nil || runner.sandbox.SandboxID != request.PathValue("id") {
		writeJSON(writer, 404, map[string]string{"error": "SANDBOX_NOT_FOUND"})
		return
	}
	if runner.inspectBytes > 0 {
		writeJSON(writer, 200, map[string]any{"kind": request.PathValue("kind"), "padding": strings.Repeat("x", runner.inspectBytes)})
		return
	}
	writeJSON(writer, 200, map[string]any{"kind": request.PathValue("kind"), "limit": request.URL.Query().Get("limit")})
}

// serveData answers /v1/sandboxes/{id}/…: the runner's own token check (sub = bound sandbox, else 404), then an echo,
// a 201 for POST /execs and a slow NDJSON stream for …/events.
func (runner *fakeRunner) serveData(writer http.ResponseWriter, request *http.Request) {
	runner.dataCalls.Add(1)
	parts := strings.SplitN(strings.TrimPrefix(request.URL.Path, "/v1/sandboxes/"), "/", 2)
	runner.mutex.Lock()
	runner.lastHeaders = request.Header.Clone()
	runner.lastPath = request.URL.Path
	bound := runner.sandbox
	released := runner.released[parts[0]]
	runner.mutex.Unlock()
	if released {
		writeJSON(writer, 410, map[string]string{"error": "SANDBOX_GONE"})
		return
	}
	claims, err := runner.verifiers[AudienceData].verify(bearerToken(request.Header.Get("Authorization")), AudienceData, time.Now())
	if err != nil {
		runner.refuse(writer, 401, "TOKEN_INVALID", "TOKEN_INVALID")
		return
	}
	if !runner.boundToMe(claims) {
		runner.refuse(writer, 401, "RUNNER_MISMATCH", "TOKEN_INVALID")
		return
	}
	if bound == nil || claims.Subject != bound.SandboxID || parts[0] != bound.SandboxID {
		writeJSON(writer, 404, map[string]string{"error": "SANDBOX_NOT_FOUND"})
		return
	}
	rest := ""
	if len(parts) == 2 {
		rest = parts[1]
	}
	switch {
	case request.Method == "POST" && rest == "execs":
		writeJSON(writer, 201, map[string]any{"execId": "ex_42", "state": "running"})
	case strings.HasSuffix(rest, "/events"):
		writer.Header().Set("Content-Type", "application/x-ndjson")
		writer.WriteHeader(200)
		writer.Write([]byte(`{"type":"stdout","seq":1,"data":"first"}` + "\n"))
		writer.(http.Flusher).Flush()
		time.Sleep(400 * time.Millisecond)
		writer.Write([]byte(`{"type":"end","reason":"exit","next":2}` + "\n"))
	case strings.HasPrefix(rest, "files/") && request.Method == "GET":
		writeJSON(writer, 404, map[string]string{"error": "FILE_NOT_FOUND"})
	default:
		size, _ := io.Copy(io.Discard, request.Body)
		writeJSON(writer, 200, map[string]any{"method": request.Method, "path": request.URL.Path, "query": request.URL.RawQuery, "bodyBytes": size})
	}
}

type syncBuffer struct {
	mutex  sync.Mutex
	buffer bytes.Buffer
}

func (buffer *syncBuffer) Write(data []byte) (int, error) {
	buffer.mutex.Lock()
	defer buffer.mutex.Unlock()
	return buffer.buffer.Write(data)
}

func (buffer *syncBuffer) String() string {
	buffer.mutex.Lock()
	defer buffer.mutex.Unlock()
	return buffer.buffer.String()
}

type testKey struct {
	id    string
	value string
	hash  string
}

func makeTestKey(id string) testKey {
	value := "sbk_" + id + "_" + randomToken(32)
	sum := sha256.Sum256([]byte(value))
	return testKey{id: id, value: value, hash: hex.EncodeToString(sum[:])}
}

type harness struct {
	t          *testing.T
	broker     *Broker
	server     *httptest.Server
	keys       *testKeys
	store      *memoryLedgerStore
	signer     ringSigner
	verifier   ringVerifier
	discoverer *staticDiscoverer
	runners    []*fakeRunner
	audit      *syncBuffer
	apiKeys    map[string]testKey
}

type harnessOptions struct {
	runners    int
	tenantYAML func(keys map[string]testKey) string
	config     func(*Config)
	// prepare changes the broker before its server starts (timeouts of a test)
	prepare func(*Broker)
}

// defaultTenants: tenant alpha with an all-scopes key and a read-only key ("reader"), tenant beta with all scopes.
func defaultTenants(keys map[string]testKey) string {
	return fmt.Sprintf(`apiVersion: v1
issuer: sandbox.test
pools:
  default: {endpoints: [runner.invalid], runtimeClass: gvisor}
  other: {endpoints: [other.invalid]}
tenants:
  - id: alpha
    keys:
      - {id: %s, sha256: %s, scopes: [sandboxes:create, sandboxes:read, sandboxes:release, sandboxes:connect, sandboxes:inspect]}
      - {id: %s, sha256: %s, scopes: [sandboxes:read]}
    pools: [default]
    quota: {liveSandboxes: 4, createPerMinute: 60}
    limits: {maxLifetimeSeconds: 86400, maxIdleSeconds: 7200, maxExecSeconds: 1800}
    audit: {commandText: hash}
  - id: beta
    keys:
      - {id: %s, sha256: %s, scopes: [sandboxes:create, sandboxes:read, sandboxes:release, sandboxes:connect, sandboxes:inspect]}
    pools: [default]
`, keys["alpha"].id, keys["alpha"].hash, keys["reader"].id, keys["reader"].hash, keys["beta"].id, keys["beta"].hash)
}

func newHarness(t *testing.T, options harnessOptions) *harness {
	t.Helper()
	keys := map[string]testKey{"alpha": makeTestKey("alphakey0001"), "reader": makeTestKey("readerkey001"), "beta": makeTestKey("betakey00001")}
	tenantYAML := defaultTenants
	if options.tenantYAML != nil {
		tenantYAML = options.tenantYAML
	}
	tenants, err := parseTenantFile([]byte(tenantYAML(keys)))
	if err != nil {
		t.Fatal(err)
	}
	testKeys := newTestKeys(t, tenants.Issuer)
	config := Config{Roles: map[string]bool{"api": true, "edge": true}, PollInterval: time.Second, GatewayHeaders: []string{"X-Gateway-Token"}}
	if options.config != nil {
		options.config(&config)
	}
	discoverer := &staticDiscoverer{pools: map[string][]RunnerAddress{}}
	audit := &syncBuffer{}
	store := newMemoryLedgerStore()
	broker := newBroker(config, tenants, testKeys.ring, store, discoverer, audit, slog.New(slog.NewTextHandler(io.Discard, nil)))
	broker.expiryWindow = 0
	if err := broker.ledger.load(context.Background()); err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, broker: broker, keys: testKeys, store: store, signer: ringSigner{testKeys.ring}, verifier: ringVerifier{testKeys.ring},
		discoverer: discoverer, audit: audit, apiKeys: keys}
	runnerCount := options.runners
	if runnerCount == 0 {
		runnerCount = 1
	}
	for range runnerCount {
		h.addRunner("default")
	}
	broker.table.refresh(context.Background())
	if options.prepare != nil {
		options.prepare(broker)
	}
	h.server = httptest.NewServer(broker.publicHandler())
	t.Cleanup(h.server.Close)
	return h
}

func (h *harness) addRunner(pool string) *fakeRunner {
	runner := newFakeRunner(h.t, h.keys.ring, pool)
	h.discoverer.mutex.Lock()
	h.discoverer.pools[pool] = append(h.discoverer.pools[pool], runner.address)
	h.discoverer.mutex.Unlock()
	h.runners = append(h.runners, runner)
	return runner
}

type answer struct {
	status int
	header http.Header
	body   map[string]any
	raw    string
}

func (h *harness) call(method, path string, headers map[string]string, body any) answer {
	h.t.Helper()
	var reader io.Reader
	switch value := body.(type) {
	case nil:
	case string:
		reader = strings.NewReader(value)
	case []byte:
		reader = bytes.NewReader(value)
	default:
		encoded, _ := json.Marshal(value)
		reader = bytes.NewReader(encoded)
	}
	request, err := http.NewRequest(method, h.server.URL+path, reader)
	if err != nil {
		h.t.Fatal(err)
	}
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		h.t.Fatal(err)
	}
	defer response.Body.Close()
	content, _ := io.ReadAll(response.Body)
	result := answer{status: response.StatusCode, header: response.Header, raw: string(content)}
	json.Unmarshal(content, &result.body)
	return result
}

func (h *harness) control(key, method, path string, body any) answer {
	h.t.Helper()
	return h.call(method, path, map[string]string{"X-API-Key": h.apiKeys[key].value}, body)
}

func (h *harness) data(token, method, path string, body any, headers ...string) answer {
	h.t.Helper()
	all := map[string]string{"Authorization": "Bearer " + token}
	for index := 0; index+1 < len(headers); index += 2 {
		all[headers[index]] = headers[index+1]
	}
	return h.call(method, path, all, body)
}

// create makes a sandbox for a tenant key and answers sandboxId and token.
func (h *harness) create(key, workspaceKey string) (string, string) {
	h.t.Helper()
	created := h.control(key, "POST", "/v1/sandboxes", map[string]any{"workspaceKey": workspaceKey})
	if created.status != 201 && created.status != 200 {
		h.t.Fatalf("create %s: %d %s", workspaceKey, created.status, created.raw)
	}
	return created.body["sandboxId"].(string), created.body["token"].(string)
}

// settle waits (≤ 3 s) until the actions of the polls have run.
func (h *harness) settle() {
	h.t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for h.broker.actionsPending.Load() > 0 {
		if time.Now().After(deadline) {
			h.t.Fatal("poll actions still running after 3 s")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// eventually polls cond (≤ 3 s).
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("not within 3 s: %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// runnerOf answers the fake runner holding a sandbox.
func (h *harness) runnerHolding(id string) *fakeRunner {
	for _, runner := range h.runners {
		runner.mutex.Lock()
		holds := runner.sandbox != nil && runner.sandbox.SandboxID == id
		runner.mutex.Unlock()
		if holds {
			return runner
		}
	}
	return nil
}

func expectError(t *testing.T, got answer, status int, code string) {
	t.Helper()
	if got.status != status || got.body["error"] != code {
		t.Fatalf("want %d %s, got %d %s", status, code, got.status, got.raw)
	}
	if got.body["requestId"] == nil || got.header.Get("X-Request-Id") == "" {
		t.Fatalf("error without requestId: %s", got.raw)
	}
}

// auditLines answers the audit records written so far.
func auditLines(buffer *syncBuffer) []auditRecord {
	var records []auditRecord
	for _, raw := range strings.Split(strings.TrimSpace(buffer.String()), "\n") {
		var record auditRecord
		if raw != "" && json.Unmarshal([]byte(raw), &record) == nil {
			records = append(records, record)
		}
	}
	return records
}

// waitAudit polls (≤ 2 s) until the audit buffer holds a record that matches: the line is written when the handler
// returns, which can be after the client has read the whole answer.
func waitAudit(t *testing.T, buffer *syncBuffer, match func(auditRecord) bool) auditRecord {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		for _, record := range auditLines(buffer) {
			if match(record) {
				return record
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("no matching audit line within 2 s:\n%s", buffer.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func byRoute(route string) func(auditRecord) bool {
	return func(record auditRecord) bool { return record.Kind == "call" && record.Route == route }
}

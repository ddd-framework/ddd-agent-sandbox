package main

// Isolation tests of the runner key, signed status, runner-bound tokens, receipts and the binding ledger (plan §7.2:
// X-S6 … X-S11, T-S2, T-S3 2.0.0 part).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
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

// metricsText answers the broker's /metrics.
func metricsText(broker *Broker) string {
	recorder := httptest.NewRecorder()
	broker.serveMetrics(recorder, httptest.NewRequest("GET", "/metrics", nil))
	return recorder.Body.String()
}

// otherRunner answers a runner that does not hold the sandbox.
func (h *harness) otherRunner(id string) *fakeRunner {
	holder := h.runnerHolding(id)
	for _, runner := range h.runners {
		if runner != holder {
			return runner
		}
	}
	return nil
}

// X-S6: a compromised runner reports another runner's sandbox and its workspace key (without a receipt, and with
// the receipt it captured from the true holder). Its entry is refused, it turns suspect; a create of that workspace
// key answers the ledger's sandbox on the true holder, and calls go there.
func TestXS6LyingRunner(t *testing.T) {
	for _, variant := range []string{"no receipt", "captured receipt of the holder"} {
		t.Run(variant, func(t *testing.T) {
			h := newHarness(t, harnessOptions{runners: 2})
			id, token := h.create("alpha", "ws-y")
			holder, liar := h.runnerHolding(id), h.otherRunner(id)
			holder.mutex.Lock()
			captured := holder.receipt
			holder.mutex.Unlock()
			liar.mutex.Lock()
			liar.statusHook = func(answer map[string]any) {
				sandbox := map[string]any{"sandboxId": id, "tenant": "alpha", "workspaceKey": "ws-y", "generation": 1}
				if variant != "no receipt" {
					sandbox["receipt"] = captured
				}
				answer["state"], answer["sandbox"] = RunnerBusy, sandbox
			}
			liar.mutex.Unlock()
			h.broker.table.refresh(context.Background())
			h.settle()
			if !h.broker.table.isSuspect(liar.address) || h.broker.table.isSuspect(holder.address) {
				t.Fatalf("suspect: liar %v, holder %v", h.broker.table.isSuspect(liar.address), h.broker.table.isSuspect(holder.address))
			}
			if !strings.Contains(metricsText(h.broker), `sandbox_runner_suspect{pool="default"} 1`) {
				t.Fatalf("metric:\n%s", metricsText(h.broker))
			}
			if entry := h.broker.table.sandbox(id); entry == nil || entry.Runner.InternalURL != holder.address.InternalURL {
				t.Fatalf("the table routes %s to %+v", id, entry)
			}
			again := h.control("alpha", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "ws-y"})
			if again.status != 200 || again.body["sandboxId"] != id || again.body["created"] != false {
				t.Fatalf("create of the workspace key: %d %s", again.status, again.raw)
			}
			liarCalls, holderCalls := liar.dataCalls.Load(), holder.dataCalls.Load()
			for _, use := range []string{token, again.body["token"].(string)} {
				if got := h.data(use, "GET", "/v1/sandboxes/"+id+"/manifest", nil); got.status != 200 {
					t.Fatalf("call: %d %s", got.status, got.raw)
				}
			}
			if liar.dataCalls.Load() != liarCalls || holder.dataCalls.Load() != holderCalls+2 {
				t.Fatal("a call reached the lying runner")
			}
			// a suspect runner is never offered for a bind, even once it answers idle again
			liar.mutex.Lock()
			liar.statusHook = nil
			liar.mutex.Unlock()
			h.broker.table.refresh(context.Background())
			for _, address := range h.broker.table.idleRunners("default") {
				if address.InternalURL == liar.address.InternalURL {
					t.Fatal("a suspect runner is offered for a bind")
				}
			}
			expectError(t, h.control("alpha", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "ws-other"}), 503, "CAPACITY_EXHAUSTED")
		})
	}
}

// A runner that once signed and then answers unsigned (or with a bad signature), or changes its key without a new
// boot id, turns suspect; a restart (new key and boot id) does not.
func TestRunnerSignatureAndKeyChanges(t *testing.T) {
	for _, variant := range []string{"unsigned", "bad signature", "key changed, same boot"} {
		t.Run(variant, func(t *testing.T) {
			h := newHarness(t, harnessOptions{runners: 1})
			runner := h.runners[0]
			runner.mutex.Lock()
			switch variant {
			case "unsigned":
				runner.unsigned = true
			case "bad signature":
				// signed with a key other than the one the answer names
				other := newFakeRunner(t, h.keys.ring, "default")
				runner.privateKey = other.privateKey
			case "key changed, same boot":
				boot := runner.bootID
				runner.newIdentity()
				runner.bootID = boot
			}
			runner.mutex.Unlock()
			h.broker.table.refresh(context.Background())
			if !h.broker.table.isSuspect(runner.address) {
				t.Fatal("not suspect")
			}
			if len(h.broker.table.idleRunners("default")) != 0 {
				t.Fatal("offered for a bind")
			}
		})
	}
	h := newHarness(t, harnessOptions{runners: 1})
	h.runners[0].restart()
	h.broker.table.refresh(context.Background())
	if h.broker.table.isSuspect(h.runners[0].address) || len(h.broker.table.idleRunners("default")) != 1 {
		t.Fatal("a restart made the runner suspect")
	}
}

// A runner that never signed (a runner before 2.0.0) is never offered for a bind (fail closed).
func TestUnsignedRunnerIsNeverOffered(t *testing.T) {
	h := newHarness(t, harnessOptions{runners: 1, prepare: func(broker *Broker) {}})
	fresh := newFakeRunner(t, h.keys.ring, "default")
	fresh.unsigned = true
	h.discoverer.mutex.Lock()
	h.discoverer.pools["default"] = []RunnerAddress{fresh.address}
	h.discoverer.mutex.Unlock()
	h.broker.table.refresh(context.Background())
	if len(h.broker.table.idleRunners("default")) != 0 || h.broker.table.isSuspect(fresh.address) {
		t.Fatal("an unsigned runner is offered (or suspect without having signed)")
	}
}

// X-S7: an internal token captured on R1 is refused by R2 (bound to R1's key and boot); the broker mints a token per
// runner.
func TestXS7InternalTokenReplayToAnotherRunner(t *testing.T) {
	h := newHarness(t, harnessOptions{runners: 2})
	id, _ := h.create("alpha", "ws-7")
	holder, other := h.runnerHolding(id), h.otherRunner(id)
	captured, err := h.broker.keys.internalToken(holder.identity(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, probe := range []struct{ method, path string }{
		{"POST", "/internal/v1/sandboxes/" + id + "/release"}, {"PATCH", "/internal/v1/sandboxes/" + id},
		{"POST", "/internal/v1/bind"}, {"GET", "/internal/v1/sandboxes/" + id + "/processes"},
	} {
		request, _ := http.NewRequest(probe.method, other.address.InternalURL+probe.path, strings.NewReader("{}"))
		request.Header.Set("Authorization", "Bearer "+captured)
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != 401 {
			t.Fatalf("%s %s on another runner: %d", probe.method, probe.path, response.StatusCode)
		}
	}
	if other.refusalCount("RUNNER_MISMATCH") != 4 {
		t.Fatalf("refusals by reason: %v", other.refusals)
	}
	// the broker's own tokens differ per runner
	second, _ := h.broker.keys.internalToken(other.identity(), time.Now())
	if second == captured {
		t.Fatal("one internal token for two runners")
	}
	claims, err := h.verifier.verify(captured, AudienceInternal, time.Now())
	if err != nil || claims.RunnerKey != holder.identity().Fingerprint || claims.Boot != holder.identity().BootID {
		t.Fatalf("internal token claims: %+v %v", claims, err)
	}
	if _, err := h.broker.keys.internalToken(RunnerIdentity{}, time.Now()); err == nil {
		t.Fatal("an internal token without the runner's identity")
	}
}

// X-S8: a data token is bound to its runner's key and boot. R1 receives the caller's token and accepts it; replayed
// against R2 it is refused; at the edge it is refused for another sandbox.
func TestXS8BoundDataToken(t *testing.T) {
	h := newHarness(t, harnessOptions{runners: 2})
	id, token := h.create("alpha", "ws-8")
	otherID, _ := h.create("alpha", "ws-8b")
	holder := h.runnerHolding(id)
	claims, err := h.verifier.verify(token, AudienceData, time.Now())
	if err != nil || claims.RunnerKey != holder.identity().Fingerprint || claims.Boot != holder.identity().BootID {
		t.Fatalf("data token not bound to its runner: %+v %v", claims, err)
	}
	if got := h.data(token, "GET", "/v1/sandboxes/"+id+"/manifest", nil); got.status != 200 {
		t.Fatalf("through the edge: %d %s", got.status, got.raw)
	}
	holder.mutex.Lock()
	received := holder.lastHeaders.Get("Authorization")
	holder.mutex.Unlock()
	if received != "Bearer "+token {
		t.Fatal("the runner did not receive the caller's token unchanged")
	}
	// replay of the captured token against the other runner's data port, on that runner's own sandbox path
	other := h.runnerHolding(otherID)
	request, _ := http.NewRequest("GET", other.address.DataURL+"/v1/sandboxes/"+otherID+"/manifest", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 401 || other.refusalCount("RUNNER_MISMATCH") != 1 {
		t.Fatalf("replay on another runner: %d %v", response.StatusCode, other.refusals)
	}
	expectError(t, h.data(token, "GET", "/v1/sandboxes/"+otherID+"/manifest", nil), 404, "SANDBOX_NOT_FOUND")
	// a token of the sandbox minted for another runner identity (a restarted holder) is refused at the edge
	stale := h.signer.sign(Claims{Audience: AudienceData, Subject: id, Tenant: "alpha", Gen: 1, Scopes: []string{"files"},
		ExpiresAt: time.Now().Add(time.Hour).Unix(), RunnerKey: other.identity().Fingerprint, Boot: other.identity().BootID}, time.Now())
	expectError(t, h.data(stale, "GET", "/v1/sandboxes/"+id+"/manifest", nil), 401, "TOKEN_INVALID")
	unbound := h.signer.sign(Claims{Audience: AudienceData, Subject: id, Tenant: "alpha", Gen: 1, Scopes: []string{"files"},
		ExpiresAt: time.Now().Add(time.Hour).Unix()}, time.Now())
	expectError(t, h.data(unbound, "GET", "/v1/sandboxes/"+id+"/manifest", nil), 401, "TOKEN_INVALID")
}

// X-S9: with every key the edge holds (the data public key, the status signing key) no internal or data token a
// runner accepts can be made.
func TestXS9EdgeKeysForgeNothing(t *testing.T) {
	h := newHarness(t, harnessOptions{runners: 1})
	id, _ := h.create("alpha", "ws-9")
	runner := h.runners[0]
	identity := runner.identity()
	statusKey := h.keys.private[AudienceStatus]
	now := time.Now()
	// the edge's ring: data verifier, status signer, nothing else
	edgeRing := newKeyRing()
	edgeRing.verifiers[AudienceData] = h.keys.ring.verifiers[AudienceData]
	edgeRing.signers[AudienceStatus] = h.keys.ring.signers[AudienceStatus]
	if edgeRing.signerFor(AudienceData) != nil || edgeRing.signerFor(AudienceInternal) != nil || edgeRing.signerFor(AudienceReceipt) != nil {
		t.Fatal("the edge ring holds a private key a runner accepts")
	}
	forged := map[string]string{}
	for _, kid := range []string{"status-k1", "internal-k1", "data-k1"} {
		signer := newSigner(kid, statusKey, "sandbox.test")
		base := Claims{Subject: "broker", Scopes: []string{"internal"}, ExpiresAt: now.Add(time.Minute).Unix(), RunnerKey: identity.Fingerprint, Boot: identity.BootID}
		internal := base
		internal.Audience = AudienceInternal
		forged["internal/"+kid] = signer.sign(internal, now)
		data := Claims{Audience: AudienceData, Subject: id, Tenant: "alpha", Gen: 1, Scopes: []string{"exec", "files"},
			ExpiresAt: now.Add(time.Minute).Unix(), RunnerKey: identity.Fingerprint, Boot: identity.BootID}
		forged["data/"+kid] = signer.sign(data, now)
		receipt := Claims{Audience: AudienceReceipt, Subject: id, Tenant: "alpha", Gen: 1, Version: 99, ExpiresAt: now.Add(time.Hour).Unix(),
			RunnerKey: identity.Fingerprint, Boot: identity.BootID}
		forged["receipt/"+kid] = signer.sign(receipt, now)
	}
	// a genuine status token is no internal token either
	statusToken, _ := edgeRing.statusToken(now)
	forged["status token"] = statusToken
	for name, token := range forged {
		for _, probe := range []struct{ method, path string }{
			{"POST", "/internal/v1/sandboxes/" + id + "/release"}, {"PATCH", "/internal/v1/sandboxes/" + id},
			{"POST", "/internal/v1/bind"}, {"GET", "/internal/v1/sandboxes/" + id + "/files"},
		} {
			request, _ := http.NewRequest(probe.method, runner.address.InternalURL+probe.path, strings.NewReader(`{"receipt":"`+token+`"}`))
			request.Header.Set("Authorization", "Bearer "+token)
			response, err := http.DefaultClient.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			response.Body.Close()
			if response.StatusCode != 401 {
				t.Fatalf("%s on %s %s: %d", name, probe.method, probe.path, response.StatusCode)
			}
		}
		request, _ := http.NewRequest("GET", runner.address.DataURL+"/v1/sandboxes/"+id+"/manifest", nil)
		request.Header.Set("Authorization", "Bearer "+token)
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != 401 {
			t.Fatalf("%s on the data API: %d", name, response.StatusCode)
		}
		if strings.HasPrefix(name, "data/") {
			expectError(t, h.data(token, "GET", "/v1/sandboxes/"+id+"/manifest", nil), 401, "TOKEN_INVALID")
		}
	}
	runner.mutex.Lock()
	bound := runner.sandbox != nil && runner.sandbox.SandboxID == id && runner.receiptVersion == 1
	runner.mutex.Unlock()
	if !bound {
		t.Fatal("a forged call changed the runner")
	}
}

// X-S10: after each mutation (PATCH, revocation, release) the runner presents an earlier receipt; the table refuses
// it, the runner turns suspect, the ledger keeps its version. The runner itself refuses a receipt that is not newer.
func TestXS10ReceiptRollback(t *testing.T) {
	type step struct {
		name   string
		mutate func(h *harness, id string)
	}
	for _, mutation := range []step{
		{"PATCH", func(h *harness, id string) {
			if got := h.control("alpha", "PATCH", "/v1/sandboxes/"+id, map[string]any{"extendLifetimeSeconds": 60}); got.status != 200 {
				h.t.Fatalf("PATCH: %d %s", got.status, got.raw)
			}
		}},
		{"revocation", func(h *harness, id string) {
			if got := h.control("alpha", "POST", "/v1/sandboxes/"+id+"/token", map[string]any{"revokeOlder": true}); got.status != 200 {
				h.t.Fatalf("revokeOlder: %d %s", got.status, got.raw)
			}
		}},
		{"release", func(h *harness, id string) {
			if got := h.control("alpha", "DELETE", "/v1/sandboxes/"+id, nil); got.status != 200 {
				h.t.Fatalf("DELETE: %d %s", got.status, got.raw)
			}
		}},
	} {
		t.Run(mutation.name, func(t *testing.T) {
			h := newHarness(t, harnessOptions{runners: 1})
			created := h.control("alpha", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "ws-10", "maxLifetimeSeconds": 3600})
			id := created.body["sandboxId"].(string)
			runner := h.runners[0]
			runner.mutex.Lock()
			first, firstSandbox := runner.receipt, *runner.sandbox
			runner.mutex.Unlock()
			mutation.mutate(h, id)
			before := h.broker.ledger.live("alpha", id)
			if mutation.name != "release" {
				// the runner itself refuses the older receipt (anti-rollback)
				request, _ := http.NewRequest("PATCH", runner.address.InternalURL+"/internal/v1/sandboxes/"+id,
					strings.NewReader(`{"receipt":"`+first+`","expiresAt":"`+firstSandbox.ExpiresAt+`"}`))
				token, _ := h.broker.keys.internalToken(runner.identity(), time.Now())
				request.Header.Set("Authorization", "Bearer "+token)
				response, err := http.DefaultClient.Do(request)
				if err != nil {
					t.Fatal(err)
				}
				response.Body.Close()
				if response.StatusCode != 409 {
					t.Fatalf("an older receipt at the runner: %d", response.StatusCode)
				}
			}
			runner.mutex.Lock()
			runner.statusHook = func(answer map[string]any) {
				view := map[string]any{"sandboxId": id, "tenant": "alpha", "workspaceKey": "ws-10", "generation": 1, "receipt": first,
					"createdAt": firstSandbox.CreatedAt, "expiresAt": firstSandbox.ExpiresAt}
				answer["state"], answer["sandbox"] = RunnerBusy, view
			}
			runner.mutex.Unlock()
			h.broker.table.refresh(context.Background())
			h.settle()
			if !h.broker.table.isSuspect(runner.address) {
				t.Fatal("the runner presenting an older receipt is not suspect")
			}
			after := h.broker.ledger.live("alpha", id)
			if mutation.name == "release" {
				if after != nil || !h.broker.ledger.tombstoned("alpha", id) {
					t.Fatal("the release came back")
				}
				return
			}
			if after == nil || after.Version != before.Version || after.Version != 2 {
				t.Fatalf("ledger version: before %+v after %+v", before, after)
			}
		})
	}
}

// X-S11: R1's pod is gone and a new pod R2 answers on R1's address with another key: none of R1's bindings attach
// to it, they are tombstoned. A runner absent for lostRunnerSeconds has its bindings tombstoned; when it returns, its
// old binding is released, never resumed.
func TestXS11AddressReuse(t *testing.T) {
	h := newHarness(t, harnessOptions{runners: 1})
	id, token := h.create("alpha", "ws-11")
	runner := h.runners[0]
	old := runner.identity()
	runner.restart()
	h.broker.table.refresh(context.Background())
	h.settle()
	if h.broker.ledger.live("alpha", id) != nil || !h.broker.ledger.tombstoned("alpha", id) {
		t.Fatal("R1's binding is still live after another key answered on its address")
	}
	if address := h.broker.table.runnerOf(old); address != nil {
		t.Fatal("the old identity is still present")
	}
	expectError(t, h.data(token, "GET", "/v1/sandboxes/"+id+"/manifest", nil), 410, "SANDBOX_GONE")
	expectError(t, h.control("alpha", "GET", "/v1/sandboxes/"+id, nil), 410, "SANDBOX_GONE")
	// the new pod is a fresh runner: it takes a bind
	if again := h.control("alpha", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "ws-11"}); again.status != 201 || again.body["sandboxId"] == id {
		t.Fatalf("create on the new pod: %d %s", again.status, again.raw)
	}

	// lost and back
	h2 := newHarness(t, harnessOptions{runners: 2})
	lostID, _ := h2.create("alpha", "ws-lost")
	lost := h2.runnerHolding(lostID)
	h2.broker.table.lostRunner = 200 * time.Millisecond
	h2.broker.table.lostAfter = 0
	h2.discoverer.mutex.Lock()
	all := h2.discoverer.pools["default"]
	var kept []RunnerAddress
	for _, address := range all {
		if address.InternalURL != lost.address.InternalURL {
			kept = append(kept, address)
		}
	}
	h2.discoverer.pools["default"] = kept
	h2.discoverer.mutex.Unlock()
	var silent atomic.Bool
	silent.Store(true)
	wrapInternal(lost, func(inner http.Handler) http.Handler {
		return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			if silent.Load() {
				writer.WriteHeader(503)
				return
			}
			inner.ServeHTTP(writer, request)
		})
	})
	h2.broker.table.refresh(context.Background())
	if h2.broker.ledger.live("alpha", lostID) == nil {
		t.Fatal("tombstoned before lostRunnerSeconds")
	}
	time.Sleep(250 * time.Millisecond)
	h2.broker.table.refresh(context.Background())
	h2.settle()
	if h2.broker.ledger.live("alpha", lostID) != nil || !h2.broker.ledger.tombstoned("alpha", lostID) {
		t.Fatal("the lost runner's binding is still live after lostRunnerSeconds")
	}
	// it returns with the same key and boot and still reports the sandbox: released, never resumed
	silent.Store(false)
	h2.discoverer.mutex.Lock()
	h2.discoverer.pools["default"] = all
	h2.discoverer.mutex.Unlock()
	h2.broker.table.refresh(context.Background())
	h2.settle()
	eventually(t, "the returned runner releases its old sandbox", func() bool {
		lost.mutex.Lock()
		defer lost.mutex.Unlock()
		return lost.sandbox == nil && lost.released[lostID]
	})
	if h2.broker.table.sandbox(lostID) != nil || h2.broker.table.isSuspect(lost.address) {
		t.Fatal("the old binding was resumed (or the runner made suspect for an owed release)")
	}
}

// T-S2: a released sandbox's data and transfer tokens are refused within 2 s at the edge and at a separate transfer
// role reading the api's bindings feed; a revoked generation's transfer token too; a binding newer than the view is
// fetched on its first use; while the api is unreachable every transfer call answers 503 ROUTING_STALE once the view
// is older than the staleness bound.
func TestTS2TombstonesAndRoutingStale(t *testing.T) {
	if maxFeedStalenessSeconds != 5 {
		t.Fatalf("maxFeedStalenessSeconds is %d, the design says 5", maxFeedStalenessSeconds)
	}
	directory := t.TempDir()
	os.WriteFile(filepath.Join(directory, "alpha"), []byte("alpha-credential\n"), 0o600)
	drive := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		io.Copy(io.Discard, request.Body)
		writer.Write([]byte("blob"))
	}))
	defer drive.Close()
	tenantYAML := func(keys map[string]testKey) string {
		return strings.Replace(defaultTenants(keys), "    audit: {commandText: hash}\n",
			"    audit: {commandText: hash}\n    drive: {upstream: \""+drive.URL+"\", credentialFile: "+filepath.Join(directory, "alpha")+"}\n", 1)
	}
	h := newHarness(t, harnessOptions{runners: 2, tenantYAML: tenantYAML, config: func(config *Config) { config.TransferURL = "http://transfer.invalid" }})
	tenants, err := parseTenantFile([]byte(tenantYAML(h.apiKeys)))
	if err != nil {
		t.Fatal(err)
	}
	// the transfer role alone: transfer public keys and the status signing key
	transferRing := newKeyRing()
	transferRing.verifiers[AudienceTransfer] = h.keys.ring.verifiers[AudienceTransfer]
	transferRing.signers[AudienceStatus] = h.keys.ring.signers[AudienceStatus]
	transfer := newBroker(Config{Roles: map[string]bool{"transfer": true}, APIURL: h.server.URL}, tenants, transferRing, nil, nil,
		&syncBuffer{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := transfer.loadCredentials(); err != nil {
		t.Fatal(err)
	}
	transfer.feed.interval, transfer.feed.staleness = 100*time.Millisecond, 600*time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	transferServer := httptest.NewServer(transfer.transferHandler())
	defer transferServer.Close()
	proxyURL, _ := url.Parse(transferServer.URL)
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}}
	send := func(token string) (int, string) {
		request, _ := http.NewRequest("GET", drive.URL+"/drive-content/workingCopies/blobs/abc", nil)
		request.Header.Set("X-Transfer-Token", token)
		response, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		content, _ := io.ReadAll(response.Body)
		var decoded map[string]any
		json.Unmarshal(content, &decoded)
		code, _ := decoded["error"].(string)
		return response.StatusCode, code
	}
	// before the first poll (a transfer role just started, a sandbox just created): the call fetches the feed once
	// itself and passes; it is neither ROUTING_STALE nor refused
	id, dataToken := h.create("alpha", "ws-t2")
	holder := h.runnerHolding(id)
	holder.mutex.Lock()
	transferToken := holder.binds[len(holder.binds)-1].Transfer.Token
	holder.mutex.Unlock()
	if status, code := send(transferToken); status != 200 {
		t.Fatalf("first use before the first poll: %d %s", status, code)
	}
	// a sandbox created after the last fetch: the miss fetches again and passes
	fresher, _ := h.create("alpha", "ws-t2-new")
	fresherHolder := h.runnerHolding(fresher)
	fresherHolder.mutex.Lock()
	fresherToken := fresherHolder.binds[len(fresherHolder.binds)-1].Transfer.Token
	fresherHolder.mutex.Unlock()
	if status, code := send(fresherToken); status != 200 {
		t.Fatalf("a sandbox newer than the view: %d %s", status, code)
	}
	h.control("alpha", "DELETE", "/v1/sandboxes/"+fresher, nil)
	go transfer.feed.run(ctx)
	eventually(t, "the feed is fresh", func() bool { return transfer.feed.fresh(time.Now()) })
	if status, _ := send(transferToken); status != 200 {
		t.Fatalf("live sandbox: %d", status)
	}
	// revocation: the generation-1 transfer token ends; the runner got one of generation 2
	if revoked := h.control("alpha", "POST", "/v1/sandboxes/"+id+"/token", map[string]any{"revokeOlder": true}); revoked.status != 200 {
		t.Fatalf("revokeOlder: %s", revoked.raw)
	}
	holder.mutex.Lock()
	renewed := holder.patches[len(holder.patches)-1].Transfer.Token
	holder.mutex.Unlock()
	eventually(t, "the old generation's transfer token is refused", func() bool { status, _ := send(transferToken); return status == 403 })
	if status, _ := send(renewed); status != 200 {
		t.Fatalf("the new generation's transfer token: %d", status)
	}
	// release: refused within 2 s at transfer, at once at the edge
	released := time.Now()
	if deleted := h.control("alpha", "DELETE", "/v1/sandboxes/"+id, nil); deleted.status != 200 {
		t.Fatalf("DELETE: %s", deleted.raw)
	}
	expectError(t, h.data(dataToken, "GET", "/v1/sandboxes/"+id+"/manifest", nil), 410, "SANDBOX_GONE")
	eventually(t, "the released sandbox's transfer token is refused", func() bool { status, _ := send(renewed); return status == 403 })
	if waited := time.Since(released); waited > 2*time.Second {
		t.Fatalf("refused after %s", waited)
	}
	if !h.broker.ledger.tombstoned("alpha", id) {
		t.Fatal("no tombstone")
	}
	// the api unreachable: after the staleness bound every transfer call is 503 ROUTING_STALE
	other, _ := h.create("alpha", "ws-t2b")
	otherHolder := h.runnerHolding(other)
	otherHolder.mutex.Lock()
	otherToken := otherHolder.binds[len(otherHolder.binds)-1].Transfer.Token
	otherHolder.mutex.Unlock()
	eventually(t, "the new sandbox is live at transfer", func() bool { status, _ := send(otherToken); return status == 200 })
	h.server.Close()
	cut := time.Now()
	eventually(t, "ROUTING_STALE", func() bool { status, code := send(otherToken); return status == 503 && code == "ROUTING_STALE" })
	if waited := time.Since(cut); waited > transfer.feed.staleness+time.Second {
		t.Fatalf("ROUTING_STALE after %s", waited)
	}
	if !strings.Contains(metricsText(transfer), "sandbox_broker_routing_feed_age_seconds") {
		t.Fatal("no feed age metric")
	}
}

// The bindings feed: status token only, ETag and 304.
func TestBindingsFeed(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	id, _ := h.create("alpha", "ws-feed")
	statusToken, _ := h.broker.keys.statusToken(time.Now())
	internalToken, _ := h.broker.keys.internalToken(h.runners[0].identity(), time.Now())
	get := func(token, etag string) *http.Response {
		request, _ := http.NewRequest("GET", h.server.URL+"/internal/v1/bindings", nil)
		request.Header.Set("Authorization", "Bearer "+token)
		if etag != "" {
			request.Header.Set("If-None-Match", etag)
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		return response
	}
	for _, refused := range []string{"", internalToken, h.apiKeys["alpha"].value} {
		if response := get(refused, ""); response.StatusCode != 401 {
			t.Fatalf("bindings feed without a status token: %d", response.StatusCode)
		}
	}
	response := get(statusToken, "")
	var feed bindingsFeed
	json.NewDecoder(response.Body).Decode(&feed)
	response.Body.Close()
	if response.StatusCode != 200 || len(feed.Bindings) != 1 || feed.Bindings[0].SandboxID != id || feed.Epoch != 1 {
		t.Fatalf("feed: %d %+v", response.StatusCode, feed)
	}
	etag := response.Header.Get("ETag")
	if again := get(statusToken, etag); again.StatusCode != 304 {
		t.Fatalf("unchanged feed: %d", again.StatusCode)
	}
	h.control("alpha", "DELETE", "/v1/sandboxes/"+id, nil)
	changed := get(statusToken, etag)
	json.NewDecoder(changed.Body).Decode(&feed)
	changed.Body.Close()
	if changed.StatusCode != 200 || len(feed.Bindings) != 0 || len(feed.Tombstones) != 1 || feed.Tombstones[0].SandboxID != id {
		t.Fatalf("feed after the release: %d %+v", changed.StatusCode, feed)
	}
}

// T-S3 (2.0.0 part): churn within the write budget. Every write ≤ 64 KiB; above the budget creates and revocations
// answer 429 LEDGER_BUDGET while releases wait and are written; another tenant is unaffected; excess expiry PATCHes
// are coalesced; a tenant whose shard reaches 80 % gets 503 CAPACITY_EXHAUSTED on create, another tenant does not.
func TestTS3LedgerChurnAndWriteBudget(t *testing.T) {
	const budget = 64 << 10
	h := newHarness(t, harnessOptions{runners: 8, tenantYAML: func(keys map[string]testKey) string {
		tenants := strings.Replace(defaultTenants(keys), "maxExecSeconds: 1800}", fmt.Sprintf("maxExecSeconds: 1800, ledgerWriteBytesPerMinute: %d}", budget), 1)
		return strings.Replace(tenants, "quota: {liveSandboxes: 4, createPerMinute: 60}", "quota: {liveSandboxes: 8, createPerMinute: 100000, controlPerMinute: 100000}", 1)
	}})
	// a frozen clock: every write of the churn falls into one budget window
	var offset atomic.Int64
	frozen := time.Now()
	h.broker.ledger.now = func() time.Time { return frozen.Add(time.Duration(offset.Load())) }
	// a failing test must not leave a release waiting for the frozen clock (the server's Close would wait for it)
	t.Cleanup(func() { offset.Add(int64(time.Hour)) })
	liveID, _ := h.create("alpha", "alpha-live")
	writesBefore := len(h.store.writeSizes())
	sentBefore := ledgerBytes(h.broker, "alpha")
	// churn (create, release) until a release waits for budget or a create is refused
	var waiting chan answer
	var refused *answer
	for churned := 0; churned < 2000 && waiting == nil && refused == nil; churned++ {
		created := h.control("alpha", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": fmt.Sprintf("churn-%d", churned)})
		if created.status == 429 {
			refused = &created
			break
		}
		if created.status != 201 {
			t.Fatalf("churn create %d: %d %s", churned, created.status, created.raw)
		}
		done := make(chan answer, 1)
		go func(id string) { done <- h.control("alpha", "DELETE", "/v1/sandboxes/"+id, nil) }(created.body["sandboxId"].(string))
		select {
		case deleted := <-done:
			if deleted.status != 200 {
				t.Fatalf("churn delete %d: %d %s", churned, deleted.status, deleted.raw)
			}
		case <-time.After(300 * time.Millisecond):
			// the release waits for budget: it is never refused
			waiting = done
		}
	}
	// a waiting release may leave room for a smaller create: create until the budget refuses
	for extra := 0; refused == nil && extra < 3; extra++ {
		got := h.control("alpha", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": fmt.Sprintf("churn-over-%d", extra)})
		if got.status != 201 {
			refused = &got
		}
	}
	expectError(t, *refused, 429, "LEDGER_BUDGET")
	if refused.header.Get("Retry-After") == "" {
		t.Fatal("LEDGER_BUDGET without Retry-After")
	}
	// the other mutations of alpha are refused too; beta is unaffected
	// (a revocation writes fewer bytes than a create: it may fit the rest of the budget once or twice)
	revoked := h.control("alpha", "POST", "/v1/sandboxes/"+liveID+"/token", map[string]any{"revokeOlder": true})
	for attempt := 0; revoked.status == 200 && attempt < 5; attempt++ {
		revoked = h.control("alpha", "POST", "/v1/sandboxes/"+liveID+"/token", map[string]any{"revokeOlder": true})
	}
	expectError(t, revoked, 429, "LEDGER_BUDGET")
	betaID, _ := h.create("beta", "beta-ws")
	if sent := ledgerBytes(h.broker, "alpha") - sentBefore; sent > budget {
		t.Fatalf("alpha sent %v bytes in one minute, budget %d", sent, budget)
	}
	for _, size := range h.store.writeSizes()[writesBefore:] {
		if size > maxShardBytes {
			t.Fatalf("a ledger write of %d bytes", size)
		}
	}
	// a release above the budget waits for the window and is written; so is the waiting churn release
	releasing := make(chan answer, 1)
	go func() { releasing <- h.control("alpha", "DELETE", "/v1/sandboxes/"+liveID, nil) }()
	select {
	case early := <-releasing:
		if early.status != 200 {
			t.Fatalf("release above budget: %d %s", early.status, early.raw)
		}
		t.Log("the release fitted into the remaining budget")
	case <-time.After(300 * time.Millisecond):
		offset.Add(int64(61 * time.Second))
		select {
		case done := <-releasing:
			if done.status != 200 {
				t.Fatalf("release above budget: %d %s", done.status, done.raw)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("the release never landed")
		}
	}
	offset.Add(int64(61 * time.Second))
	if waiting != nil {
		select {
		case done := <-waiting:
			if done.status != 200 {
				t.Fatalf("the waiting churn release: %d %s", done.status, done.raw)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("the waiting churn release never landed")
		}
	}
	if !h.broker.ledger.tombstoned("alpha", liveID) {
		t.Fatal("no tombstone for the release above budget")
	}
	if !strings.Contains(metricsText(h.broker), `sandbox_broker_ledger_writes_total{tenant="alpha",result="budget"}`) {
		t.Fatalf("no budget refusals in the metrics:\n%s", metricsText(h.broker))
	}
	if h.broker.ledger.live("beta", betaID) == nil {
		t.Fatal("beta lost its sandbox")
	}
	h.broker.ledger.now = time.Now

	// coalescing: 20 expiry PATCHes of one sandbox within two windows make at most three writes
	h.broker.expiryWindow = 300 * time.Millisecond
	created := h.control("beta", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "coalesce", "maxLifetimeSeconds": 3600})
	coalesceID := created.body["sandboxId"].(string)
	startExpiry := parseTime(created.body["expiresAt"].(string))
	startVersion := h.broker.ledger.live("beta", coalesceID).Version
	var wait sync.WaitGroup
	statuses := make(chan int, 20)
	began := time.Now()
	for index := 0; index < 20; index++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			statuses <- h.control("beta", "PATCH", "/v1/sandboxes/"+coalesceID, map[string]any{"extendLifetimeSeconds": 1}).status
		}()
		time.Sleep(25 * time.Millisecond)
	}
	wait.Wait()
	close(statuses)
	for status := range statuses {
		if status != 200 {
			t.Fatalf("coalesced PATCH: %d", status)
		}
	}
	final := h.broker.ledger.live("beta", coalesceID)
	// at most one write per window the PATCHes spanned (plus the window still open at the start); measured, since a
	// slow machine stretches the 20 calls over more windows
	windows := int64(time.Since(began)/h.broker.expiryWindow) + 2
	if writes := final.Version - startVersion; writes < 1 || writes > windows || writes > 10 {
		t.Fatalf("20 expiry PATCHes over %d windows made %d ledger writes", windows-1, writes)
	}
	if want := startExpiry.Add(20 * time.Second); !parseTime(final.ExpiresAt).Equal(want) {
		t.Fatalf("coalesced expiry %s, want %s", final.ExpiresAt, want)
	}
	holder := h.runnerHolding(coalesceID)
	holder.mutex.Lock()
	runnerExpiry := holder.sandbox.ExpiresAt
	holder.mutex.Unlock()
	if !parseTime(runnerExpiry).Equal(parseTime(final.ExpiresAt)) {
		t.Fatalf("runner expiry %s, ledger %s", runnerExpiry, final.ExpiresAt)
	}

	// 80 %: a full alpha shard refuses alpha's creates only
	full := fullShard(t, 0)
	h.broker.ledger.mutex.Lock()
	state := h.broker.ledger.shardLocked("alpha", 0)
	state.payloadBytes = len(full)
	h.broker.ledger.mutex.Unlock()
	expectError(t, h.control("alpha", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "alpha-full"}), 503, "CAPACITY_EXHAUSTED")
	if got := h.control("beta", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "beta-after"}); got.status != 201 {
		t.Fatalf("beta while alpha is full: %d %s", got.status, got.raw)
	}
	if !strings.Contains(metricsText(h.broker), `sandbox_broker_ledger_shard_bytes_max{tenant="beta"}`) {
		t.Fatal("no shard size metric")
	}
}

// A shard at 80 % that keeps only expired tombstones and no live binding does not refuse the tenant's creates for
// good: the create prunes it (compare-and-set, size recomputed) before its capacity check.
func TestLedgerFullShardOfExpiredTombstonesIsPrunedBeforeACreate(t *testing.T) {
	h := newHarness(t, harnessOptions{runners: 2})
	var offset atomic.Int64
	frozen := time.Now()
	h.broker.ledger.now = func() time.Time { return frozen.Add(time.Duration(offset.Load())) }
	t.Cleanup(func() { offset.Add(int64(time.Hour)) })
	until := frozen.Add(ledgerTombstoneLifetime).UTC().Format(time.RFC3339)
	shard := LedgerShard{Epoch: 1}
	for len(mustJSON(shard)) < shardAlertBytes {
		shard.Tombstones = append(shard.Tombstones, LedgerTombstone{SandboxID: newSandboxID(),
			ReleasedAt: frozen.UTC().Format(time.RFC3339), Until: until})
	}
	name := ledgerShardName("alpha", 3)
	payload, err := h.store.Encode(name, mustJSON(shard), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.store.Put(context.Background(), name, payload, ""); err != nil {
		t.Fatal(err)
	}
	if err := h.broker.ledger.refreshShard(context.Background(), "alpha", 3, name); err != nil {
		t.Fatal(err)
	}
	if !h.broker.ledger.tenantFull("alpha") || len(h.broker.ledger.entries("alpha")) != 0 {
		t.Fatal("the fixture is not a full shard without live bindings")
	}
	// the tombstones still count: refused, nothing written
	writes := len(h.store.writeSizes())
	expectError(t, h.control("alpha", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "alpha-before"}), 503, "CAPACITY_EXHAUSTED")
	if got := len(h.store.writeSizes()); got != writes {
		t.Fatalf("a refused create wrote the ledger: %d → %d writes", writes, got)
	}
	// past the tombstones' time: the create prunes the shard and binds
	offset.Store(int64(ledgerTombstoneLifetime + time.Second))
	if created := h.control("alpha", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "alpha-after"}); created.status != 201 {
		t.Fatalf("create after the tombstones expired: %d %s", created.status, created.raw)
	}
	if h.broker.ledger.tenantFull("alpha") {
		t.Fatal("the pruned shard still counts as full")
	}
	h.broker.ledger.mutex.RLock()
	pruned := h.broker.ledger.tenant["alpha"].shards[3]
	tombstones, size := len(pruned.committed.Tombstones), pruned.payloadBytes
	h.broker.ledger.mutex.RUnlock()
	if tombstones != 0 || size >= shardAlertBytes {
		t.Fatalf("pruned shard: %d tombstones, %d bytes", tombstones, size)
	}
	stored, found, err := h.store.Get(context.Background(), name)
	if err != nil || !found || strings.Contains(string(stored.Data), until) {
		t.Fatalf("the store still keeps the expired tombstones (found %v, error %v)", found, err)
	}
}

// seedFullTombstoneShard puts shard 3 of alpha in the store and in memory: tombstones until it reaches 80 %, every
// one ending at expiredUntil, then (keptBytes > 0) tombstones ending an hour later until they alone take keptBytes of
// the shard. It answers the shard's name.
func seedFullTombstoneShard(t *testing.T, h *harness, frozen time.Time, keptBytes int) string {
	t.Helper()
	expiredUntil := frozen.Add(ledgerTombstoneLifetime).UTC().Format(time.RFC3339)
	keptUntil := frozen.Add(ledgerTombstoneLifetime + time.Hour).UTC().Format(time.RFC3339)
	released := frozen.UTC().Format(time.RFC3339)
	shard := LedgerShard{Epoch: 1}
	for len(mustJSON(shard)) < keptBytes {
		shard.Tombstones = append(shard.Tombstones, LedgerTombstone{SandboxID: newSandboxID(), ReleasedAt: released, Until: keptUntil})
	}
	for len(mustJSON(shard)) < shardAlertBytes {
		shard.Tombstones = append(shard.Tombstones, LedgerTombstone{SandboxID: newSandboxID(), ReleasedAt: released, Until: expiredUntil})
	}
	name := ledgerShardName("alpha", 3)
	payload, err := h.store.Encode(name, mustJSON(shard), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.store.Put(context.Background(), name, payload, ""); err != nil {
		t.Fatal(err)
	}
	if err := h.broker.ledger.refreshShard(context.Background(), "alpha", 3, name); err != nil {
		t.Fatal(err)
	}
	if !h.broker.ledger.tenantFull("alpha") {
		t.Fatal("the fixture shard is not full")
	}
	return name
}

// frozenLedgerClock freezes the ledger's clock; the offset moves it.
func frozenLedgerClock(t *testing.T, h *harness) (time.Time, *atomic.Int64) {
	var offset atomic.Int64
	frozen := time.Now()
	h.broker.ledger.now = func() time.Time { return frozen.Add(time.Duration(offset.Load())) }
	t.Cleanup(func() { offset.Add(int64(time.Hour * 24)) })
	return frozen, &offset
}

// Concurrent creates of a full tenant prune its shard once: the others find it pruned under the shard's write lock and
// write nothing.
func TestLedgerPruneOfAFullShardWritesOnceUnderConcurrentCreates(t *testing.T) {
	h := newHarness(t, harnessOptions{runners: 2})
	frozen, offset := frozenLedgerClock(t, h)
	seedFullTombstoneShard(t, h, frozen, 0)
	offset.Store(int64(ledgerTombstoneLifetime + time.Second))
	writes := len(h.store.writeSizes())
	var group sync.WaitGroup
	for range 16 {
		group.Add(1)
		go func() {
			defer group.Done()
			if err := h.broker.ledger.pruneFullShards(context.Background(), "alpha"); err != nil {
				t.Errorf("prune: %v", err)
			}
		}()
	}
	group.Wait()
	if got := len(h.store.writeSizes()) - writes; got != 1 {
		t.Fatalf("16 concurrent prunes of one full shard wrote %d times, want 1", got)
	}
	if h.broker.ledger.tenantFull("alpha") {
		t.Fatal("the pruned shard still counts as full")
	}
	// nothing expired any more: a further prune neither writes nor fails
	if err := h.broker.ledger.pruneFullShards(context.Background(), "alpha"); err != nil || len(h.store.writeSizes())-writes != 1 {
		t.Fatalf("a prune without expired tombstones: %v, %d writes", err, len(h.store.writeSizes())-writes)
	}
}

// A full shard whose expired tombstones do not bring it below 80 % is not written: the create stays refused and the
// tenant's write budget is not spent on it.
func TestLedgerFullShardThatStaysFullIsNotRewritten(t *testing.T) {
	h := newHarness(t, harnessOptions{runners: 2})
	frozen, offset := frozenLedgerClock(t, h)
	seedFullTombstoneShard(t, h, frozen, shardAlertBytes)
	// a few expired tombstones on top of a shard the kept ones fill alone
	h.broker.ledger.mutex.Lock()
	state := h.broker.ledger.tenant["alpha"].shards[3]
	state.committed.Tombstones = append(state.committed.Tombstones, LedgerTombstone{SandboxID: newSandboxID(),
		ReleasedAt: frozen.UTC().Format(time.RFC3339), Until: frozen.Add(ledgerTombstoneLifetime).UTC().Format(time.RFC3339)})
	h.broker.ledger.mutex.Unlock()
	offset.Store(int64(ledgerTombstoneLifetime + time.Second))
	writes := len(h.store.writeSizes())
	for range 5 {
		expectError(t, h.control("alpha", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "alpha-full"}), 503, "CAPACITY_EXHAUSTED")
	}
	if got := len(h.store.writeSizes()) - writes; got != 0 {
		t.Fatalf("refused creates on a shard that stays full wrote the ledger %d times", got)
	}
}

// Another replica pruned the shard already (this replica's copy is stale): the prune's compare-and-set conflicts, the
// fresh read keeps no expired tombstone, nothing more is written for it and the create binds.
func TestLedgerPruneAfterAnotherReplicaPrunedWritesNothing(t *testing.T) {
	h := newHarness(t, harnessOptions{runners: 2})
	frozen, offset := frozenLedgerClock(t, h)
	name := seedFullTombstoneShard(t, h, frozen, 0)
	stored, _, err := h.store.Get(context.Background(), name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.store.Put(context.Background(), name, mustJSON(LedgerShard{Epoch: 1, Entries: []LedgerEntry{}, Tombstones: []LedgerTombstone{}}), stored.Version); err != nil {
		t.Fatal(err)
	}
	offset.Store(int64(ledgerTombstoneLifetime + time.Second))
	writes := len(h.store.writeSizes())
	if created := h.control("alpha", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "alpha-stale"}); created.status != 201 {
		t.Fatalf("create after another replica pruned: %d %s", created.status, created.raw)
	}
	// only the create's own binding was written
	if got := len(h.store.writeSizes()) - writes; got != 1 {
		t.Fatalf("%d ledger writes, want 1 (the binding)", got)
	}
}

// A prune without room in the tenant's write budget fails closed: nothing written, the create refused.
func TestLedgerPruneWithoutWriteBudgetFailsClosed(t *testing.T) {
	h := newHarness(t, harnessOptions{runners: 2, tenantYAML: func(keys map[string]testKey) string {
		return strings.Replace(defaultTenants(keys), "maxExecSeconds: 1800}", "maxExecSeconds: 1800, ledgerWriteBytesPerMinute: 65536}", 1)
	}})
	frozen, offset := frozenLedgerClock(t, h)
	name := seedFullTombstoneShard(t, h, frozen, 0)
	offset.Store(int64(ledgerTombstoneLifetime + time.Second))
	h.broker.ledger.mutex.RLock()
	held := h.broker.ledger.tenant["alpha"]
	h.broker.ledger.mutex.RUnlock()
	if wait := h.broker.ledger.admit("alpha", held, 64<<10); wait != 0 {
		t.Fatalf("the budget fixture waited %v", wait)
	}
	writes := len(h.store.writeSizes())
	expectError(t, h.control("alpha", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "alpha-budget"}), 503, "CAPACITY_EXHAUSTED")
	if got := len(h.store.writeSizes()) - writes; got != 0 {
		t.Fatalf("a prune without budget wrote the ledger %d times", got)
	}
	var budgetError *ledgerBudgetError
	if err := h.broker.ledger.pruneFullShards(context.Background(), "alpha"); !errors.As(err, &budgetError) {
		t.Fatalf("a prune without budget answered %v", err)
	}
	if stored, _, _ := h.store.Get(context.Background(), name); len(stored.Data) < shardAlertBytes {
		t.Fatal("the shard was changed without budget")
	}
}

// ledgerBytes reads sandbox_broker_ledger_write_bytes_total of a tenant.
func ledgerBytes(broker *Broker, tenant string) float64 {
	broker.metrics.mutex.Lock()
	defer broker.metrics.mutex.Unlock()
	return broker.metrics.ledgerBytes[labels("tenant", tenant)]
}

// fullShard answers a shard payload at 80 % of 64 KiB.
func fullShard(t *testing.T, _ int) []byte {
	t.Helper()
	shard := LedgerShard{Epoch: 1}
	for len(mustJSON(shard)) < shardAlertBytes {
		shard.Tombstones = append(shard.Tombstones, LedgerTombstone{SandboxID: newSandboxID(), ReleasedAt: "2026-01-01T00:00:00Z", Until: "2999-01-01T00:00:00Z"})
	}
	return mustJSON(shard)
}

func mustJSON(value any) []byte {
	encoded, _ := json.Marshal(value)
	return encoded
}

// A write above 64 KiB is refused whole, never cut; the store never sees it.
func TestLedgerRefusesAShardAbove64KiB(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	before := len(h.store.writeSizes())
	_, err := h.broker.ledger.mutate(context.Background(), "alpha", "sbx_big", false, func(shard *LedgerShard, _ time.Time) error {
		for len(mustJSON(shard)) <= maxShardBytes {
			shard.Tombstones = append(shard.Tombstones, LedgerTombstone{SandboxID: newSandboxID(), Until: "2999-01-01T00:00:00Z"})
		}
		return nil
	})
	if err != errShardTooLarge || len(h.store.writeSizes()) != before {
		t.Fatalf("a shard above 64 KiB: %v, writes %d → %d", err, before, len(h.store.writeSizes()))
	}
	if ledgerFailure(err).Code != "CAPACITY_EXHAUSTED" {
		t.Fatal("a full shard is not CAPACITY_EXHAUSTED")
	}
}

// Fail closed: an unreachable store refuses creates, PATCHes, revocations (503 LEDGER_UNAVAILABLE) and nothing binds
// unrecorded; a release whose ledger write fails changes nothing on the runner.
func TestLedgerUnavailableFailsClosed(t *testing.T) {
	h := newHarness(t, harnessOptions{runners: 2})
	id := h.control("alpha", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "ws-down", "maxLifetimeSeconds": 3600}).body["sandboxId"].(string)
	h.store.down.Store(true)
	expectError(t, h.control("alpha", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "ws-new"}), 503, "LEDGER_UNAVAILABLE")
	if len(boundIDs(h)) != 1 {
		t.Fatalf("a runner was bound without a ledger record: %v", boundIDs(h))
	}
	expectError(t, h.control("alpha", "PATCH", "/v1/sandboxes/"+id, map[string]any{"extendLifetimeSeconds": 60}), 503, "LEDGER_UNAVAILABLE")
	expectError(t, h.control("alpha", "POST", "/v1/sandboxes/"+id+"/token", map[string]any{"revokeOlder": true}), 503, "LEDGER_UNAVAILABLE")
	expectError(t, h.control("alpha", "DELETE", "/v1/sandboxes/"+id, nil), 503, "LEDGER_UNAVAILABLE")
	if h.runnerHolding(id) == nil {
		t.Fatal("the runner released although the ledger did not record it")
	}
	h.store.down.Store(false)
	if got := h.control("alpha", "DELETE", "/v1/sandboxes/"+id, nil); got.status != 200 {
		t.Fatalf("release once the store is back: %d %s", got.status, got.raw)
	}
	// a ledger that never loaded: nothing routes or binds
	fresh := newBroker(Config{Roles: map[string]bool{"api": true, "edge": true}}, h.broker.tenantFile(), h.keys.ring, h.store, h.discoverer,
		&syncBuffer{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	fresh.table.refresh(context.Background())
	if fresh.table.ready() || len(fresh.table.idleRunners("default")) != 0 {
		t.Fatal("an unloaded ledger lets the table bind")
	}
}

// A runner that missed the PATCH of a newer version (its call failed after the ledger write) gets the current
// receipt from the next poll, and is not suspect.
func TestMissedReceiptIsResent(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	created := h.control("alpha", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "ws-miss", "maxLifetimeSeconds": 3600})
	id := created.body["sandboxId"].(string)
	runner := h.runners[0]
	var dropped atomic.Bool
	dropped.Store(true)
	wrapInternal(runner, func(inner http.Handler) http.Handler {
		return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			if request.Method == "PATCH" && dropped.CompareAndSwap(true, false) {
				writer.WriteHeader(503)
				return
			}
			inner.ServeHTTP(writer, request)
		})
	})
	h.control("alpha", "PATCH", "/v1/sandboxes/"+id, map[string]any{"extendLifetimeSeconds": 60})
	if version := h.broker.ledger.live("alpha", id).Version; version != 2 {
		t.Fatalf("ledger version %d", version)
	}
	h.broker.table.refresh(context.Background())
	h.settle()
	runner.mutex.Lock()
	version := runner.receiptVersion
	runner.mutex.Unlock()
	if version != 2 || h.broker.table.isSuspect(runner.address) {
		t.Fatalf("resent receipt: runner holds %d, suspect %v", version, h.broker.table.isSuspect(runner.address))
	}
}

// A runner that reports a sandbox the ledger never recorded (bound before the ledger existed) is asked to release
// it; it is not resumed.
func TestUnrecordedSandboxIsReleased(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	runner := h.runners[0]
	uid := int64(1001)
	runner.mutex.Lock()
	runner.state = RunnerBusy
	runner.sandbox = &RunnerSandbox{SandboxID: "sbx_legacylegacylegacylegacy", Tenant: "alpha", WorkspaceKey: "ws-legacy", Generation: 1, UID: &uid}
	runner.mutex.Unlock()
	h.broker.table.refresh(context.Background())
	h.settle()
	runner.mutex.Lock()
	released := runner.released["sbx_legacylegacylegacylegacy"]
	runner.mutex.Unlock()
	if !released || h.broker.table.sandbox("sbx_legacylegacylegacylegacy") != nil || h.broker.table.isSuspect(runner.address) {
		t.Fatalf("unrecorded sandbox: released %v", released)
	}
}

// The ledger survives the api's restart: a new broker loads it and routes to the recorded runner.
func TestLedgerReloadedAfterRestart(t *testing.T) {
	h := newHarness(t, harnessOptions{runners: 2})
	id, token := h.create("alpha", "ws-restart")
	fresh := newBroker(Config{Roles: map[string]bool{"api": true, "edge": true}}, h.broker.tenantFile(), h.keys.ring, h.store, h.discoverer,
		&syncBuffer{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := fresh.ledger.load(context.Background()); err != nil {
		t.Fatal(err)
	}
	fresh.table.refresh(context.Background())
	entry := fresh.table.sandbox(id)
	if entry == nil || entry.Runner.InternalURL != h.runnerHolding(id).address.InternalURL {
		t.Fatalf("after a restart: %+v", entry)
	}
	server := httptest.NewServer(fresh.publicHandler())
	defer server.Close()
	request, _ := http.NewRequest("GET", server.URL+"/v1/sandboxes/"+id+"/manifest", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 200 {
		t.Fatalf("data call after the restart: %d", response.StatusCode)
	}
}

// A receipt past the sandbox's deadline (the runner has not reaped it yet) does not make the runner suspect; the
// binding stays the ledger's until the runner reports it gone.
func TestExpiredReceiptIsNotSuspicious(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	id, _ := h.create("alpha", "ws-expired")
	runner := h.runners[0]
	identity := runner.identity()
	now := time.Now()
	expired := h.keys.ring.signers[AudienceReceipt].sign(Claims{Audience: AudienceReceipt, Subject: id, Tenant: "alpha", Gen: 1, Version: 1,
		IssuedAt: now.Add(-2 * time.Hour).Unix(), ExpiresAt: now.Add(-time.Minute).Unix(), RunnerKey: identity.Fingerprint, Boot: identity.BootID}, now.Add(-2*time.Hour))
	runner.mutex.Lock()
	runner.receipt = expired
	runner.mutex.Unlock()
	h.broker.table.refresh(context.Background())
	h.settle()
	if h.broker.table.isSuspect(runner.address) || h.broker.ledger.live("alpha", id) == nil {
		t.Fatal("an expired receipt made the runner suspect or ended the binding")
	}
}

// A restarted broker polls its runners while its ledger still loads: that poll judges nothing. The sandbox is neither
// released on its runner nor tombstoned, and the broker routes to it once the ledger is loaded.
func TestPollBeforeTheLedgerIsLoadedReleasesNothing(t *testing.T) {
	h := newHarness(t, harnessOptions{runners: 2})
	id, token := h.create("alpha", "ws-before-load")
	holder := h.runnerHolding(id)
	fresh := newBroker(Config{Roles: map[string]bool{"api": true, "edge": true}}, h.broker.tenantFile(), h.keys.ring, h.store, h.discoverer,
		&syncBuffer{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	fresh.table.refresh(context.Background())
	settleBroker(t, fresh)
	if err := fresh.ledger.load(context.Background()); err != nil {
		t.Fatal(err)
	}
	fresh.table.refresh(context.Background())
	settleBroker(t, fresh)
	holder.mutex.Lock()
	released := holder.released[id]
	holder.mutex.Unlock()
	if released || h.runnerHolding(id) != holder || fresh.ledger.live("alpha", id) == nil {
		t.Fatalf("a poll before the load released the sandbox (runner %v, ledger %v)", released, fresh.ledger.live("alpha", id) != nil)
	}
	server := httptest.NewServer(fresh.publicHandler())
	defer server.Close()
	request, _ := http.NewRequest("GET", server.URL+"/v1/sandboxes/"+id+"/manifest", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 200 {
		t.Fatalf("data call after the load: %d", response.StatusCode)
	}
}

// settleBroker waits for a broker's poll actions.
func settleBroker(t *testing.T, broker *Broker) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for broker.actionsPending.Load() > 0 {
		if time.Now().After(deadline) {
			t.Fatal("poll actions still running after 3 s")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// A runner left at RUNNER_REQUIRE_BOUND_TOKENS=0 after the upgrade is visible: the metric counts it per pool (0 once
// it requires bound tokens).
func TestRunnerAcceptingUnboundTokensIsCounted(t *testing.T) {
	h := newHarness(t, harnessOptions{runners: 2})
	h.broker.table.refresh(context.Background())
	if !strings.Contains(metricsText(h.broker), `sandbox_runner_accepts_unbound_tokens{pool="default"} 0`) {
		t.Fatalf("metric before:\n%s", metricsText(h.broker))
	}
	lax := h.runners[0]
	lax.mutex.Lock()
	lax.statusHook = func(answer map[string]any) { answer["requireBoundTokens"] = false }
	lax.mutex.Unlock()
	h.broker.table.refresh(context.Background())
	if !strings.Contains(metricsText(h.broker), `sandbox_runner_accepts_unbound_tokens{pool="default"} 1`) {
		t.Fatalf("metric after:\n%s", metricsText(h.broker))
	}
}

// A runner that left the table (gone from discovery, silent past the grace): the control plane's 410 ends its binding
// at once, and a create of the same workspace key binds anew instead of answering 503 until lostRunnerSeconds; when the
// runner returns it is told to release the old sandbox, which never comes back.
func TestLostRunnerBindingEndsAtTheFirst410AndCreateBindsAnew(t *testing.T) {
	h := newHarness(t, harnessOptions{runners: 2})
	id, _ := h.create("alpha", "ws-gone")
	lost := h.runnerHolding(id)
	h.broker.table.lostAfter = 0
	h.discoverer.mutex.Lock()
	all := h.discoverer.pools["default"]
	var kept []RunnerAddress
	for _, address := range all {
		if address.InternalURL != lost.address.InternalURL {
			kept = append(kept, address)
		}
	}
	h.discoverer.pools["default"] = kept
	h.discoverer.mutex.Unlock()
	var silent atomic.Bool
	silent.Store(true)
	wrapInternal(lost, func(inner http.Handler) http.Handler {
		return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			if silent.Load() {
				writer.WriteHeader(503)
				return
			}
			inner.ServeHTTP(writer, request)
		})
	})
	h.broker.table.refresh(context.Background())
	if h.broker.ledger.live("alpha", id) == nil {
		t.Fatal("the poll already tombstoned it (lostRunnerSeconds is 60 s)")
	}
	expectError(t, h.control("alpha", "GET", "/v1/sandboxes/"+id, nil), 410, "SANDBOX_GONE")
	if h.broker.ledger.live("alpha", id) != nil || !h.broker.ledger.tombstoned("alpha", id) {
		t.Fatal("the 410 left the binding live")
	}
	again := h.control("alpha", "POST", "/v1/sandboxes", map[string]any{"workspaceKey": "ws-gone"})
	if again.status != 201 || again.body["sandboxId"] == id {
		t.Fatalf("create of the workspace key after the loss: %d %s", again.status, again.raw)
	}
	silent.Store(false)
	h.discoverer.mutex.Lock()
	h.discoverer.pools["default"] = all
	h.discoverer.mutex.Unlock()
	h.broker.table.refresh(context.Background())
	h.settle()
	eventually(t, "the returned runner releases its old sandbox", func() bool {
		lost.mutex.Lock()
		defer lost.mutex.Unlock()
		return lost.sandbox == nil && lost.released[id]
	})
	if h.broker.table.sandbox(id) != nil {
		t.Fatal("the old sandbox came back")
	}
}

// A runner that relays another runner's signed status (the same key and boot at a second address) draws nothing:
// both addresses turn suspect and neither is offered for a bind.
func TestDuplicateRunnerIdentityMakesBothSuspect(t *testing.T) {
	h := newHarness(t, harnessOptions{runners: 2})
	h.broker.table.refresh(context.Background())
	original, relay := h.runners[0], h.runners[1]
	original.mutex.Lock()
	privateKey, publicKey, bootID := original.privateKey, original.publicKey, original.bootID
	original.mutex.Unlock()
	relay.mutex.Lock()
	relay.privateKey, relay.publicKey, relay.bootID = privateKey, publicKey, bootID
	relay.mutex.Unlock()
	h.broker.table.refresh(context.Background())
	if !h.broker.table.isSuspect(original.address) || !h.broker.table.isSuspect(relay.address) {
		t.Fatalf("suspect: original %v, relay %v", h.broker.table.isSuspect(original.address), h.broker.table.isSuspect(relay.address))
	}
	if idle := h.broker.table.idleRunners("default"); len(idle) != 0 {
		t.Fatalf("offered for a bind: %v", idle)
	}
}

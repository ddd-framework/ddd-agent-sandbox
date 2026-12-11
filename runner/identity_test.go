package main

// Runner identity, signed status, keys per audience, runner-bound tokens and receipts (X-S6 … X-S10, runner side).

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// audienceSigners: one broker key per audience.
type audienceSigners map[string]*testSigner

func newAudienceSigners(t *testing.T) audienceSigners {
	signers := audienceSigners{}
	for _, audience := range verifiedAudiences {
		signers[audience] = newTestSigner(t, audienceVariableNames[audience]+"-k1")
	}
	return signers
}

// boundRunner: a service runner verifying with one key per audience.
func boundRunner(t *testing.T, requireBound bool) (*serviceRunner, audienceSigners) {
	t.Helper()
	sr := newServiceRunner(t, ModeService, nil)
	signers := newAudienceSigners(t)
	auth := &serviceAuth{audiences: map[string]*keySet{}, requireBound: requireBound, identity: newRunnerIdentity()}
	for audience, signer := range signers {
		auth.audiences[audience] = signer.keySet(t)
	}
	sr.runner.auth = auth.complete()
	return sr, signers
}

// bound adds the runner's key and boot to claims.
func (sr *serviceRunner) bound(claims map[string]any) {
	claims["rk"], claims["boot"] = sr.runner.auth.identity.fingerprint, sr.runner.auth.identity.bootID
}

func (sr *serviceRunner) boundInternal(signers audienceSigners) string {
	return signers[AudienceInternal].token(AudienceInternal, "broker", func(claims map[string]any) { delete(claims, "scp"); sr.bound(claims) })
}

func (sr *serviceRunner) receipt(signers audienceSigners, sandbox string, version int64, adjust func(map[string]any)) string {
	return signers[AudienceReceipt].token(AudienceReceipt, sandbox, func(claims map[string]any) {
		delete(claims, "scp")
		sr.bound(claims)
		claims["wsk"], claims["ver"], claims["gen"] = "space-"+sandbox, version, 1
		if adjust != nil {
			adjust(claims)
		}
	})
}

func randomNonce() string {
	raw := make([]byte, 32)
	rand.Read(raw)
	return base64.RawURLEncoding.EncodeToString(raw)
}

// The status names the runner's key, fingerprint and boot id and is signed over the nonce and the exact body; a
// status token reads it, a status token reaches no other internal route.
func TestRunnerSignedStatus(t *testing.T) {
	sr, signers := boundRunner(t, false)
	if err := sr.runner.measure(); err != nil {
		t.Fatal(err)
	}
	statusToken := signers[AudienceStatus].token(AudienceStatus, "broker", func(claims map[string]any) { delete(claims, "scp") })
	nonce := randomNonce()
	request, _ := http.NewRequest("GET", sr.internal.URL+"/internal/v1/status?nonce="+nonce, nil)
	request.Header.Set("Authorization", "Bearer "+statusToken)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode != 200 {
		t.Fatalf("status with a status token: %d %s", response.StatusCode, body)
	}
	var answer map[string]any
	json.Unmarshal(body, &answer)
	key, _ := base64.RawURLEncoding.DecodeString(answer["runnerKey"].(string))
	sum := sha256.Sum256(key)
	if answer["runnerKeyFingerprint"] != base64.RawURLEncoding.EncodeToString(sum[:]) || answer["bootId"] == "" ||
		answer["runnerKeyFingerprint"] != sr.runner.auth.identity.fingerprint || answer["requireBoundTokens"] != false {
		t.Fatalf("identity: %v", answer)
	}
	binary, _ := os.ReadFile(sr.runner.executable)
	binarySum := sha256.Sum256(binary)
	if measurement, _ := answer["measurement"].(map[string]any); measurement == nil ||
		measurement["binarySha256"] != hex.EncodeToString(binarySum[:]) || measurement["sessionNamespaces"] != false {
		t.Fatalf("measurement: %v", answer["measurement"])
	}
	signature, _ := base64.RawURLEncoding.DecodeString(response.Header.Get(statusSignatureHeader))
	if !ed25519.Verify(ed25519.PublicKey(key), append([]byte(statusSignatureContext+"\n"+nonce+"\n"), body...), signature) {
		t.Fatal("the status signature does not verify over the nonce and body")
	}
	if ed25519.Verify(ed25519.PublicKey(key), append([]byte(statusSignatureContext+"\n"+randomNonce()+"\n"), body...), signature) {
		t.Fatal("the signature verifies for another nonce")
	}
	// a malformed nonce
	for _, bad := range []string{"short", strings.Repeat("A", 44) + "!!"} {
		if status, answer, _ := sr.do(sr.internal, "GET", "/internal/v1/status?nonce="+bad, statusToken, nil); status != 400 || answer["error"] != "INVALID_NONCE" {
			t.Fatalf("nonce %q: %d %v", bad, status, answer)
		}
	}
	// a status token reaches no other internal route; an internal token reads the status too
	for _, route := range []string{"/internal/v1/sessions", "/metrics"} {
		if status, _, _ := sr.do(sr.internal, "GET", route, statusToken, nil); status != 401 {
			t.Fatalf("status token on %s: %d", route, status)
		}
	}
	if status, _, _ := sr.do(sr.internal, "POST", "/internal/v1/bind", statusToken, map[string]any{"sandboxId": "sbx_s", "tenant": "tenant-a", "workspaceKey": "k"}); status != 401 {
		t.Fatalf("status token on bind: %d", status)
	}
	if status, _, _ := sr.do(sr.internal, "GET", "/internal/v1/status?nonce="+randomNonce(), sr.boundInternal(signers), nil); status != 200 {
		t.Fatalf("internal token on status: %d", status)
	}
	// two runners: two keys, two boot ids
	other := newRunnerIdentity()
	if other.fingerprint == sr.runner.auth.identity.fingerprint || other.bootID == sr.runner.auth.identity.bootID {
		t.Fatal("two identities alike")
	}
}

// Keys per audience: a token signed with another audience's key is refused, whatever its aud claim says.
func TestRunnerKeysPerAudience(t *testing.T) {
	sr, signers := boundRunner(t, false)
	sr.mustBindWith(signers, "sbx_a", nil)
	for _, signedBy := range []string{AudienceData, AudienceReceipt, AudienceStatus} {
		forged := signers[signedBy].token(AudienceInternal, "broker", func(claims map[string]any) { delete(claims, "scp"); sr.bound(claims) })
		if status, _, _ := sr.do(sr.internal, "GET", "/internal/v1/sessions", forged, nil); status != 401 {
			t.Fatalf("internal token signed with the %s key: %d", signedBy, status)
		}
	}
	for _, signedBy := range []string{AudienceInternal, AudienceReceipt, AudienceStatus} {
		forged := signers[signedBy].token(AudienceData, "sbx_a", sr.bound)
		if status, _, _ := sr.do(sr.public, "GET", "/v1/sandboxes/sbx_a/manifest", forged, nil); status != 401 {
			t.Fatalf("data token signed with the %s key: %d", signedBy, status)
		}
	}
	if status, _, _ := sr.do(sr.public, "GET", "/v1/sandboxes/sbx_a/manifest", signers[AudienceData].token(AudienceData, "sbx_a", sr.bound), nil); status != 200 {
		t.Fatalf("a genuine data token: %d", status)
	}
}

func (sr *serviceRunner) mustBindWith(signers audienceSigners, sandbox string, extra map[string]any) map[string]any {
	sr.t.Helper()
	body := map[string]any{"sandboxId": sandbox, "tenant": "tenant-a", "workspaceKey": "space-" + sandbox, "receipt": sr.receipt(signers, sandbox, 1, nil)}
	for key, value := range extra {
		body[key] = value
	}
	status, answer, _ := sr.do(sr.internal, "POST", "/internal/v1/bind", sr.boundInternal(signers), body)
	if status != 201 && status != 200 {
		sr.t.Fatalf("bind: %d %v", status, answer)
	}
	return answer
}

// X-S7/X-S8 runner side: data and internal tokens bound to another runner key or boot are refused (RUNNER_MISMATCH);
// unbound tokens pass only while RUNNER_REQUIRE_BOUND_TOKENS is off (TOKEN_UNBOUND).
func TestRunnerBoundTokens(t *testing.T) {
	for _, requireBound := range []bool{false, true} {
		sr, signers := boundRunner(t, requireBound)
		sr.mustBindWith(signers, "sbx_a", nil)
		other := newRunnerIdentity()
		foreign := func(claims map[string]any) { claims["rk"], claims["boot"] = other.fingerprint, other.bootID }
		sameKeyOtherBoot := func(claims map[string]any) { sr.bound(claims); claims["boot"] = other.bootID }
		for name, adjust := range map[string]func(map[string]any){"other runner": foreign, "other boot": sameKeyOtherBoot} {
			internal := signers[AudienceInternal].token(AudienceInternal, "broker", func(claims map[string]any) { delete(claims, "scp"); adjust(claims) })
			if status, answer, _ := sr.do(sr.internal, "GET", "/internal/v1/sessions", internal, nil); status != 401 || answer["error"] != "TOKEN_INVALID" {
				t.Fatalf("%s internal: %d %v", name, status, answer)
			}
			data := signers[AudienceData].token(AudienceData, "sbx_a", adjust)
			if status, answer, _ := sr.do(sr.public, "GET", "/v1/sandboxes/sbx_a/manifest", data, nil); status != 401 || answer["error"] != "TOKEN_INVALID" {
				t.Fatalf("%s data: %d %v", name, status, answer)
			}
		}
		if got := sr.counted(sr.runner.metrics.tokenRefusals, "RUNNER_MISMATCH"); got != 4 {
			t.Fatalf("RUNNER_MISMATCH refusals: %d", got)
		}
		unboundInternal := signers[AudienceInternal].token(AudienceInternal, "broker", func(claims map[string]any) { delete(claims, "scp") })
		unboundData := signers[AudienceData].token(AudienceData, "sbx_a", nil)
		internalStatus, _, _ := sr.do(sr.internal, "GET", "/internal/v1/sessions", unboundInternal, nil)
		dataStatus, _, _ := sr.do(sr.public, "GET", "/v1/sandboxes/sbx_a/manifest", unboundData, nil)
		if requireBound {
			if internalStatus != 401 || dataStatus != 401 || sr.counted(sr.runner.metrics.tokenRefusals, "TOKEN_UNBOUND") != 2 {
				t.Fatalf("unbound under requireBound: %d %d", internalStatus, dataStatus)
			}
		} else if internalStatus != 200 || dataStatus != 200 {
			t.Fatalf("unbound during the upgrade: %d %d", internalStatus, dataStatus)
		}
	}
}

// Receipts: bind and PATCH verify the receipt for this runner and binding; a PATCH whose receipt is not newer is
// refused 409 RECEIPT_STALE and changes nothing; the status carries the receipt held.
func TestRunnerReceiptsAntiRollback(t *testing.T) {
	sr, signers := boundRunner(t, true)
	internal := sr.boundInternal(signers)
	bindBody := func(receipt string) map[string]any {
		return map[string]any{"sandboxId": "sbx_r", "tenant": "tenant-a", "workspaceKey": "space-sbx_r", "receipt": receipt}
	}
	other := newRunnerIdentity()
	for name, receipt := range map[string]string{
		"none":           "",
		"other runner":   sr.receipt(signers, "sbx_r", 1, func(claims map[string]any) { claims["rk"] = other.fingerprint }),
		"other sandbox":  sr.receipt(signers, "sbx_x", 1, func(claims map[string]any) { claims["wsk"] = "space-sbx_r" }),
		"other tenant":   sr.receipt(signers, "sbx_r", 1, func(claims map[string]any) { claims["tid"] = "tenant-b" }),
		"other key":      signers[AudienceInternal].token(AudienceReceipt, "sbx_r", func(claims map[string]any) { sr.bound(claims); claims["ver"] = 1 }),
		"other wsk":      sr.receipt(signers, "sbx_r", 1, func(claims map[string]any) { claims["wsk"] = "elsewhere" }),
		"version absent": sr.receipt(signers, "sbx_r", 0, nil),
	} {
		status, answer, _ := sr.do(sr.internal, "POST", "/internal/v1/bind", internal, bindBody(receipt))
		want := "RECEIPT_INVALID"
		if name == "none" {
			want = "RECEIPT_REQUIRED"
		}
		if status != 400 || answer["error"] != want {
			t.Fatalf("bind with receipt %s: %d %v", name, status, answer)
		}
	}
	first := sr.receipt(signers, "sbx_r", 1, nil)
	if status, answer, _ := sr.do(sr.internal, "POST", "/internal/v1/bind", internal, bindBody(first)); status != 201 {
		t.Fatalf("bind: %d %v", status, answer)
	}
	// a PATCH changing the generation needs a receipt naming it, newer than the one held
	patch := func(body map[string]any) (int, map[string]any) {
		status, answer, _ := sr.do(sr.internal, "PATCH", "/internal/v1/sandboxes/sbx_r", internal, body)
		return status, answer
	}
	if status, answer := patch(map[string]any{"generation": 2}); status != 400 || answer["error"] != "RECEIPT_REQUIRED" {
		t.Fatalf("generation without a receipt: %d %v", status, answer)
	}
	second := sr.receipt(signers, "sbx_r", 2, func(claims map[string]any) { claims["gen"] = 2 })
	if status, answer := patch(map[string]any{"generation": 2, "receipt": second}); status != 200 {
		t.Fatalf("generation 2 with receipt v2: %d %v", status, answer)
	}
	for name, stale := range map[string]string{"older": first, "same": second} {
		generation := map[string]int{"older": 1, "same": 2}[name]
		status, answer := patch(map[string]any{"generation": generation, "receipt": stale})
		if status != 409 || answer["error"] != "RECEIPT_STALE" {
			t.Fatalf("%s receipt: %d %v", name, status, answer)
		}
	}
	rollback := sr.receipt(signers, "sbx_r", 1, func(claims map[string]any) { claims["gen"] = 3 })
	if status, answer := patch(map[string]any{"generation": 3, "receipt": rollback}); status != 409 || answer["error"] != "RECEIPT_STALE" {
		t.Fatalf("version 1 after 2: %d %v", status, answer)
	}
	// a metadata-only PATCH needs no receipt
	if status, answer := patch(map[string]any{"metadata": map[string]string{"k": "v"}}); status != 200 {
		t.Fatalf("metadata PATCH: %d %v", status, answer)
	}
	statusToken := signers[AudienceStatus].token(AudienceStatus, "broker", func(claims map[string]any) { delete(claims, "scp") })
	if status, answer, _ := sr.do(sr.internal, "GET", "/internal/v1/status", statusToken, nil); status != 400 || answer["error"] != "NONCE_REQUIRED" {
		t.Fatalf("status without a nonce under requireBound: %d %v", status, answer)
	}
	status, answer, _ := sr.do(sr.internal, "GET", "/internal/v1/status?nonce="+randomNonce(), statusToken, nil)
	sandbox, _ := answer["sandbox"].(map[string]any)
	if status != 200 || sandbox["receipt"] != second || sandbox["receiptVersion"].(float64) != 2 || sandbox["generation"].(float64) != 2 {
		t.Fatalf("status after the rollback attempts: %d %v", status, answer)
	}
	if sr.counted(sr.runner.metrics.tokenRefusals, "RECEIPT_STALE") < 2 {
		t.Fatal("stale receipts are not counted")
	}
}

// Configuration: per-audience files; the legacy file only until RUNNER_REQUIRE_BOUND_TOKENS=1.
func TestRunnerAudienceKeyConfig(t *testing.T) {
	directory := t.TempDir()
	signer := newTestSigner(t, "k1")
	content, _ := json.Marshal(map[string]any{"keys": []map[string]any{{"kid": "k1", "kty": "OKP", "crv": "Ed25519", "alg": "EdDSA",
		"x": base64.RawURLEncoding.EncodeToString(signer.public)}}})
	keys := filepath.Join(directory, "keys.json")
	os.WriteFile(keys, content, 0o644)
	setAll := func() {
		for _, audience := range verifiedAudiences {
			t.Setenv(audienceKeysVariable(audience), keys)
		}
	}
	clearAll := func() {
		for _, audience := range verifiedAudiences {
			t.Setenv(audienceKeysVariable(audience), "")
		}
	}
	t.Setenv("RUNNER_API_MODE", ModeService)
	t.Setenv("RUNNER_AUTH_PUBLIC_KEYS_FILE", "")
	cases := []struct {
		name          string
		prepare       func()
		require, fail bool
	}{
		{"nothing", clearAll, false, true},
		{"legacy only", func() { clearAll(); t.Setenv("RUNNER_AUTH_PUBLIC_KEYS_FILE", keys) }, false, false},
		{"legacy only, bound required", func() { clearAll(); t.Setenv("RUNNER_AUTH_PUBLIC_KEYS_FILE", keys) }, true, true},
		{"every audience, bound required", func() { setAll(); t.Setenv("RUNNER_AUTH_PUBLIC_KEYS_FILE", "") }, true, false},
		{"status missing, bound required", func() { setAll(); t.Setenv(audienceKeysVariable(AudienceStatus), "") }, true, true},
	}
	for _, testCase := range cases {
		testCase.prepare()
		if testCase.require {
			t.Setenv("RUNNER_REQUIRE_BOUND_TOKENS", "1")
		} else {
			t.Setenv("RUNNER_REQUIRE_BOUND_TOKENS", "0")
		}
		config := Config{APIMode: ModeService, Port: "8080"}
		err := loadServiceConfig(&config)
		if (err != nil) != testCase.fail {
			t.Fatalf("%s: %v", testCase.name, err)
		}
		if err == nil {
			auth, err := loadServiceAuth(config)
			if err != nil {
				t.Fatalf("%s: %v", testCase.name, err)
			}
			if testCase.require && auth.legacy != nil {
				t.Fatalf("%s: the legacy file verifies under requireBound", testCase.name)
			}
		}
	}
	t.Setenv("RUNNER_REQUIRE_BOUND_TOKENS", "yes")
	if err := loadServiceConfig(&Config{APIMode: ModeService, Port: "8080"}); err == nil {
		t.Fatal("RUNNER_REQUIRE_BOUND_TOKENS=yes accepted")
	}
}

// The upgrade window: the runner holds the key files per audience AND the 1.0 key file while the old broker still
// runs; that broker signs every audience with its single key. Its unbound tokens verify (each audience set takes the
// legacy keys); the new broker's audience keys verify too; RUNNER_REQUIRE_BOUND_TOKENS=1 drops the legacy key; a key
// id that names two different keys refuses the start.
func TestRunnerUpgradeWindowAcceptsTheOldBrokersKey(t *testing.T) {
	directory := t.TempDir()
	writeKeys := func(name string, signer *testSigner) string {
		content, _ := json.Marshal(map[string]any{"keys": []map[string]any{{"kid": signer.keyID, "x": base64.RawURLEncoding.EncodeToString(signer.public)}}})
		file := filepath.Join(directory, name)
		os.WriteFile(file, content, 0o644)
		return file
	}
	legacy := newTestSigner(t, "broker-1.0")
	signers := newAudienceSigners(t)
	config := Config{APIMode: ModeService, AuthPublicKeysFile: writeKeys("public-keys.json", legacy), AudienceKeysFiles: map[string]string{}}
	for audience, signer := range signers {
		config.AudienceKeysFiles[audience] = writeKeys(audience+".json", signer)
	}
	auth, err := loadServiceAuth(config)
	if err != nil {
		t.Fatal(err)
	}
	for _, audience := range verifiedAudiences {
		oldToken := legacy.token(audience, "sb_1", func(claims map[string]any) { claims["iss"] = "" })
		if _, refusal := auth.verifyBound(oldToken, audience, "", time.Now()); refusal != nil {
			t.Fatalf("%s: the old broker's token is refused in the upgrade window: %v", audience, refusal.Code)
		}
		newToken := signers[audience].token(audience, "sb_1", nil)
		if _, refusal := auth.verify(newToken, audience, "", time.Now()); refusal != nil {
			t.Fatalf("%s: the audience key is refused in the upgrade window: %v", audience, refusal.Code)
		}
	}
	// a key of one audience still verifies no other audience (the legacy key verifies all of them by design)
	if _, refusal := auth.verify(signers[AudienceStatus].token(AudienceInternal, "sb_1", nil), AudienceInternal, "", time.Now()); refusal == nil {
		t.Fatal("a status key verifies an internal token")
	}
	config.RequireBoundTokens = true
	auth, err = loadServiceAuth(config)
	if err != nil {
		t.Fatal(err)
	}
	if _, refusal := auth.verify(legacy.token(AudienceInternal, "sb_1", nil), AudienceInternal, "", time.Now()); refusal == nil {
		t.Fatal("the 1.0 key verifies under RUNNER_REQUIRE_BOUND_TOKENS=1")
	}
	config.RequireBoundTokens = false
	clash := newTestSigner(t, signers[AudienceData].keyID)
	config.AuthPublicKeysFile = writeKeys("clash.json", clash)
	if _, err := loadServiceAuth(config); err == nil {
		t.Fatal("a key id naming two keys is accepted")
	}
}

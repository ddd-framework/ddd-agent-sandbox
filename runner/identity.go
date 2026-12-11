package main

// Runner identity, keys per audience and receipts (README "Service mode").
//
// At start the runner makes an Ed25519 key pair in memory (never on disk) and a random 128-bit boot id. Its status
// (GET /internal/v1/status?nonce=<base64url of 32 bytes>) names the public key, its fingerprint (base64url of the
// SHA-256 of the key) and the boot id, and is signed: X-Runner-Status-Signature = Ed25519 over
// "sandbox-runner-status\n" + nonce + "\n" + body. A pod reusing another pod's address cannot answer with the old key.
//
// Every audience has its own broker key (RUNNER_<DATA|INTERNAL|RECEIPT|STATUS>_PUBLIC_KEYS_FILE); a token verifies
// only with its audience's keys. Data and internal tokens carry the runner's fingerprint (rk) and boot id (boot): a
// token bound to another runner is refused; one without them is refused under RUNNER_REQUIRE_BOUND_TOKENS=1 and
// accepted otherwise (a broker before 2.0.0, during the upgrade). The 1.0 key file RUNNER_AUTH_PUBLIC_KEYS_FILE
// verifies every audience only while RUNNER_REQUIRE_BOUND_TOKENS is not 1.
//
// A receipt (audience sandbox-receipt) is the broker's ledger entry of the binding with its version; bind and every
// PATCH that changes the ledger carry one. The runner accepts a receipt only for itself (rk, boot), the bound sandbox
// and tenant, and only with a higher version than the one it holds (anti-rollback); it returns it in its status.

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// Audiences beyond data, internal and transfer.
const (
	AudienceReceipt = "sandbox-receipt"
	AudienceStatus  = "sandbox-status"
)

// verifiedAudiences: the audiences the runner verifies, each with its own key file.
var verifiedAudiences = []string{AudienceData, AudienceInternal, AudienceReceipt, AudienceStatus}

var audienceVariableNames = map[string]string{AudienceData: "DATA", AudienceInternal: "INTERNAL", AudienceReceipt: "RECEIPT",
	AudienceStatus: "STATUS"}

// audienceKeysVariable: RUNNER_<AUD>_PUBLIC_KEYS_FILE.
func audienceKeysVariable(audience string) string {
	return "RUNNER_" + audienceVariableNames[audience] + "_PUBLIC_KEYS_FILE"
}

// statusSignatureHeader and statusSignatureContext: the signature of a status answer.
const (
	statusSignatureHeader  = "X-Runner-Status-Signature"
	statusSignatureContext = "sandbox-runner-status"
	statusNonceBytes       = 32
)

// runnerIdentity: this process's key and boot id (memory only).
type runnerIdentity struct {
	privateKey  ed25519.PrivateKey
	publicKey   ed25519.PublicKey
	fingerprint string
	bootID      string
}

func newRunnerIdentity() *runnerIdentity {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		panic(err)
	}
	boot := make([]byte, 16)
	if _, err := rand.Read(boot); err != nil {
		panic(err)
	}
	sum := sha256.Sum256(publicKey)
	return &runnerIdentity{privateKey: privateKey, publicKey: publicKey,
		fingerprint: base64.RawURLEncoding.EncodeToString(sum[:]), bootID: base64.RawURLEncoding.EncodeToString(boot)}
}

// signStatus answers the signature header value over a nonce and the exact answer body.
func (identity *runnerIdentity) signStatus(nonce string, body []byte) string {
	message := append([]byte(statusSignatureContext+"\n"+nonce+"\n"), body...)
	return base64.RawURLEncoding.EncodeToString(ed25519.Sign(identity.privateKey, message))
}

// serviceAuth: the keys of every audience, the legacy key file of 1.0, the binding switch and the runner's identity.
type serviceAuth struct {
	audiences    map[string]*keySet
	legacy       *keySet
	requireBound bool
	identity     *runnerIdentity
	// none: verified against when an audience has no key set, so a refusal costs one signature check too
	none *keySet
}

// loadServiceAuth reads the key files of the configuration (service mode).
func loadServiceAuth(config Config) (*serviceAuth, error) {
	auth := &serviceAuth{audiences: map[string]*keySet{}, requireBound: config.RequireBoundTokens, identity: newRunnerIdentity()}
	for audience, path := range config.AudienceKeysFiles {
		set, err := loadKeySetNamed(path, audienceKeysVariable(audience))
		if err != nil {
			return nil, err
		}
		auth.audiences[audience] = set
	}
	if config.AuthPublicKeysFile != "" && !config.RequireBoundTokens {
		set, err := loadKeySet(config.AuthPublicKeysFile)
		if err != nil {
			return nil, err
		}
		auth.legacy = set
		// the upgrade window: the broker that still runs signs every audience with its single key, so each
		// audience's set also takes the legacy keys (else the old broker's tokens fail once the audience files exist)
		for audience, audienceSet := range auth.audiences {
			merged, err := mergeKeySets(audienceSet, set)
			if err != nil {
				return nil, fmt.Errorf("%s and RUNNER_AUTH_PUBLIC_KEYS_FILE: %w", audienceKeysVariable(audience), err)
			}
			auth.audiences[audience] = merged
		}
	}
	return auth.complete(), nil
}

// mergeKeySets answers a set with the keys of both; a key id in both with different keys is refused.
func mergeKeySets(first, second *keySet) (*keySet, error) {
	merged := &keySet{keys: map[string]ed25519.PublicKey{}, dummy: first.dummy}
	for keyID, key := range first.keys {
		merged.keys[keyID] = key
	}
	for keyID, key := range second.keys {
		if existing, listed := merged.keys[keyID]; listed && !existing.Equal(key) {
			return nil, fmt.Errorf("kid %q names two different keys", keyID)
		}
		merged.keys[keyID] = key
	}
	return merged, nil
}

// newLegacyServiceAuth: one key set for every audience, binding not required (tests, the 1.0 configuration).
func newLegacyServiceAuth(set *keySet) *serviceAuth {
	return (&serviceAuth{audiences: map[string]*keySet{}, legacy: set, identity: newRunnerIdentity()}).complete()
}

func (auth *serviceAuth) complete() *serviceAuth {
	none := &keySet{keys: map[string]ed25519.PublicKey{}, dummy: make(ed25519.PublicKey, ed25519.PublicKeySize)}
	none.dummy[0] = 1
	auth.none = none
	return auth
}

// keysOf: the audience's key set; the legacy file only while binding is not required.
func (auth *serviceAuth) keysOf(audience string) *keySet {
	if set := auth.audiences[audience]; set != nil {
		return set
	}
	if auth.legacy != nil && !auth.requireBound {
		return auth.legacy
	}
	return auth.none
}

// verify checks a token against the keys of exactly its audience (same work on every refusal).
func (auth *serviceAuth) verify(raw, audience, issuer string, now time.Time) (*TokenClaims, *authError) {
	return auth.keysOf(audience).verify(raw, audience, issuer, now)
}

var (
	// errTokenOtherRunner: a data or internal token bound to another runner key or boot (metric reason RUNNER_MISMATCH)
	errTokenOtherRunner = &authError{http.StatusUnauthorized, "TOKEN_INVALID", "the bearer token is bound to another runner (key or boot)", "RUNNER_MISMATCH"}
	// errTokenUnbound: a token without runner binding while RUNNER_REQUIRE_BOUND_TOKENS=1 (metric reason TOKEN_UNBOUND)
	errTokenUnbound = &authError{http.StatusUnauthorized, "TOKEN_INVALID", "the bearer token carries no runner binding (rk, boot)", "TOKEN_UNBOUND"}
)

// checkBinding: a token naming another runner is refused; one naming none only while binding is required.
func (auth *serviceAuth) checkBinding(claims *TokenClaims) *authError {
	if claims.RunnerKey == "" && claims.Boot == "" {
		if auth.requireBound {
			return errTokenUnbound
		}
		return nil
	}
	if claims.RunnerKey != auth.identity.fingerprint || claims.Boot != auth.identity.bootID {
		return errTokenOtherRunner
	}
	return nil
}

// verifyBound: verify, then checkBinding.
func (auth *serviceAuth) verifyBound(raw, audience, issuer string, now time.Time) (*TokenClaims, *authError) {
	claims, refusal := auth.verify(raw, audience, issuer, now)
	if refusal != nil {
		return nil, refusal
	}
	if refusal := auth.checkBinding(claims); refusal != nil {
		return nil, refusal
	}
	return claims, nil
}

// receiptRefusal: a receipt that is not for this runner, this sandbox or this change (400), or older than the one held
// (409 RECEIPT_STALE).
var (
	errReceiptRequired = &authError{http.StatusBadRequest, "RECEIPT_REQUIRED", "a receipt of the broker's ledger is required (RUNNER_REQUIRE_BOUND_TOKENS=1)", ""}
	errReceiptInvalid  = &authError{http.StatusBadRequest, "RECEIPT_INVALID", "the receipt does not verify, or names another runner, sandbox, tenant or change", ""}
	errReceiptStale    = &authError{http.StatusConflict, "RECEIPT_STALE", "the receipt's version is not higher than the one this runner holds; nothing was changed", ""}
)

// receiptExpect: what a receipt must name besides the runner.
type receiptExpect struct {
	sandboxID    string
	tenant       string
	workspaceKey string
	generation   *int64
	deadline     *time.Time
}

// checkReceipt verifies a receipt for this runner and the expected binding; it answers the claims.
func (runner *Runner) checkReceipt(raw string, expect receiptExpect) (*TokenClaims, *authError) {
	auth := runner.auth
	claims, refusal := auth.verify(raw, AudienceReceipt, runner.config.AuthIssuer, time.Now())
	if refusal != nil {
		return nil, errReceiptInvalid
	}
	switch {
	case claims.RunnerKey != auth.identity.fingerprint || claims.Boot != auth.identity.bootID,
		claims.Subject != expect.sandboxID || claims.Tenant != expect.tenant || claims.Version < 1,
		expect.workspaceKey != "" && claims.WorkspaceKey != expect.workspaceKey,
		expect.generation != nil && claims.Generation != *expect.generation:
		return nil, errReceiptInvalid
	}
	if expect.deadline != nil {
		expires, err := claims.ExpiresAt.Int64()
		if err != nil || expires != expect.deadline.Unix() {
			return nil, errReceiptInvalid
		}
	}
	return claims, nil
}

// heldReceipt answers the receipt a binding holds and its version.
func (binding *serviceBinding) heldReceipt() (string, int64) {
	binding.mutex.Lock()
	defer binding.mutex.Unlock()
	return binding.receipt, binding.receiptVersion
}

// receiptIsNewer: version is higher than the one held.
func (binding *serviceBinding) receiptIsNewer(version int64) bool {
	binding.mutex.Lock()
	defer binding.mutex.Unlock()
	return version > binding.receiptVersion
}

// storeReceipt keeps a receipt if its version is higher than the one held (a slower PATCH never moves it back).
func (binding *serviceBinding) storeReceipt(token string, version int64) {
	binding.mutex.Lock()
	defer binding.mutex.Unlock()
	if version > binding.receiptVersion {
		binding.receipt, binding.receiptVersion = token, version
	}
}

// statusNonce reads ?nonce: base64url of 32 bytes; "" when absent.
func statusNonce(request *http.Request) (string, bool) {
	nonce := request.URL.Query().Get("nonce")
	if nonce == "" {
		return "", true
	}
	raw, err := base64.RawURLEncoding.DecodeString(nonce)
	return nonce, err == nil && len(raw) == statusNonceBytes
}

// writeSignedStatus writes the status answer and, with a nonce, its signature over the exact bytes sent.
func (runner *Runner) writeSignedStatus(writer http.ResponseWriter, nonce string, answer map[string]any) {
	body, err := json.Marshal(answer)
	if err != nil {
		writeError(writer, http.StatusInternalServerError, "INTERNAL", "the status could not be encoded")
		return
	}
	http.NewResponseController(writer).SetWriteDeadline(time.Now().Add(jsonAnswerTimeout))
	writer.Header().Set("Content-Type", "application/json")
	writer.Header().Set("Cache-Control", "no-store")
	if nonce != "" {
		writer.Header().Set(statusSignatureHeader, runner.auth.identity.signStatus(nonce, body))
	}
	writer.WriteHeader(http.StatusOK)
	writer.Write(body)
}

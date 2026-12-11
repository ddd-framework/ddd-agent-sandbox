package main

// Token check of service mode (README "Service mode"): JWTs signed by the broker with Ed25519 (`alg` EdDSA,
// header `kid`), verified offline with the public keys of the token's audience (identity.go). Standard library only.

import (
	"bytes"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"
)

// Token audiences.
const (
	AudienceData     = "sandbox-data"
	AudienceInternal = "sandbox-internal"
	AudienceTransfer = "sandbox-transfer"
)

// Token scopes of the data plane.
const (
	ScopeExec  = "exec"
	ScopeFiles = "files"
	ScopeDrive = "drive"
	ScopeRead  = "read"
)

// maxTokenBytes: a longer bearer is refused (after the same work as any other refusal).
const maxTokenBytes = 8 << 10

// tokenIssuedAtLeeway: a token issued this far in the future (clock skew) is still accepted.
const tokenIssuedAtLeeway = 60 * time.Second

// keySet holds the broker's public keys by key id.
type keySet struct {
	keys map[string]ed25519.PublicKey
	// dummy is verified against when the key id is unknown, so every refusal costs one signature check
	dummy ed25519.PublicKey
}

// publicKeyEntry is one key of the key file: {"kid", "x" (base64url, JWK) or "publicKey" (base64 of the 32 raw
// bytes, or a PEM block "PUBLIC KEY")}; "kty", "crv", "alg" are optional and must name Ed25519 when present.
type publicKeyEntry struct {
	KeyID     string `json:"kid"`
	X         string `json:"x"`
	PublicKey string `json:"publicKey"`
	KeyType   string `json:"kty"`
	Curve     string `json:"crv"`
	Algorithm string `json:"alg"`
}

// loadKeySet reads RUNNER_AUTH_PUBLIC_KEYS_FILE: {"keys": [entry…]}.
func loadKeySet(path string) (*keySet, error) {
	return loadKeySetNamed(path, "RUNNER_AUTH_PUBLIC_KEYS_FILE")
}

// loadKeySetNamed reads a public-keys file; variable names it in errors.
func loadKeySetNamed(path, variable string) (*keySet, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("%s cannot be read", variable)
	}
	set, err := parseKeySet(content)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", variable, err)
	}
	return set, nil
}

func parseKeySet(content []byte) (*keySet, error) {
	var file struct {
		Keys []publicKeyEntry `json:"keys"`
	}
	decoder := json.NewDecoder(bytes.NewReader(content))
	if err := decoder.Decode(&file); err != nil {
		return nil, fmt.Errorf("RUNNER_AUTH_PUBLIC_KEYS_FILE must be JSON {\"keys\": [{\"kid\", \"x\" or \"publicKey\"}]}")
	}
	set := &keySet{keys: map[string]ed25519.PublicKey{}, dummy: make(ed25519.PublicKey, ed25519.PublicKeySize)}
	set.dummy[0] = 1
	for index, entry := range file.Keys {
		if entry.KeyID == "" || len(entry.KeyID) > 128 {
			return nil, fmt.Errorf("keys[%d]: kid is required (at most 128 characters)", index)
		}
		if entry.KeyType != "" && entry.KeyType != "OKP" || entry.Curve != "" && entry.Curve != "Ed25519" ||
			entry.Algorithm != "" && entry.Algorithm != "EdDSA" {
			return nil, fmt.Errorf("keys[%d]: only Ed25519 keys (OKP, EdDSA) are accepted", index)
		}
		key, err := decodePublicKey(entry)
		if err != nil {
			return nil, fmt.Errorf("keys[%d]: %w", index, err)
		}
		if _, exists := set.keys[entry.KeyID]; exists {
			return nil, fmt.Errorf("keys[%d]: kid %q is listed twice", index, entry.KeyID)
		}
		set.keys[entry.KeyID] = key
	}
	if len(set.keys) == 0 {
		return nil, fmt.Errorf("RUNNER_AUTH_PUBLIC_KEYS_FILE lists no key")
	}
	return set, nil
}

func decodePublicKey(entry publicKeyEntry) (ed25519.PublicKey, error) {
	text := strings.TrimSpace(entry.X)
	if text == "" {
		text = strings.TrimSpace(entry.PublicKey)
	}
	if strings.HasPrefix(text, "-----BEGIN") {
		block, _ := pem.Decode([]byte(text))
		if block == nil {
			return nil, errors.New("the PEM block cannot be read")
		}
		parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			return nil, errors.New("the PEM block is no public key")
		}
		key, ok := parsed.(ed25519.PublicKey)
		if !ok {
			return nil, errors.New("the PEM block is no Ed25519 key")
		}
		return key, nil
	}
	raw, err := decodeBase64Any(text)
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return nil, errors.New("the key must be 32 bytes, base64 or base64url")
	}
	return ed25519.PublicKey(raw), nil
}

// decodeBase64Any accepts standard and URL alphabets, with or without padding.
func decodeBase64Any(text string) ([]byte, error) {
	text = strings.TrimRight(text, "=")
	if strings.ContainsAny(text, "+/") {
		return base64.RawStdEncoding.DecodeString(text)
	}
	return base64.RawURLEncoding.DecodeString(text)
}

// TokenClaims are the claims of a broker token.
type TokenClaims struct {
	Issuer     string      `json:"iss"`
	Audience   stringList  `json:"aud"`
	Subject    string      `json:"sub"`
	Tenant     string      `json:"tid"`
	Generation int64       `json:"gen"`
	Scopes     stringList  `json:"scp"`
	IssuedAt   json.Number `json:"iat"`
	ExpiresAt  json.Number `json:"exp"`
	ID         string      `json:"jti"`
	// RunnerKey and Boot bind a data or internal token (and a receipt) to one runner (identity.go)
	RunnerKey string `json:"rk"`
	Boot      string `json:"boot"`
	// receipt fields: the broker's ledger entry and its version
	Pool          string `json:"pool"`
	WorkspaceKey  string `json:"wsk"`
	Version       int64  `json:"ver"`
	Epoch         int64  `json:"epoch"`
	RevokedBefore int64  `json:"rb"`
}

// stringList reads a JSON string or array of strings (`aud` as in RFC 7519; `scp` also space-separated).
type stringList []string

func (list *stringList) UnmarshalJSON(data []byte) error {
	var single string
	if err := json.Unmarshal(data, &single); err == nil {
		*list = strings.Fields(single)
		return nil
	}
	var many []string
	if err := json.Unmarshal(data, &many); err != nil {
		return err
	}
	*list = many
	return nil
}

func (list stringList) contains(value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

// hasScope: the token carries one of the scopes a route accepts.
func (claims *TokenClaims) hasScope(accepted []string) bool {
	for _, scope := range accepted {
		if claims.Scopes.contains(scope) {
			return true
		}
	}
	return false
}

// authError is a refusal with its HTTP status and code.
type authError struct {
	Status  int
	Code    string
	Message string
	// Reason: the metric label when it differs from Code (a token of another runner is TOKEN_INVALID to the caller)
	Reason string
}

func (refusal *authError) Error() string { return refusal.Code }

// metricReason: the label of sandbox_runner_token_refusals_total.
func (refusal *authError) metricReason() string {
	if refusal.Reason != "" {
		return refusal.Reason
	}
	return refusal.Code
}

var (
	errTokenInvalid = &authError{http.StatusUnauthorized, "TOKEN_INVALID", "the bearer token is missing, malformed, not signed by the broker or not for this audience", ""}
	errTokenExpired = &authError{http.StatusUnauthorized, "TOKEN_EXPIRED", "the bearer token expired; refresh it and repeat the call", ""}
	errTokenRevoked = &authError{http.StatusUnauthorized, "TOKEN_INVALID", "the bearer token was revoked (an older generation)", ""}
	errForbidden    = &authError{http.StatusForbidden, "FORBIDDEN", "the token lacks the scope this route needs", ""}
	errSandboxNone  = &authError{http.StatusNotFound, "SANDBOX_NOT_FOUND", "no such sandbox on this runner", ""}
	errSandboxGone  = &authError{http.StatusGone, "SANDBOX_GONE", "the sandbox was released or expired", ""}
)

// verify checks signature, key id, algorithm, audience, issuer and expiry of raw. Every refusal does the same work:
// both parts are decoded, the claims parsed and one Ed25519 signature checked (against a dummy key when the key id is
// unknown), and only then the first failure is answered.
func (set *keySet) verify(raw, audience, issuer string, now time.Time) (*TokenClaims, *authError) {
	failed := false
	if len(raw) > maxTokenBytes {
		raw, failed = "", true
	}
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		parts, failed = []string{"", "", ""}, true
	}
	headerBytes, headerErr := base64.RawURLEncoding.DecodeString(parts[0])
	payloadBytes, payloadErr := base64.RawURLEncoding.DecodeString(parts[1])
	signature, signatureErr := base64.RawURLEncoding.DecodeString(parts[2])
	failed = failed || headerErr != nil || payloadErr != nil || signatureErr != nil
	var header struct {
		Algorithm string `json:"alg"`
		KeyID     string `json:"kid"`
	}
	if json.Unmarshal(headerBytes, &header) != nil || header.Algorithm != "EdDSA" {
		failed = true
	}
	key, known := set.keys[header.KeyID]
	if !known {
		key, failed = set.dummy, true
	}
	if len(signature) != ed25519.SignatureSize {
		signature, failed = make([]byte, ed25519.SignatureSize), true
	}
	if !ed25519.Verify(key, []byte(parts[0]+"."+parts[1]), signature) {
		failed = true
	}
	claims := &TokenClaims{}
	decoder := json.NewDecoder(bytes.NewReader(payloadBytes))
	decoder.UseNumber()
	if decoder.Decode(claims) != nil {
		failed = true
	}
	expires, expiresErr := claims.ExpiresAt.Int64()
	// iat and jti are required claims of the token format: a token without them is refused
	issued, issuedErr := claims.IssuedAt.Int64()
	switch {
	case failed, !claims.Audience.contains(audience), issuer != "" && claims.Issuer != issuer, claims.ID == "",
		expiresErr != nil, issuedErr != nil, issued > now.Add(tokenIssuedAtLeeway).Unix():
		return nil, errTokenInvalid
	case expires <= now.Unix():
		return nil, errTokenExpired
	}
	return claims, nil
}

// bearerToken answers the token of `Authorization: Bearer …` ("" when absent).
func bearerToken(request *http.Request) string {
	value := request.Header.Get("Authorization")
	if len(value) > 7 && strings.EqualFold(value[:7], "bearer ") {
		return strings.TrimSpace(value[7:])
	}
	return ""
}

func writeAuthError(writer http.ResponseWriter, refusal *authError) {
	writeError(writer, refusal.Status, refusal.Code, refusal.Message)
}

package main

// Tokens: JWT with `alg` fixed to EdDSA (Ed25519) and a `kid` header. Five audiences, each with its own key (keys.go):
//   sandbox-data      one sandbox, scopes exec|files|drive or read; bound to the runner's key and boot (rk, boot);
//                     minted at create and by POST …/token
//   sandbox-internal  the broker's calls to one runner's port 8081, bound to that runner's key and boot, 60 s
//   sandbox-receipt   the ledger entry of one binding with its version (ledger.go), sent to the runner at bind and PATCH
//   sandbox-transfer  one sandbox's way to its tenant's drive through the transfer role, ends with the sandbox + grace
//   sandbox-status    the runners' status route and the api's bindings feed (no binding, no mutation)
// Rotation: the verifier of an audience holds every key id of its public-keys file; the signer uses one. Add the new
// key id to the public keys everywhere, switch the signer, remove the old key id after the longest token lifetime.

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

const (
	AudienceData     = "sandbox-data"
	AudienceInternal = "sandbox-internal"
	AudienceTransfer = "sandbox-transfer"
	AudienceReceipt  = "sandbox-receipt"
	AudienceStatus   = "sandbox-status"

	internalTokenLifetime = 60 * time.Second
	// tokenLeeway: clock skew tolerated on exp and iat
	tokenLeeway = 5 * time.Second
	maxTokenLen = 8192
)

var (
	errTokenInvalid = errors.New("TOKEN_INVALID")
	errTokenExpired = errors.New("TOKEN_EXPIRED")
)

// Claims of every token. `aud` is one string; a list holding the expected audience is accepted on read.
type Claims struct {
	Issuer    string   `json:"iss"`
	Audience  string   `json:"aud"`
	Subject   string   `json:"sub"`
	Tenant    string   `json:"tid"`
	Gen       int64    `json:"gen"`
	Scopes    []string `json:"scp"`
	IssuedAt  int64    `json:"iat"`
	ExpiresAt int64    `json:"exp"`
	ID        string   `json:"jti"`

	// RunnerKey and Boot bind a data or internal token (and a receipt) to one runner: the fingerprint of its
	// in-memory key and its boot id
	RunnerKey string `json:"rk,omitempty"`
	Boot      string `json:"boot,omitempty"`
	// receipt fields: the ledger entry the receipt stands for (gen is Gen, exp the sandbox's hard deadline)
	Pool          string `json:"pool,omitempty"`
	WorkspaceKey  string `json:"wsk,omitempty"`
	Version       int64  `json:"ver,omitempty"`
	Epoch         int64  `json:"epoch,omitempty"`
	RevokedBefore int64  `json:"rb,omitempty"`
}

type jwtHeader struct {
	Alg string `json:"alg"`
	Typ string `json:"typ,omitempty"`
	Kid string `json:"kid"`
}

func (claims *Claims) hasScope(scope string) bool {
	for _, held := range claims.Scopes {
		if held == scope {
			return true
		}
	}
	return false
}

// Signer mints tokens with one key id.
type Signer struct {
	keyID      string
	privateKey ed25519.PrivateKey
	issuer     string
}

func newSigner(keyID string, privateKey ed25519.PrivateKey, issuer string) *Signer {
	return &Signer{keyID: keyID, privateKey: privateKey, issuer: issuer}
}

func (signer *Signer) publicKey() ed25519.PublicKey {
	return signer.privateKey.Public().(ed25519.PublicKey)
}

// sign completes iss, iat and jti and answers the compact token.
func (signer *Signer) sign(claims Claims, now time.Time) string {
	claims.Issuer = signer.issuer
	if claims.IssuedAt == 0 {
		claims.IssuedAt = now.Unix()
	}
	if claims.ID == "" {
		claims.ID = randomToken(16)
	}
	if claims.Scopes == nil {
		claims.Scopes = []string{}
	}
	header, _ := json.Marshal(jwtHeader{Alg: "EdDSA", Typ: "JWT", Kid: signer.keyID})
	payload, _ := json.Marshal(claims)
	signingInput := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload)
	signature := ed25519.Sign(signer.privateKey, []byte(signingInput))
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(signature)
}

// Verifier checks tokens against every known public key.
type Verifier struct {
	issuer string
	keys   map[string]ed25519.PublicKey
}

func newVerifier(issuer string, keys map[string]ed25519.PublicKey) *Verifier {
	return &Verifier{issuer: issuer, keys: keys}
}

// verify checks format, alg, kid, signature, issuer, audience and expiry. Every failure but expiry is
// errTokenInvalid.
func (verifier *Verifier) verify(token, audience string, now time.Time) (*Claims, error) {
	if token == "" || len(token) > maxTokenLen {
		return nil, errTokenInvalid
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, errTokenInvalid
	}
	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, errTokenInvalid
	}
	var header jwtHeader
	if json.Unmarshal(headerBytes, &header) != nil || header.Alg != "EdDSA" {
		return nil, errTokenInvalid
	}
	publicKey, known := verifier.keys[header.Kid]
	if !known {
		return nil, errTokenInvalid
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(signature) != ed25519.SignatureSize {
		return nil, errTokenInvalid
	}
	if !ed25519.Verify(publicKey, []byte(parts[0]+"."+parts[1]), signature) {
		return nil, errTokenInvalid
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, errTokenInvalid
	}
	claims, err := decodeClaims(payload, audience)
	if err != nil {
		return nil, errTokenInvalid
	}
	if claims.Issuer != verifier.issuer || claims.Audience != audience || claims.Subject == "" {
		return nil, errTokenInvalid
	}
	if claims.IssuedAt > now.Add(tokenLeeway).Unix() {
		return nil, errTokenInvalid
	}
	if claims.ExpiresAt == 0 || now.Add(-tokenLeeway).Unix() >= claims.ExpiresAt {
		return nil, errTokenExpired
	}
	return claims, nil
}

// decodeClaims reads the payload; `aud` may be a string or a list that holds the expected audience.
func decodeClaims(payload []byte, audience string) (*Claims, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(payload, &raw); err != nil {
		return nil, err
	}
	if audienceRaw, ok := raw["aud"]; ok && len(audienceRaw) > 0 && audienceRaw[0] == '[' {
		var audiences []string
		if err := json.Unmarshal(audienceRaw, &audiences); err != nil {
			return nil, err
		}
		chosen := ""
		for _, candidate := range audiences {
			if candidate == audience {
				chosen = candidate
			}
		}
		replacement, _ := json.Marshal(chosen)
		raw["aud"] = replacement
		payload, _ = json.Marshal(raw)
	}
	claims := &Claims{}
	if err := json.Unmarshal(payload, claims); err != nil {
		return nil, err
	}
	return claims, nil
}

// loadSigningKey reads an Ed25519 private key as PEM PKCS#8.
func loadSigningKey(path string) (ed25519.PrivateKey, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("signing key: %w", err)
	}
	block, _ := pem.Decode(content)
	if block == nil || block.Type != "PRIVATE KEY" {
		return nil, fmt.Errorf("signing key: %s holds no PEM PRIVATE KEY block", path)
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("signing key: %w", err)
	}
	privateKey, ok := parsed.(ed25519.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("signing key: %s is not an Ed25519 key", path)
	}
	return privateKey, nil
}

// publicKeysFile is the shared format of runner and broker:
// {"keys":[{"kid","kty":"OKP","crv":"Ed25519","alg":"EdDSA","x":<base64url>,"publicKey":<base64>}]}; x or publicKey.
type publicKeysFile struct {
	Keys []publicKeyEntry `json:"keys"`
}

type publicKeyEntry struct {
	Kid       string `json:"kid"`
	Kty       string `json:"kty,omitempty"`
	Crv       string `json:"crv,omitempty"`
	Alg       string `json:"alg,omitempty"`
	X         string `json:"x,omitempty"`
	PublicKey string `json:"publicKey,omitempty"`
}

func loadPublicKeys(path string) (map[string]ed25519.PublicKey, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("public keys: %w", err)
	}
	return parsePublicKeys(content)
}

func parsePublicKeys(content []byte) (map[string]ed25519.PublicKey, error) {
	var file publicKeysFile
	if err := json.Unmarshal(content, &file); err != nil {
		return nil, fmt.Errorf("public keys: %w", err)
	}
	keys := map[string]ed25519.PublicKey{}
	for _, entry := range file.Keys {
		if entry.Kid == "" || (entry.Kty != "" && entry.Kty != "OKP") || (entry.Crv != "" && entry.Crv != "Ed25519") ||
			(entry.Alg != "" && entry.Alg != "EdDSA") {
			return nil, fmt.Errorf("public keys: entry %q is not an Ed25519 key with a kid", entry.Kid)
		}
		var raw []byte
		var err error
		switch {
		case entry.X != "":
			raw, err = base64.RawURLEncoding.DecodeString(strings.TrimRight(entry.X, "="))
		case entry.PublicKey != "":
			raw, err = base64.StdEncoding.DecodeString(entry.PublicKey)
		default:
			err = errors.New("no key material")
		}
		if err != nil || len(raw) != ed25519.PublicKeySize {
			return nil, fmt.Errorf("public keys: entry %q has no valid 32-byte key", entry.Kid)
		}
		if _, duplicate := keys[entry.Kid]; duplicate {
			return nil, fmt.Errorf("public keys: kid %q appears twice", entry.Kid)
		}
		keys[entry.Kid] = ed25519.PublicKey(raw)
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("public keys: the file holds no key")
	}
	return keys, nil
}

// encodePublicKeys writes the shared public-keys format.
func encodePublicKeys(keys map[string]ed25519.PublicKey) []byte {
	file := publicKeysFile{}
	for kid, key := range keys {
		file.Keys = append(file.Keys, publicKeyEntry{Kid: kid, Kty: "OKP", Crv: "Ed25519", Alg: "EdDSA",
			X: base64.RawURLEncoding.EncodeToString(key), PublicKey: base64.StdEncoding.EncodeToString(key)})
	}
	encoded, _ := json.MarshalIndent(file, "", "  ")
	return append(encoded, '\n')
}

func encodePrivateKeyPEM(privateKey ed25519.PrivateKey) []byte {
	der, _ := x509.MarshalPKCS8PrivateKey(privateKey)
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
}

// randomToken answers n random bytes, base64url without padding.
func randomToken(n int) string {
	buffer := make([]byte, n)
	if _, err := rand.Read(buffer); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(buffer)
}

// bearerToken reads `Authorization: Bearer <token>`.
func bearerToken(value string) string {
	if len(value) > 7 && strings.EqualFold(value[:7], "bearer ") {
		return strings.TrimSpace(value[7:])
	}
	return ""
}

package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"strings"
	"testing"
	"time"
)

// testSigner mints broker tokens for the tests.
type testSigner struct {
	keyID   string
	private ed25519.PrivateKey
	public  ed25519.PublicKey
}

func newTestSigner(t *testing.T, keyID string) *testSigner {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return &testSigner{keyID: keyID, private: private, public: public}
}

func (signer *testSigner) keySet(t *testing.T) *keySet {
	t.Helper()
	content, _ := json.Marshal(map[string]any{"keys": []map[string]any{{"kid": signer.keyID, "kty": "OKP", "crv": "Ed25519",
		"alg": "EdDSA", "x": base64.RawURLEncoding.EncodeToString(signer.public)}}})
	set, err := parseKeySet(content)
	if err != nil {
		t.Fatal(err)
	}
	return set
}

func encodeSegment(value any) string {
	encoded, _ := json.Marshal(value)
	return base64.RawURLEncoding.EncodeToString(encoded)
}

// sign builds header.payload.signature with the given header and claims.
func (signer *testSigner) sign(header, claims map[string]any) string {
	input := encodeSegment(header) + "." + encodeSegment(claims)
	return input + "." + base64.RawURLEncoding.EncodeToString(ed25519.Sign(signer.private, []byte(input)))
}

// token mints a valid token; adjust changes the claims.
func (signer *testSigner) token(audience, sandbox string, adjust func(map[string]any)) string {
	now := time.Now()
	claims := map[string]any{"iss": "sandbox.test", "aud": audience, "sub": sandbox, "tid": "tenant-a", "gen": 0,
		"scp": []string{ScopeExec, ScopeFiles, ScopeDrive}, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix(), "jti": randomHex(8)}
	if adjust != nil {
		adjust(claims)
	}
	return signer.sign(map[string]any{"alg": "EdDSA", "kid": signer.keyID, "typ": "JWT"}, claims)
}

func TestKeySetFormats(t *testing.T) {
	signer := newTestSigner(t, "k1")
	der, _ := x509.MarshalPKIXPublicKey(signer.public)
	pemText := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
	for name, entry := range map[string]map[string]any{
		"jwk x":         {"kid": "k1", "x": base64.RawURLEncoding.EncodeToString(signer.public)},
		"base64 padded": {"kid": "k1", "publicKey": base64.StdEncoding.EncodeToString(signer.public)},
		"pem":           {"kid": "k1", "publicKey": pemText},
	} {
		content, _ := json.Marshal(map[string]any{"keys": []any{entry}})
		set, err := parseKeySet(content)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, refusal := set.verify(signer.token(AudienceData, "sbx_1", nil), AudienceData, "", time.Now()); refusal != nil {
			t.Fatalf("%s: token refused: %v", name, refusal.Code)
		}
	}
	for name, content := range map[string]string{
		"no keys":     `{"keys": []}`,
		"short key":   `{"keys": [{"kid": "k1", "x": "AAAA"}]}`,
		"other curve": `{"keys": [{"kid": "k1", "crv": "P-256", "x": "` + base64.RawURLEncoding.EncodeToString(signer.public) + `"}]}`,
		"no kid":      `{"keys": [{"x": "` + base64.RawURLEncoding.EncodeToString(signer.public) + `"}]}`,
		"not json":    `keys`,
	} {
		if _, err := parseKeySet([]byte(content)); err == nil {
			t.Fatalf("%s: accepted", name)
		}
	}
}

func TestTokenVerification(t *testing.T) {
	signer := newTestSigner(t, "k1")
	other := newTestSigner(t, "k1")
	stranger := newTestSigner(t, "k9")
	set := signer.keySet(t)
	now := time.Now()
	valid := signer.token(AudienceData, "sbx_1", nil)
	tampered := strings.Split(valid, ".")
	tampered[1] = encodeSegment(map[string]any{"aud": AudienceData, "sub": "sbx_2", "tid": "tenant-a", "exp": now.Add(time.Hour).Unix()})
	cases := []struct {
		name, token, code string
	}{
		{"valid", valid, ""},
		{"empty", "", "TOKEN_INVALID"},
		{"garbage", "a.b.c", "TOKEN_INVALID"},
		{"two parts", "a.b", "TOKEN_INVALID"},
		{"tampered payload", strings.Join(tampered, "."), "TOKEN_INVALID"},
		{"signed by another key with the same kid", other.token(AudienceData, "sbx_1", nil), "TOKEN_INVALID"},
		{"unknown kid", stranger.token(AudienceData, "sbx_1", nil), "TOKEN_INVALID"},
		{"alg none", encodeSegment(map[string]any{"alg": "none", "kid": "k1"}) + "." + strings.Split(valid, ".")[1] + ".", "TOKEN_INVALID"},
		{"alg HS256", signer.sign(map[string]any{"alg": "HS256", "kid": "k1"}, map[string]any{"aud": AudienceData, "exp": now.Add(time.Hour).Unix()}), "TOKEN_INVALID"},
		{"wrong audience", signer.token(AudienceInternal, "sbx_1", nil), "TOKEN_INVALID"},
		{"audience list", signer.token(AudienceData, "sbx_1", func(c map[string]any) { c["aud"] = []string{"x", AudienceData} }), ""},
		{"wrong issuer", signer.token(AudienceData, "sbx_1", func(c map[string]any) { c["iss"] = "elsewhere" }), "TOKEN_INVALID"},
		{"no exp", signer.token(AudienceData, "sbx_1", func(c map[string]any) { delete(c, "exp") }), "TOKEN_INVALID"},
		{"expired", signer.token(AudienceData, "sbx_1", func(c map[string]any) { c["exp"] = now.Add(-time.Second).Unix() }), "TOKEN_EXPIRED"},
		{"issued in the future", signer.token(AudienceData, "sbx_1", func(c map[string]any) { c["iat"] = now.Add(time.Hour).Unix() }), "TOKEN_INVALID"},
		{"too long", signer.token(AudienceData, strings.Repeat("x", maxTokenBytes), nil), "TOKEN_INVALID"},
	}
	for _, testCase := range cases {
		claims, refusal := set.verify(testCase.token, AudienceData, "sandbox.test", now)
		switch {
		case testCase.code == "" && refusal != nil:
			t.Errorf("%s: refused with %s", testCase.name, refusal.Code)
		case testCase.code == "" && claims.Subject != "sbx_1":
			t.Errorf("%s: sub = %q", testCase.name, claims.Subject)
		case testCase.code != "" && (refusal == nil || refusal.Code != testCase.code):
			t.Errorf("%s: want %s, got %v", testCase.name, testCase.code, refusal)
		}
		if refusal != nil && refusal.Status != http.StatusUnauthorized {
			t.Errorf("%s: status %d", testCase.name, refusal.Status)
		}
	}
	// scopes as a space-separated string
	claims, refusal := set.verify(signer.token(AudienceData, "sbx_1", func(c map[string]any) { c["scp"] = "read files" }), AudienceData, "", now)
	if refusal != nil || !claims.hasScope([]string{ScopeFiles}) || claims.hasScope([]string{ScopeExec}) {
		t.Fatalf("scope string: %v %v", claims, refusal)
	}
}

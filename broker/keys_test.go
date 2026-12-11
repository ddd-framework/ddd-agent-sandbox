package main

// Keys per audience: the start refusals (legacy single key, missing keys, one key in two audiences), keygen
// -audiences, and verification only with the token's own audience.

import (
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// writeAudienceKeys writes a key pair per audience into directory and answers the configuration naming them.
func writeAudienceKeys(t *testing.T, directory string) map[string]AudienceKeyConfig {
	t.Helper()
	keys := map[string]AudienceKeyConfig{}
	for _, audience := range allAudiences {
		publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		short := audienceShortName[audience]
		signing := filepath.Join(directory, short+"-signing-key.pem")
		public := filepath.Join(directory, short+"-public-keys.json")
		if err := os.WriteFile(signing, encodePrivateKeyPEM(privateKey), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(public, encodePublicKeys(map[string]ed25519.PublicKey{short + "-1": publicKey}), 0o644); err != nil {
			t.Fatal(err)
		}
		keys[audience] = AudienceKeyConfig{SigningKeyFile: signing, SigningKeyID: short + "-1", PublicKeysFile: public}
	}
	return keys
}

func TestKeysPerAudienceStartRefusals(t *testing.T) {
	directory := t.TempDir()
	keys := writeAudienceKeys(t, directory)
	api := map[string]bool{"api": true, "edge": true}
	// the 1.0 single key alone: refused, naming the new variables
	legacy := Config{Roles: api, AudienceKeys: map[string]AudienceKeyConfig{}, LegacySigningKeyFile: keys[AudienceData].SigningKeyFile}
	if _, err := loadKeyRing(legacy, "iss"); err == nil || !strings.Contains(err.Error(), "BROKER_DATA_SIGNING_KEY_FILE") ||
		!strings.Contains(err.Error(), "BROKER_STATUS_SIGNING_KEY_FILE") || !strings.Contains(err.Error(), "no longer read") {
		t.Fatalf("legacy key alone: %v", err)
	}
	// one audience missing
	partial := map[string]AudienceKeyConfig{}
	for audience, config := range keys {
		partial[audience] = config
	}
	delete(partial, AudienceReceipt)
	if _, err := loadKeyRing(Config{Roles: api, AudienceKeys: partial}, "iss"); err == nil || !strings.Contains(err.Error(), "BROKER_RECEIPT_SIGNING_KEY_FILE") {
		t.Fatalf("receipt key missing: %v", err)
	}
	// two audiences sharing one key: by signing key, and by a public-keys file
	shared := map[string]AudienceKeyConfig{}
	for audience, config := range keys {
		shared[audience] = config
	}
	shared[AudienceInternal] = AudienceKeyConfig{SigningKeyFile: keys[AudienceData].SigningKeyFile, SigningKeyID: "internal-1"}
	if _, err := loadKeyRing(Config{Roles: api, AudienceKeys: shared}, "iss"); err == nil || !strings.Contains(err.Error(), "own key") {
		t.Fatalf("shared signing key: %v", err)
	}
	shared[AudienceInternal] = keys[AudienceInternal]
	shared[AudienceStatus] = AudienceKeyConfig{SigningKeyFile: keys[AudienceStatus].SigningKeyFile, SigningKeyID: "status-1",
		PublicKeysFile: keys[AudienceTransfer].PublicKeysFile}
	if _, err := loadKeyRing(Config{Roles: api, AudienceKeys: shared}, "iss"); err == nil || !strings.Contains(err.Error(), "own key") {
		t.Fatalf("a public key of another audience: %v", err)
	}
	// the complete set
	ring, err := loadKeyRing(Config{Roles: api, AudienceKeys: keys}, "iss")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for _, audience := range allAudiences {
		token, err := ring.sign(audience, Claims{Subject: "s", ExpiresAt: now.Add(time.Minute).Unix()}, now)
		if err != nil {
			t.Fatal(err)
		}
		for _, other := range allAudiences {
			_, err := ring.verify(token, other, now)
			if (other == audience) != (err == nil) {
				t.Fatalf("token of %s verified as %s: %v", audience, other, err)
			}
		}
	}
	// transfer alone: transfer public keys and the status signing key (its bindings feed), nothing else
	transferOnly := Config{Roles: map[string]bool{"transfer": true}, AudienceKeys: map[string]AudienceKeyConfig{
		AudienceTransfer: {PublicKeysFile: keys[AudienceTransfer].PublicKeysFile}}}
	if _, err := loadKeyRing(transferOnly, "iss"); err == nil || !strings.Contains(err.Error(), "BROKER_STATUS_SIGNING_KEY_FILE") {
		t.Fatalf("transfer without the status key: %v", err)
	}
	transferOnly.AudienceKeys[AudienceStatus] = keys[AudienceStatus]
	transferRing, err := loadKeyRing(transferOnly, "iss")
	if err != nil {
		t.Fatal(err)
	}
	if transferRing.signers[AudienceTransfer] != nil || transferRing.signers[AudienceData] != nil || transferRing.signers[AudienceInternal] != nil {
		t.Fatal("the transfer role holds a signing key beyond status")
	}
}

func TestKeygenAudiences(t *testing.T) {
	directory := t.TempDir()
	if code := runKeygen([]string{"-audiences", "-kid", "k1", "-out", directory}); code != 0 {
		t.Fatalf("keygen: %d", code)
	}
	keys := map[string]AudienceKeyConfig{}
	seen := map[string]bool{}
	for _, audience := range allAudiences {
		short := audienceShortName[audience]
		keys[audience] = AudienceKeyConfig{SigningKeyFile: filepath.Join(directory, short+"-signing-key.pem"), SigningKeyID: "k1",
			PublicKeysFile: filepath.Join(directory, short+"-public-keys.json")}
		loaded, err := loadPublicKeys(keys[audience].PublicKeysFile)
		if err != nil {
			t.Fatal(err)
		}
		if seen[string(loaded["k1"])] {
			t.Fatal("keygen wrote one key for two audiences")
		}
		seen[string(loaded["k1"])] = true
	}
	if _, err := loadKeyRing(Config{Roles: map[string]bool{"api": true, "edge": true}, AudienceKeys: keys}, "iss"); err != nil {
		t.Fatalf("keys of keygen -audiences: %v", err)
	}
	// rotation: a second key id merged beside the first
	rotated := t.TempDir()
	if code := runKeygen([]string{"-audiences", "-kid", "k2", "-out", rotated, "-merge", directory}); code != 0 {
		t.Fatalf("keygen rotation: %d", code)
	}
	merged, err := loadPublicKeys(filepath.Join(rotated, "data-public-keys.json"))
	if err != nil || len(merged) != 2 {
		t.Fatalf("merged data keys: %d %v", len(merged), err)
	}
}

func TestReadConfigNeedsLedgerAndAPIURL(t *testing.T) {
	t.Setenv("BROKER_LEDGER", "")
	if _, err := readConfig([]string{"-roles", "api,edge"}); err == nil || !strings.Contains(err.Error(), "BROKER_LEDGER") {
		t.Fatalf("api without ledger: %v", err)
	}
	if _, err := readConfig([]string{"-roles", "api,edge", "-ledger", "file"}); err == nil || !strings.Contains(err.Error(), "BROKER_LEDGER_DIR") {
		t.Fatalf("file ledger without directory: %v", err)
	}
	if _, err := readConfig([]string{"-roles", "api,edge", "-ledger", "configmap"}); err == nil || !strings.Contains(err.Error(), "BROKER_LEDGER_NAMESPACE") {
		t.Fatalf("configmap ledger without namespace: %v", err)
	}
	if _, err := readConfig([]string{"-roles", "edge"}); err == nil || !strings.Contains(err.Error(), "api process") {
		t.Fatalf("edge alone: %v", err)
	}
	if _, err := readConfig([]string{"-roles", "transfer"}); err == nil || !strings.Contains(err.Error(), "BROKER_API_URL") {
		t.Fatalf("transfer without api url: %v", err)
	}
	if _, err := readConfig([]string{"-roles", "api,edge", "-ledger", "file", "-ledger-dir", t.TempDir()}); err != nil {
		t.Fatalf("api with file ledger: %v", err)
	}
}

// injectFeed gives a transfer-only broker a fresh bindings view (as if its feed had just answered).
func injectFeed(broker *Broker, bindings ...feedBinding) {
	feed := broker.feed
	feed.mutex.Lock()
	defer feed.mutex.Unlock()
	for _, binding := range bindings {
		feed.bindings[feedKey(binding.Tenant, binding.SandboxID)] = binding
	}
	feed.freshAt = time.Now()
}

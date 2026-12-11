package main

// Keys per audience. Every audience has its own Ed25519 key, so a holder of one key can mint nothing another audience
// accepts:
//
//	audience          signed by   verified by
//	sandbox-data      api         edge, runner
//	sandbox-internal  api         runner
//	sandbox-receipt   api         runner, api (the receipts runners return in their status)
//	sandbox-transfer  api         transfer
//	sandbox-status    api, transfer (its bindings feed), edge   runner (status route), api (bindings feed)
//
// Environment per audience: BROKER_<AUD>_SIGNING_KEY_FILE + BROKER_<AUD>_SIGNING_KEY_ID (the key that signs) and
// BROKER_<AUD>_PUBLIC_KEYS_FILE (optional: further key ids that verify, for rotation). A verifier knows its audience's
// public-keys file plus its own signing key; never a key of another audience. Two audiences sharing one key refuse the
// start, so does the single key of 1.0 (BROKER_SIGNING_KEY_FILE) alone.

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// allAudiences in a fixed order (keygen, error messages).
var allAudiences = []string{AudienceData, AudienceInternal, AudienceReceipt, AudienceTransfer, AudienceStatus}

// audienceEnvName: the audience's part of its environment variables (BROKER_<NAME>_…).
var audienceEnvName = map[string]string{AudienceData: "DATA", AudienceInternal: "INTERNAL", AudienceReceipt: "RECEIPT",
	AudienceTransfer: "TRANSFER", AudienceStatus: "STATUS"}

// audienceShortName: the audience's file names of `broker keygen -audiences`.
var audienceShortName = map[string]string{AudienceData: "data", AudienceInternal: "internal", AudienceReceipt: "receipt",
	AudienceTransfer: "transfer", AudienceStatus: "status"}

// AudienceKeyConfig: the key files of one audience.
type AudienceKeyConfig struct {
	SigningKeyFile string
	SigningKeyID   string
	PublicKeysFile string
}

// KeyRing holds the signer and the verifier of every audience this process uses.
type KeyRing struct {
	signers   map[string]*Signer
	verifiers map[string]*Verifier

	mutex sync.Mutex
	// cached: tokens reused while they have more than half their life left, by audience and runner identity
	cached map[string]cachedToken
}

type cachedToken struct {
	token   string
	expires time.Time
}

func newKeyRing() *KeyRing {
	return &KeyRing{signers: map[string]*Signer{}, verifiers: map[string]*Verifier{}, cached: map[string]cachedToken{}}
}

// signerFor answers the audience's signer (nil: this process does not sign it).
func (ring *KeyRing) signerFor(audience string) *Signer {
	if ring == nil {
		return nil
	}
	return ring.signers[audience]
}

// sign mints a token of the audience; it fails when this process holds no key of it.
func (ring *KeyRing) sign(audience string, claims Claims, now time.Time) (string, error) {
	signer := ring.signerFor(audience)
	if signer == nil {
		return "", fmt.Errorf("no signing key of audience %s", audience)
	}
	claims.Audience = audience
	return signer.sign(claims, now), nil
}

// verify checks a token against the keys of exactly its audience.
func (ring *KeyRing) verify(token, audience string, now time.Time) (*Claims, error) {
	if ring == nil || ring.verifiers[audience] == nil {
		return nil, errTokenInvalid
	}
	return ring.verifiers[audience].verify(token, audience, now)
}

// RunnerIdentity names one runner process: the fingerprint of its in-memory key and its boot id. A runner restart
// changes both; an address reused by another pod cannot answer with the old key.
type RunnerIdentity struct {
	Fingerprint string
	BootID      string
}

func (identity RunnerIdentity) known() bool {
	return identity.Fingerprint != "" && identity.BootID != ""
}

func (identity RunnerIdentity) key() string {
	return identity.Fingerprint + "\x00" + identity.BootID
}

// internalToken answers a token of audience sandbox-internal for exactly this runner (rk, boot), cached per runner
// while it has more than half of its 60 s left. Without the runner's identity there is no token (fail closed).
func (ring *KeyRing) internalToken(identity RunnerIdentity, now time.Time) (string, error) {
	if !identity.known() {
		return "", errors.New("the runner's key and boot are unknown (no signed status yet)")
	}
	return ring.cachedToken(AudienceInternal, identity, now, func() Claims {
		return Claims{Subject: "broker", Scopes: []string{"internal"}, RunnerKey: identity.Fingerprint, Boot: identity.BootID}
	})
}

// statusToken answers a token of audience sandbox-status (the runners' status route, the api's bindings feed).
func (ring *KeyRing) statusToken(now time.Time) (string, error) {
	return ring.cachedToken(AudienceStatus, RunnerIdentity{}, now, func() Claims {
		return Claims{Subject: "broker", Scopes: []string{"status"}}
	})
}

func (ring *KeyRing) cachedToken(audience string, identity RunnerIdentity, now time.Time, claims func() Claims) (string, error) {
	ring.mutex.Lock()
	defer ring.mutex.Unlock()
	cacheKey := audience + "\x00" + identity.key()
	if held, ok := ring.cached[cacheKey]; ok && now.Add(internalTokenLifetime/2).Before(held.expires) {
		return held.token, nil
	}
	if len(ring.cached) > 4096 {
		// runners come and go: forget expired tokens
		for name, held := range ring.cached {
			if !now.Before(held.expires) {
				delete(ring.cached, name)
			}
		}
	}
	expires := now.Add(internalTokenLifetime)
	request := claims()
	request.ExpiresAt = expires.Unix()
	token, err := ring.sign(audience, request, now)
	if err != nil {
		return "", err
	}
	ring.cached[cacheKey] = cachedToken{token: token, expires: expires}
	return token, nil
}

// keyNeeds: the audiences a process signs and verifies for its roles.
type keyNeeds struct {
	sign   map[string]bool
	verify map[string]bool
}

func needsOf(roles map[string]bool) keyNeeds {
	needs := keyNeeds{sign: map[string]bool{}, verify: map[string]bool{}}
	if roles["api"] {
		for _, audience := range allAudiences {
			needs.sign[audience] = true
		}
		needs.verify[AudienceReceipt] = true
		needs.verify[AudienceStatus] = true
	}
	if roles["edge"] {
		needs.verify[AudienceData] = true
		needs.sign[AudienceStatus] = true
	}
	if roles["transfer"] {
		needs.verify[AudienceTransfer] = true
		if !roles["api"] {
			// the bindings feed of the api (transfer.go)
			needs.sign[AudienceStatus] = true
		}
	}
	return needs
}

// loadKeyRing reads the keys of every audience the roles need. A verifier holds the audience's public-keys file and
// the audience's own signing key; the legacy single key alone refuses the start, and so does one key in two audiences.
func loadKeyRing(config Config, issuer string) (*KeyRing, error) {
	needs := needsOf(config.Roles)
	var missing []string
	for _, audience := range allAudiences {
		keys := config.AudienceKeys[audience]
		name := audienceEnvName[audience]
		if needs.sign[audience] && (keys.SigningKeyFile == "" || keys.SigningKeyID == "") {
			missing = append(missing, "BROKER_"+name+"_SIGNING_KEY_FILE and BROKER_"+name+"_SIGNING_KEY_ID")
		} else if needs.verify[audience] && keys.SigningKeyFile == "" && keys.PublicKeysFile == "" {
			missing = append(missing, "BROKER_"+name+"_PUBLIC_KEYS_FILE")
		}
	}
	if len(missing) > 0 {
		message := "roles " + strings.Join(sortedRoles(config.Roles), ",") + " need one key per audience: " + strings.Join(missing, ", ")
		if config.LegacySigningKeyFile != "" || config.LegacyPublicKeysFile != "" {
			message += " (BROKER_SIGNING_KEY_FILE, BROKER_SIGNING_KEY_ID and BROKER_PUBLIC_KEYS_FILE are no longer read: " +
				"every audience has its own key, see `broker keygen -audiences`)"
		}
		return nil, errors.New(message)
	}
	ring := newKeyRing()
	owner := map[string]string{}
	claim := func(audience string, key ed25519.PublicKey, where string) error {
		fingerprint := string(key)
		if other, taken := owner[fingerprint]; taken && other != audience {
			return fmt.Errorf("keys: %s holds a key of audience %s too; every audience needs its own key", where, other)
		}
		owner[fingerprint] = audience
		return nil
	}
	for _, audience := range allAudiences {
		keys := config.AudienceKeys[audience]
		name := audienceEnvName[audience]
		if !needs.sign[audience] && !needs.verify[audience] {
			continue
		}
		verifierKeys := map[string]ed25519.PublicKey{}
		if keys.PublicKeysFile != "" {
			loaded, err := loadPublicKeys(keys.PublicKeysFile)
			if err != nil {
				return nil, fmt.Errorf("BROKER_%s_PUBLIC_KEYS_FILE: %w", name, err)
			}
			for kid, key := range loaded {
				if err := claim(audience, key, "BROKER_"+name+"_PUBLIC_KEYS_FILE (kid "+kid+")"); err != nil {
					return nil, err
				}
				verifierKeys[kid] = key
			}
		}
		if keys.SigningKeyFile != "" {
			if keys.SigningKeyID == "" || !regexpKeyID(keys.SigningKeyID) {
				return nil, fmt.Errorf("BROKER_%s_SIGNING_KEY_ID must match [A-Za-z0-9._-]{1,64}", name)
			}
			privateKey, err := loadSigningKey(keys.SigningKeyFile)
			if err != nil {
				return nil, fmt.Errorf("BROKER_%s_SIGNING_KEY_FILE: %w", name, err)
			}
			signer := newSigner(keys.SigningKeyID, privateKey, issuer)
			if err := claim(audience, signer.publicKey(), "BROKER_"+name+"_SIGNING_KEY_FILE"); err != nil {
				return nil, err
			}
			if known, ok := verifierKeys[keys.SigningKeyID]; ok && !known.Equal(signer.publicKey()) {
				return nil, fmt.Errorf("BROKER_%s_PUBLIC_KEYS_FILE: kid %s does not belong to the signing key", name, keys.SigningKeyID)
			}
			verifierKeys[keys.SigningKeyID] = signer.publicKey()
			ring.signers[audience] = signer
		}
		if needs.verify[audience] || ring.signers[audience] != nil {
			ring.verifiers[audience] = newVerifier(issuer, verifierKeys)
		}
	}
	return ring, nil
}

func sortedRoles(roles map[string]bool) []string {
	names := make([]string, 0, len(roles))
	for role := range roles {
		names = append(names, role)
	}
	sort.Strings(names)
	return names
}

// keyFingerprint: base64url of the SHA-256 of a raw Ed25519 public key (the runner's rk).
func keyFingerprint(publicKey ed25519.PublicKey) string {
	sum := sha256.Sum256(publicKey)
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// runKeygenAudiences writes one key pair per audience: <audience>-signing-key.pem and <audience>-public-keys.json in
// -out; -merge names a directory of earlier public-keys files whose keys stay in the new ones (rotation).
func runKeygenAudiences(keyID, output, merge string) int {
	for _, audience := range allAudiences {
		short := audienceShortName[audience]
		publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			fmt.Fprintln(os.Stderr, "keygen:", err)
			return 1
		}
		keys := map[string]ed25519.PublicKey{}
		if merge != "" {
			loaded, err := loadPublicKeys(filepath.Join(merge, short+"-public-keys.json"))
			if err != nil {
				fmt.Fprintln(os.Stderr, "keygen:", err)
				return 1
			}
			keys = loaded
		}
		keys[keyID] = publicKey
		signingPath := filepath.Join(output, short+"-signing-key.pem")
		publicPath := filepath.Join(output, short+"-public-keys.json")
		if err := os.WriteFile(signingPath, encodePrivateKeyPEM(privateKey), 0o600); err != nil {
			fmt.Fprintln(os.Stderr, "keygen:", err)
			return 1
		}
		if err := os.WriteFile(publicPath, encodePublicKeys(keys), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "keygen:", err)
			return 1
		}
		fmt.Printf("%-16s wrote %s and %s (kid %s)\n", audience, signingPath, publicPath, keyID)
	}
	return 0
}

// keygenFlags is shared by both keygen modes.
func keygenFlags() (*flag.FlagSet, *string, *string, *string, *bool) {
	flags := flag.NewFlagSet("keygen", flag.ContinueOnError)
	keyID := flags.String("kid", "", "key id of the new key(s)")
	output := flags.String("out", ".", "output directory")
	merge := flags.String("merge", "", "rotation: an existing public-keys.json (single key), or with -audiences the directory of the existing <audience>-public-keys.json")
	audiences := flags.Bool("audiences", false, "one key pair per audience (data, internal, receipt, transfer, status)")
	return flags, keyID, output, merge, audiences
}

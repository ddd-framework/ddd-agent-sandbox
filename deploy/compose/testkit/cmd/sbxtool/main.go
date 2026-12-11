// sbxtool: helpers of the compose test of the sandbox service (standard library only).
//
//	sbxtool gen --out DIR [--issuer sandbox.compose] [--kid it-<date>]
//	    writes a fresh Ed25519 signing key, the public key set, one key pair per audience (data, internal, receipt,
//	    transfer, status: signing/<audience>-signing-key.pem, public/<audience>-public-keys.json), six API keys of two tenants (one limited to a documentation
//	    source range, one spare key the reload section removes), two drive credentials,
//	    the tenant file and the fake drive's host file. Nothing of it is ever checked in: DIR is a throwaway folder.
//	sbxtool mint --key DIR/signing/signing-key.pem --kid KID --claims '{"aud":"sandbox-data",...}' [--alg EdDSA]
//	    prints a JWT signed with the key (negative tests build tampered variants of it).
//	sbxtool probe METHOD URL [-H 'Name: value']... [--data TEXT] [--timeout SECONDS]
//	    one HTTP request from inside the compose network; prints the status, a newline, then the body.
//	sbxtool sleep
//	    keeps the toolbox container alive.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func main() {
	if len(os.Args) < 2 {
		fail("usage: sbxtool gen|mint|probe|sleep …")
	}
	switch os.Args[1] {
	case "gen":
		generate(os.Args[2:])
	case "mint":
		mint(os.Args[2:])
	case "probe":
		probe(os.Args[2:])
	case "sleep":
		for {
			time.Sleep(time.Hour)
		}
	default:
		fail("unknown command " + os.Args[1])
	}
}

func fail(message string) {
	fmt.Fprintln(os.Stderr, "sbxtool: "+message)
	os.Exit(2)
}

func must(err error) {
	if err != nil {
		fail(err.Error())
	}
}

func write(path string, content []byte, mode os.FileMode) {
	must(os.MkdirAll(filepath.Dir(path), 0o755))
	must(os.WriteFile(path, content, mode))
}

const keyIDAlphabet = "abcdefghijklmnopqrstuvwxyz0123456789"

func randomKeyID() string {
	buffer := make([]byte, 12)
	_, err := rand.Read(buffer)
	must(err)
	for index := range buffer {
		buffer[index] = keyIDAlphabet[int(buffer[index])%len(keyIDAlphabet)]
	}
	return string(buffer)
}

// apiKey returns the plaintext key `sbk_<12-char id>_<43-char secret>`, its id and the hex sha256 of the key.
func apiKey() (plaintext, keyID, hash string) {
	secret := make([]byte, 32)
	_, err := rand.Read(secret)
	must(err)
	keyID = randomKeyID()
	plaintext = "sbk_" + keyID + "_" + base64.RawURLEncoding.EncodeToString(secret)
	sum := sha256.Sum256([]byte(plaintext))
	return plaintext, keyID, hex.EncodeToString(sum[:])
}

func randomSecret() string {
	buffer := make([]byte, 32)
	_, err := rand.Read(buffer)
	must(err)
	return base64.RawURLEncoding.EncodeToString(buffer)
}

func generate(args []string) {
	flags := flag.NewFlagSet("gen", flag.ExitOnError)
	out := flags.String("out", "", "output folder")
	issuer := flags.String("issuer", "sandbox.compose", "token issuer")
	kid := flags.String("kid", "it-"+time.Now().UTC().Format("20060102-150405"), "signing key id")
	must(flags.Parse(args))
	if *out == "" {
		fail("--out is required")
	}
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	must(err)
	pkcs8, err := x509.MarshalPKCS8PrivateKey(privateKey)
	must(err)
	pkix, err := x509.MarshalPKIXPublicKey(publicKey)
	must(err)
	// signing key: PEM (PKCS#8) and the raw 32-byte seed in base64, so either reader form works
	write(filepath.Join(*out, "signing", "signing-key.pem"), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8}), 0o600)
	write(filepath.Join(*out, "signing", "signing-key.seed.b64"), []byte(base64.StdEncoding.EncodeToString(privateKey.Seed())+"\n"), 0o600)
	write(filepath.Join(*out, "signing", "kid"), []byte(*kid+"\n"), 0o644)
	// public key set: JSON (JWK fields plus the plain base64 key) and one PEM per key id
	publicSet := map[string]any{"keys": []map[string]string{{
		"kid": *kid, "kty": "OKP", "crv": "Ed25519", "alg": "EdDSA",
		"x": base64.RawURLEncoding.EncodeToString(publicKey), "publicKey": base64.StdEncoding.EncodeToString(publicKey),
	}}}
	publicJSON, _ := json.MarshalIndent(publicSet, "", "  ")
	write(filepath.Join(*out, "public", "public-keys.json"), append(publicJSON, '\n'), 0o644)
	write(filepath.Join(*out, "public", *kid+".pem"), pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pkix}), 0o644)

	// one key per audience (broker 2.0.0, `broker keygen -audiences` layout), all with the same key id: the signing key
	// signing/<audience>-signing-key.pem and the public set public/<audience>-public-keys.json; the single key above
	// stays for the runners' 1.0 file (RUNNER_AUTH_PUBLIC_KEYS_FILE) and the negative cases
	for _, audience := range []string{"data", "internal", "receipt", "transfer", "status"} {
		audiencePublic, audiencePrivate, err := ed25519.GenerateKey(rand.Reader)
		must(err)
		audiencePKCS8, err := x509.MarshalPKCS8PrivateKey(audiencePrivate)
		must(err)
		write(filepath.Join(*out, "signing", audience+"-signing-key.pem"), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: audiencePKCS8}), 0o600)
		audienceSet, _ := json.MarshalIndent(map[string]any{"keys": []map[string]string{{
			"kid": *kid, "kty": "OKP", "crv": "Ed25519", "alg": "EdDSA", "x": base64.RawURLEncoding.EncodeToString(audiencePublic),
		}}}, "", "  ")
		write(filepath.Join(*out, "public", audience+"-public-keys.json"), append(audienceSet, '\n'), 0o644)
	}

	type key struct{ name, plaintext, id, hash string }
	keys := map[string]key{}
	for _, name := range []string{"tenant-a", "tenant-a-readonly", "tenant-a-expired", "tenant-a-spare", "tenant-a-ranged", "tenant-b"} {
		plaintext, id, hash := apiKey()
		keys[name] = key{name, plaintext, id, hash}
		write(filepath.Join(*out, "keys", name+".key"), []byte(plaintext+"\n"), 0o600)
	}
	for _, tenant := range []string{"tenant-a", "tenant-b"} {
		write(filepath.Join(*out, "drive", tenant), []byte(randomSecret()+"\n"), 0o600)
	}
	all := "[sandboxes:create, sandboxes:read, sandboxes:release, sandboxes:connect, sandboxes:inspect]"
	tenantFile := fmt.Sprintf(`# Rendered by sbxtool gen for the compose test; plaintext keys live only in keys/*.key of this throwaway folder.
apiVersion: v1
issuer: %[1]s
pools:
  default: {service: runner, runtimeClass: runc}
tenants:
  - id: tenant-a
    keys:
      - {id: %[2]s, sha256: %[3]s, scopes: %[10]s, sourceRanges: [], expiresAt: null}
      - {id: %[4]s, sha256: %[5]s, scopes: [sandboxes:read], sourceRanges: [], expiresAt: null}
      - {id: %[6]s, sha256: %[7]s, scopes: %[10]s, sourceRanges: [], expiresAt: "2026-01-01T00:00:00Z"}
      - {id: %[11]s, sha256: %[12]s, scopes: %[10]s, sourceRanges: [], expiresAt: null}
      - {id: %[13]s, sha256: %[14]s, scopes: %[10]s, sourceRanges: [203.0.113.0/24], expiresAt: null}
    pools: [default]
    quota: {liveSandboxes: 2, createPerMinute: 60}
    limits: {maxLifetimeSeconds: 86400, maxIdleSeconds: 7200, maxExecSeconds: 1800}
    drive: {upstream: "http://drive-a:8080", hostId: host-a, credentialFile: /secrets/drive/tenant-a}
    network: {mode: none}
    audit: {commandText: hash}
  - id: tenant-b
    keys:
      - {id: %[8]s, sha256: %[9]s, scopes: %[10]s, sourceRanges: [], expiresAt: null}
    pools: [default]
    quota: {liveSandboxes: 1, createPerMinute: 60}
    limits: {maxLifetimeSeconds: 86400, maxIdleSeconds: 7200, maxExecSeconds: 1800}
    drive: {upstream: "http://drive-b:8080", hostId: host-b, credentialFile: /secrets/drive/tenant-b}
    network: {mode: none}
    audit: {commandText: hash}
`, *issuer,
		keys["tenant-a"].id, keys["tenant-a"].hash,
		keys["tenant-a-readonly"].id, keys["tenant-a-readonly"].hash,
		keys["tenant-a-expired"].id, keys["tenant-a-expired"].hash,
		keys["tenant-b"].id, keys["tenant-b"].hash, all,
		keys["tenant-a-spare"].id, keys["tenant-a-spare"].hash,
		keys["tenant-a-ranged"].id, keys["tenant-a-ranged"].hash)
	write(filepath.Join(*out, "tenants", "tenants.yaml"), []byte(tenantFile), 0o644)
	hosts := `{"hosts": [
  {"hostId": "host-a", "hostnames": ["drive-a"], "credentialFile": "/secrets/drive/tenant-a"},
  {"hostId": "host-b", "hostnames": ["drive-b"], "credentialFile": "/secrets/drive/tenant-b"}
]}
`
	write(filepath.Join(*out, "fakedrive", "hosts.json"), []byte(hosts), 0o644)
	ids := map[string]string{"kid": *kid, "issuer": *issuer}
	for name, k := range keys {
		ids[name] = k.id
	}
	idsJSON, _ := json.MarshalIndent(ids, "", "  ")
	write(filepath.Join(*out, "ids.json"), append(idsJSON, '\n'), 0o644)
	fmt.Println("generated in " + *out)
}

func mint(args []string) {
	flags := flag.NewFlagSet("mint", flag.ExitOnError)
	keyFile := flags.String("key", "", "PEM signing key")
	kid := flags.String("kid", "", "key id for the header")
	claims := flags.String("claims", "{}", "claims as JSON")
	alg := flags.String("alg", "EdDSA", "alg header value (the signature is always Ed25519)")
	must(flags.Parse(args))
	raw, err := os.ReadFile(*keyFile)
	must(err)
	block, _ := pem.Decode(raw)
	if block == nil {
		fail("no PEM block in " + *keyFile)
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	must(err)
	privateKey, ok := parsed.(ed25519.PrivateKey)
	if !ok {
		fail("not an Ed25519 key")
	}
	var claimSet map[string]any
	must(json.Unmarshal([]byte(*claims), &claimSet))
	header, _ := json.Marshal(map[string]string{"alg": *alg, "typ": "JWT", "kid": *kid})
	payload, _ := json.Marshal(claimSet)
	signingInput := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload)
	signature := ed25519.Sign(privateKey, []byte(signingInput))
	fmt.Println(signingInput + "." + base64.RawURLEncoding.EncodeToString(signature))
}

type headerList []string

func (h *headerList) String() string     { return strings.Join(*h, ", ") }
func (h *headerList) Set(v string) error { *h = append(*h, v); return nil }

func probe(args []string) {
	if len(args) < 2 {
		fail("usage: sbxtool probe METHOD URL [-H 'Name: value']... [--data TEXT]")
	}
	method, target := args[0], args[1]
	flags := flag.NewFlagSet("probe", flag.ExitOnError)
	var headers headerList
	flags.Var(&headers, "H", "header 'Name: value' (repeatable)")
	data := flags.String("data", "", "request body")
	proxy := flags.String("proxy", "", "send through this HTTP proxy in absolute form (as the runner does)")
	timeout := flags.Int("timeout", 30, "seconds")
	must(flags.Parse(args[2:]))
	var body io.Reader
	if *data != "" {
		body = strings.NewReader(*data)
	}
	request, err := http.NewRequest(method, target, body)
	must(err)
	for _, header := range headers {
		name, value, found := strings.Cut(header, ":")
		if !found {
			fail("bad header " + header)
		}
		if strings.EqualFold(strings.TrimSpace(name), "Host") {
			request.Host = strings.TrimSpace(value)
			continue
		}
		request.Header.Set(strings.TrimSpace(name), strings.TrimSpace(value))
	}
	transport := &http.Transport{}
	if *proxy != "" {
		proxyURL, err := http.NewRequest(http.MethodGet, *proxy, nil)
		must(err)
		transport.Proxy = http.ProxyURL(proxyURL.URL)
	}
	client := &http.Client{Timeout: time.Duration(*timeout) * time.Second, Transport: transport}
	response, err := client.Do(request)
	if err != nil {
		fmt.Println("000")
		fmt.Println(err.Error())
		return
	}
	defer response.Body.Close()
	answer, _ := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	fmt.Println(response.StatusCode)
	os.Stdout.Write(answer)
}

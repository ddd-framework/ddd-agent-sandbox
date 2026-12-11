// Command broker is the sandbox service's front: one binary, roles chosen by BROKER_ROLES / -roles:
//
//	api       control plane: keys, tenants, create / list / release, quotas, token minting
//	edge      data plane: checks the token, finds the pod, forwards without buffering
//	transfer  the runners' only way out: transfer token → the tenant's drive with the tenant's credential
//
// Version 1 runs api+edge in one process and transfer in another. No Kubernetes API, no database: runners are found
// through the DNS of the pool's headless Service and asked for their state.
//
//	broker                         serve (configuration from the environment, flags override)
//	broker keygen -kid K -out DIR  write signing-key.pem and public-keys.json for a new key id
//	broker apikey                  print a new API key and the sha256 line for the tenant file
//	broker version
package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// version is the package version this binary belongs to (-ldflags "-X main.version=X.Y.Z").
var version = "0.0.0-dev"

const apiVersion = "v1"

type Config struct {
	Roles          map[string]bool
	Listen         string
	TransferListen string
	MetricsListen  string
	// IngressListen: a second api+edge listener for the traffic of the ingress only ("" = none). Once set, only calls
	// on it may name the client by X-Forwarded-For / X-Forwarded-Proto; on Listen the peer's address counts
	IngressListen string
	TenantsFile   string
	// TenantsReloadInterval: how often the tenant file's content is compared (0 = never; SIGHUP still reloads)
	TenantsReloadInterval time.Duration
	SigningKeyFile        string
	SigningKeyID          string
	PublicKeysFile        string
	PublicURL             string
	TransferURL           string
	TrustedProxies        []*net.IPNet
	GatewayHeaders        []string
	GatewayIDHeader       string
	PollInterval          time.Duration
	LogFormat             string
	// TransferStreamsPerReplica: the transfer streams one replica carries at once (all tenants; 0 = the default)
	TransferStreamsPerReplica int
}

// Broker holds the state of every role of one process.
type Broker struct {
	config Config
	// tenants is the tenant file in force, swapped whole on a reload (reload.go); a call reads it once and keeps
	// that snapshot (its key, tenant, pools and drive credential belong together)
	tenants  atomic.Pointer[TenantFile]
	signer   *Signer
	verifier *Verifier
	table    *Table
	runners  *runnerClient
	limiter  *rateLimiter
	audit    *auditWriter
	metrics  *metrics
	logger   *slog.Logger
	now      func() time.Time

	edgeTransport     *http.Transport
	transferTransport *http.Transport

	// reloadMutex serialises reloads of the tenant file; tenantsDigest is the digest of the sources last read
	// (also of an invalid file: it is reported once per change, not on every check)
	reloadMutex   sync.Mutex
	tenantsDigest [32]byte

	// locks serialises creates of one (tenant, workspace key) and PATCH / token calls of one sandbox
	locks         *keyedLocks
	pendingMutex  sync.Mutex
	pending       map[string]int
	releasedMutex sync.Mutex
	released      map[string]releasedSandbox

	// streamIdle: the longest a body read or an answer write may make no progress (a stalled client is cut)
	streamIdle time.Duration

	// transfers: the transfer budgets of this replica (streams, bytes, lifetime, minimum rate; transfer.go)
	transfers *transferBudgets
}

// Stream and upstream bounds (review round 0.7): a body read or answer write without progress for streamIdleTimeout
// ends the call; the edge waits at most edgeHeaderTimeout for a runner's answer headers (restore and drive calls are
// the longest, PHP allows 180 s; an exec start or event long-poll holds at most 60 s).
const (
	streamIdleTimeout = 60 * time.Second
	edgeHeaderTimeout = 6 * time.Minute
)

type releasedSandbox struct {
	tenant string
	at     time.Time
}

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "keygen":
			os.Exit(runKeygen(os.Args[2:]))
		case "apikey":
			os.Exit(runAPIKey())
		case "version":
			fmt.Println(version)
			return
		}
	}
	config, err := readConfig(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "broker:", err)
		os.Exit(2)
	}
	if err := serve(config); err != nil {
		fmt.Fprintln(os.Stderr, "broker:", err)
		os.Exit(1)
	}
}

func envOr(name, fallback string) string {
	if value, ok := os.LookupEnv(name); ok {
		return value
	}
	return fallback
}

func readConfig(arguments []string) (Config, error) {
	flags := flag.NewFlagSet("broker", flag.ContinueOnError)
	roles := flags.String("roles", envOr("BROKER_ROLES", "api,edge"), "roles: api, edge, transfer (comma separated)")
	listen := flags.String("listen", envOr("BROKER_LISTEN", ":8080"), "address of api+edge (or of transfer when it is the only role)")
	transferListen := flags.String("transfer-listen", envOr("BROKER_TRANSFER_LISTEN", ""), "address of the transfer role beside other roles (default :8090)")
	metricsListen := flags.String("metrics-listen", envOr("BROKER_METRICS_LISTEN", ":9090"), "address of /metrics and /healthz (off: none)")
	ingressListen := flags.String("ingress-listen", envOr("BROKER_INGRESS_LISTEN", ""), "second api+edge address for the ingress only; its X-Forwarded-For counts, the main listener's never (default none)")
	tenants := flags.String("tenants", envOr("BROKER_TENANTS_FILE", "/etc/sandbox-broker/tenants.yaml"), "tenant file (YAML)")
	tenantsReload := flags.String("tenants-reload-interval", envOr("BROKER_TENANTS_RELOAD_INTERVAL", "3s"), "how often the tenant file is checked for a change (0 or off: only on SIGHUP)")
	signingKey := flags.String("signing-key", envOr("BROKER_SIGNING_KEY_FILE", ""), "Ed25519 private key, PEM PKCS#8 (api, edge)")
	signingKeyID := flags.String("signing-key-id", envOr("BROKER_SIGNING_KEY_ID", ""), "key id of the signing key")
	publicKeys := flags.String("public-keys", envOr("BROKER_PUBLIC_KEYS_FILE", ""), "public keys JSON (every key id that verifies)")
	publicURL := flags.String("public-url", envOr("BROKER_PUBLIC_URL", ""), "base URL clients use (the create answer's url); default from the request")
	transferURL := flags.String("transfer-url", envOr("BROKER_TRANSFER_URL", ""), "address of the transfer role the runners use (given at bind)")
	trustedProxies := flags.String("trusted-proxies", envOr("BROKER_TRUSTED_PROXIES", ""), "CIDRs whose X-Forwarded-For is trusted (the ingress)")
	gatewayHeaders := flags.String("gateway-headers", envOr("BROKER_GATEWAY_HEADERS", "X-Gateway-Token"), "headers of a gateway in front, removed before forwarding")
	gatewayIDHeader := flags.String("gateway-id-header", envOr("BROKER_GATEWAY_ID_HEADER", ""), "header with a gateway's token id, written to the audit line")
	pollInterval := flags.Duration("poll-interval", 2*time.Second, "interval of the runner polls")
	logFormat := flags.String("log-format", envOr("BROKER_LOG_FORMAT", "json"), "json or text (operational log on stderr)")
	transferStreams := flags.String("transfer-streams-per-replica", envOr("BROKER_TRANSFER_STREAMS_PER_REPLICA", strconv.Itoa(defaultTransferStreamsPerReplica)),
		"transfer streams one replica carries at once, all tenants together")
	if value := os.Getenv("BROKER_POLL_INTERVAL"); value != "" {
		parsed, err := time.ParseDuration(value)
		if err != nil {
			return Config{}, fmt.Errorf("BROKER_POLL_INTERVAL: %w", err)
		}
		*pollInterval = parsed
	}
	if err := flags.Parse(arguments); err != nil {
		return Config{}, err
	}
	config := Config{Roles: map[string]bool{}, Listen: *listen, TransferListen: *transferListen, MetricsListen: *metricsListen,
		IngressListen: strings.TrimSpace(*ingressListen), TenantsFile: *tenants, SigningKeyFile: *signingKey, SigningKeyID: *signingKeyID, PublicKeysFile: *publicKeys,
		PublicURL: strings.TrimRight(*publicURL, "/"), TransferURL: strings.TrimRight(*transferURL, "/"),
		GatewayIDHeader: *gatewayIDHeader, PollInterval: *pollInterval, LogFormat: *logFormat}
	streamsPerReplica, err := strconv.Atoi(strings.TrimSpace(*transferStreams))
	if err != nil || streamsPerReplica < 1 || streamsPerReplica > 100000 {
		return Config{}, fmt.Errorf("BROKER_TRANSFER_STREAMS_PER_REPLICA must be a number 1-100000")
	}
	config.TransferStreamsPerReplica = streamsPerReplica
	for _, role := range strings.Split(*roles, ",") {
		role = strings.TrimSpace(role)
		if role != "api" && role != "edge" && role != "transfer" {
			return Config{}, fmt.Errorf("unknown role %q (api, edge, transfer)", role)
		}
		config.Roles[role] = true
	}
	if config.TransferListen == "" {
		config.TransferListen = ":8090"
		if len(config.Roles) == 1 && config.Roles["transfer"] {
			config.TransferListen = config.Listen
		}
	}
	for _, cidr := range splitList(*trustedProxies) {
		_, network, err := net.ParseCIDR(cidr)
		if err != nil {
			return Config{}, fmt.Errorf("trusted proxies: %q is not a CIDR", cidr)
		}
		config.TrustedProxies = append(config.TrustedProxies, network)
	}
	config.GatewayHeaders = splitList(*gatewayHeaders)
	if value := strings.TrimSpace(*tenantsReload); value != "off" && value != "0" && value != "" {
		parsed, err := time.ParseDuration(value)
		if err != nil || parsed < 0 {
			return Config{}, fmt.Errorf("BROKER_TENANTS_RELOAD_INTERVAL: %q is no duration (e.g. 3s; 0 or off: only on SIGHUP)", value)
		}
		if parsed > 0 && parsed < 500*time.Millisecond {
			return Config{}, fmt.Errorf("BROKER_TENANTS_RELOAD_INTERVAL must be at least 500ms (or 0 / off)")
		}
		config.TenantsReloadInterval = parsed
	}
	if config.IngressListen != "" {
		if !config.Roles["api"] && !config.Roles["edge"] {
			return Config{}, fmt.Errorf("BROKER_INGRESS_LISTEN serves api and edge: it needs one of these roles")
		}
		if config.IngressListen == config.Listen || config.IngressListen == config.TransferListen || config.IngressListen == config.MetricsListen {
			return Config{}, fmt.Errorf("BROKER_INGRESS_LISTEN must be an address of its own")
		}
	}
	if config.PollInterval < 200*time.Millisecond {
		return Config{}, fmt.Errorf("poll interval must be at least 200ms")
	}
	if (config.Roles["api"] || config.Roles["edge"]) && (config.SigningKeyFile == "" || config.SigningKeyID == "") {
		return Config{}, fmt.Errorf("roles api and edge need BROKER_SIGNING_KEY_FILE and BROKER_SIGNING_KEY_ID (internal tokens for the runners)")
	}
	if config.Roles["transfer"] && config.PublicKeysFile == "" && config.SigningKeyFile == "" {
		return Config{}, fmt.Errorf("role transfer needs BROKER_PUBLIC_KEYS_FILE")
	}
	return config, nil
}

func splitList(value string) []string {
	var items []string
	for _, item := range strings.Split(value, ",") {
		if item = strings.TrimSpace(item); item != "" {
			items = append(items, item)
		}
	}
	return items
}

// loadKeys answers the signer (nil without a signing key) and the verifier: every key id of the public-keys file
// plus the signing key's own public key.
func loadKeys(config Config, issuer string) (*Signer, *Verifier, error) {
	keys := map[string]ed25519.PublicKey{}
	if config.PublicKeysFile != "" {
		loaded, err := loadPublicKeys(config.PublicKeysFile)
		if err != nil {
			return nil, nil, err
		}
		keys = loaded
	}
	var signer *Signer
	if config.SigningKeyFile != "" {
		privateKey, err := loadSigningKey(config.SigningKeyFile)
		if err != nil {
			return nil, nil, err
		}
		if config.SigningKeyID == "" {
			return nil, nil, fmt.Errorf("BROKER_SIGNING_KEY_ID is required with a signing key")
		}
		signer = newSigner(config.SigningKeyID, privateKey, issuer)
		if known, ok := keys[config.SigningKeyID]; ok && !known.Equal(signer.publicKey()) {
			return nil, nil, fmt.Errorf("public keys: kid %s does not belong to the signing key", config.SigningKeyID)
		}
		keys[config.SigningKeyID] = signer.publicKey()
	}
	if len(keys) == 0 {
		return nil, nil, fmt.Errorf("no public key to verify tokens with")
	}
	return signer, newVerifier(issuer, keys), nil
}

func newLogger(format string) *slog.Logger {
	if format == "text" {
		return slog.New(slog.NewTextHandler(os.Stderr, nil))
	}
	return slog.New(slog.NewJSONHandler(os.Stderr, nil))
}

// newBroker wires the state of every role; tests build it with fakes.
func newBroker(config Config, tenants *TenantFile, signer *Signer, verifier *Verifier, discoverer Discoverer, auditOutput io.Writer, logger *slog.Logger) *Broker {
	broker := &Broker{config: config, signer: signer, verifier: verifier, limiter: newRateLimiter(),
		audit: newAuditWriter(auditOutput), metrics: newMetrics(), logger: logger, now: time.Now,
		pending: map[string]int{}, released: map[string]releasedSandbox{},
		locks: newKeyedLocks(), streamIdle: streamIdleTimeout, transfers: newTransferBudgets()}
	broker.tenants.Store(tenants)
	broker.edgeTransport = &http.Transport{
		DialContext:           (&net.Dialer{Timeout: 3 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		MaxIdleConnsPerHost:   32,
		IdleConnTimeout:       90 * time.Second,
		ResponseHeaderTimeout: edgeHeaderTimeout,
		DisableCompression:    true,
	}
	broker.transferTransport = &http.Transport{
		Proxy:                 nil,
		DialContext:           (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		MaxIdleConnsPerHost:   32,
		IdleConnTimeout:       90 * time.Second,
		ResponseHeaderTimeout: 300 * time.Second,
		DisableCompression:    true,
	}
	if signer != nil {
		broker.runners = newRunnerClient(signer)
		// the pools of the tenant file in force: a reload's pools count from the next poll
		broker.table = newTable(discoverer, broker.runners, func() map[string]*PoolConfig { return broker.tenantFile().Pools })
	}
	return broker
}

func serve(config Config) error {
	logger := newLogger(config.LogFormat)
	content, err := os.ReadFile(config.TenantsFile)
	if err != nil {
		return fmt.Errorf("tenant file: %w", err)
	}
	tenants, err := parseTenantFile(content)
	if err != nil {
		return err
	}
	signer, verifier, err := loadKeys(config, tenants.Issuer)
	if err != nil {
		return err
	}
	broker := newBroker(config, tenants, signer, verifier, &dnsDiscoverer{resolver: net.DefaultResolver}, os.Stdout, logger)
	if config.Roles["transfer"] {
		if err := broker.loadCredentials(); err != nil {
			return err
		}
		broker.checkTransferCapacity(broker.tenantFile())
	}
	broker.tenantsDigest = broker.sourceDigest(content, tenants)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	// every role reads the tenant file: reload it on a change of its content and at once on SIGHUP
	broker.watchTenants(ctx, config.TenantsReloadInterval)
	var servers []*http.Server
	if config.Roles["api"] || config.Roles["edge"] {
		go broker.table.run(ctx, config.PollInterval)
		go broker.sweepReleased(ctx)
		public := broker.publicHandler()
		servers = append(servers, newServer(config.Listen, public))
		if config.IngressListen != "" {
			servers = append(servers, newServer(config.IngressListen, viaIngress(public)))
		}
	}
	if config.Roles["transfer"] {
		servers = append(servers, newServer(config.TransferListen, broker.transferHandler()))
	}
	if config.MetricsListen != "" && config.MetricsListen != "off" {
		mux := http.NewServeMux()
		mux.HandleFunc("GET /metrics", broker.serveMetrics)
		mux.HandleFunc("GET /healthz", broker.serveHealth)
		servers = append(servers, newServer(config.MetricsListen, mux))
	}
	roles := make([]string, 0, len(config.Roles))
	for role := range config.Roles {
		roles = append(roles, role)
	}
	sort.Strings(roles)
	errorsChannel := make(chan error, len(servers))
	for _, server := range servers {
		go func(server *http.Server) {
			logger.Info("listening", "address", server.Addr, "roles", strings.Join(roles, ","), "version", version)
			if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errorsChannel <- err
			}
		}(server)
	}
	select {
	case <-ctx.Done():
	case err := <-errorsChannel:
		return err
	}
	logger.Info("shutting down")
	// event streams hold at most 60 s; let them end
	shutdownContext, cancel := context.WithTimeout(context.Background(), 70*time.Second)
	defer cancel()
	for _, server := range servers {
		server.Shutdown(shutdownContext)
	}
	return nil
}

func newServer(address string, handler http.Handler) *http.Server {
	// no ReadTimeout / WriteTimeout: event streams and file transfers are long; withAudit cuts a body read or an
	// answer write that makes no progress for streamIdleTimeout instead (renewed on every read and write)
	return &http.Server{Addr: address, Handler: handler, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second,
		MaxHeaderBytes: 64 << 10}
}

// tenantFile answers the tenant file in force.
func (broker *Broker) tenantFile() *TenantFile {
	return broker.tenants.Load()
}

// loadCredentials reads the drive credentials of the tenant file in force (at start, before any call).
func (broker *Broker) loadCredentials() error {
	return loadCredentialsInto(broker.tenantFile())
}

// loadCredentialsInto reads the drive credential of every tenant with a drive into the file (transfer role).
func loadCredentialsInto(file *TenantFile) error {
	credentials := map[string]string{}
	for _, tenant := range file.Tenants {
		if tenant.Drive == nil {
			continue
		}
		credential, err := readCredential(tenant.Drive.CredentialFile)
		if err != nil {
			return fmt.Errorf("tenant %s: drive credential: %w", tenant.ID, err)
		}
		credentials[tenant.ID] = credential
	}
	file.credentials = credentials
	return nil
}

// sweepReleased forgets released ids after 24 h.
func (broker *Broker) sweepReleased(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			broker.releasedMutex.Lock()
			for id, entry := range broker.released {
				if time.Since(entry.at) > 24*time.Hour {
					delete(broker.released, id)
				}
			}
			broker.releasedMutex.Unlock()
		}
	}
}

// newSandboxID: sbx_ + 26 characters [a-z2-7].
func newSandboxID() string {
	buffer := make([]byte, 16)
	if _, err := rand.Read(buffer); err != nil {
		panic(err)
	}
	return "sbx_" + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(buffer))
}

func runKeygen(arguments []string) int {
	flags := flag.NewFlagSet("keygen", flag.ContinueOnError)
	keyID := flags.String("kid", "", "key id of the new key")
	output := flags.String("out", ".", "directory for signing-key.pem and public-keys.json")
	merge := flags.String("merge", "", "an existing public-keys.json whose keys stay in the new file (rotation)")
	if err := flags.Parse(arguments); err != nil {
		return 2
	}
	if !regexpKeyID(*keyID) {
		fmt.Fprintln(os.Stderr, "keygen: -kid must match [A-Za-z0-9._-]{1,64}")
		return 2
	}
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		fmt.Fprintln(os.Stderr, "keygen:", err)
		return 1
	}
	keys := map[string]ed25519.PublicKey{}
	if *merge != "" {
		loaded, err := loadPublicKeys(*merge)
		if err != nil {
			fmt.Fprintln(os.Stderr, "keygen:", err)
			return 1
		}
		keys = loaded
	}
	keys[*keyID] = publicKey
	if err := os.WriteFile(filepath.Join(*output, "signing-key.pem"), encodePrivateKeyPEM(privateKey), 0o600); err != nil {
		fmt.Fprintln(os.Stderr, "keygen:", err)
		return 1
	}
	if err := os.WriteFile(filepath.Join(*output, "public-keys.json"), encodePublicKeys(keys), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "keygen:", err)
		return 1
	}
	fmt.Printf("wrote %s and %s (kid %s)\n", filepath.Join(*output, "signing-key.pem"), filepath.Join(*output, "public-keys.json"), *keyID)
	return 0
}

func regexpKeyID(value string) bool {
	if value == "" || len(value) > 64 {
		return false
	}
	for _, character := range value {
		if !(character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' || character >= '0' && character <= '9' ||
			character == '.' || character == '_' || character == '-') {
			return false
		}
	}
	return true
}

// runAPIKey prints a new key (for the application's secret store) and its tenant-file line.
func runAPIKey() int {
	alphabet := "abcdefghijklmnopqrstuvwxyz0123456789"
	idBytes := make([]byte, 12)
	if _, err := rand.Read(idBytes); err != nil {
		return 1
	}
	for index := range idBytes {
		idBytes[index] = alphabet[int(idBytes[index])%len(alphabet)]
	}
	key := "sbk_" + string(idBytes) + "_" + randomToken(32)
	hash := sha256.Sum256([]byte(key))
	fmt.Printf("key:    %s\nline:   {id: %s, sha256: %s, scopes: [sandboxes:create, sandboxes:read, sandboxes:release, sandboxes:connect]}\n",
		key, string(idBytes), hex.EncodeToString(hash[:]))
	return 0
}

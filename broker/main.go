// Command broker is the sandbox service's front: one binary, roles chosen by BROKER_ROLES / -roles:
//
//	api       control plane: keys, tenants, create / list / release, quotas, token minting, the binding ledger
//	edge      data plane: checks the token, finds the pod, forwards without buffering (runs in the api process)
//	transfer  the runners' only way out: transfer token → the tenant's drive with the tenant's credential
//
// api+edge run in one process, transfer in another (it reads the api's bindings feed). Runners are found through the
// DNS of the pool's headless Service and asked for their signed state; the binding ledger (BROKER_LEDGER: configmap or
// file) records which runner holds which sandbox.
//
//	broker                                     serve (configuration from the environment, flags override)
//	broker keygen -audiences -kid K -out DIR   one key pair per audience: <audience>-signing-key.pem, -public-keys.json
//	broker keygen -kid K -out DIR              one key pair: signing-key.pem and public-keys.json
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
	// AudienceKeys: the key files per audience (keys.go); LegacySigningKeyFile and LegacyPublicKeysFile are the single
	// key of 1.0 (no longer read; named in the start refusal)
	AudienceKeys         map[string]AudienceKeyConfig
	LegacySigningKeyFile string
	LegacyPublicKeysFile string
	// Ledger: configmap or file (required for the api role); LedgerDir (file), LedgerNamespace and
	// LedgerServiceAccountDir (configmap), LedgerKubernetesURL (configmap, default from KUBERNETES_SERVICE_HOST/PORT)
	Ledger                  string
	LedgerDir               string
	LedgerNamespace         string
	LedgerServiceAccountDir string
	LedgerKubernetesURL     string
	// APIURL: the api the transfer role reads its bindings feed from (transfer without api)
	APIURL          string
	PublicURL       string
	TransferURL     string
	TrustedProxies  []*net.IPNet
	GatewayHeaders  []string
	GatewayIDHeader string
	PollInterval    time.Duration
	LogFormat       string
	// TransferStreamsPerReplica: the transfer streams one replica carries at once (all tenants; 0 = the default)
	TransferStreamsPerReplica int
	// TenantSecretsRoot: when set, every tenant's drive.credentialFile must lie in <root>/<tenant id>/ and that
	// directory's tenant-id file must name the tenant (transfer role; "" = no check)
	TenantSecretsRoot string
}

// Broker holds the state of every role of one process.
type Broker struct {
	config Config
	// tenants is the tenant file in force, swapped whole on a reload (reload.go); a call reads it once and keeps
	// that snapshot (its key, tenant, pools and drive credential belong together)
	tenants atomic.Pointer[TenantFile]
	keys    *KeyRing
	table   *Table
	ledger  *Ledger
	runners *runnerClient
	// feed: the transfer role's view of the api's bindings (transfer without api)
	feed    *routingFeed
	limiter *rateLimiter
	audit   *auditWriter
	metrics *metrics
	logger  *slog.Logger
	now     func() time.Time

	edgeTransport     *http.Transport
	transferTransport *http.Transport

	// reloadMutex serialises reloads of the tenant file; tenantsDigest is the digest of the sources last read
	// (also of an invalid file: it is reported once per change, not on every check); rejectedTenantFile is the last
	// refused file when it parsed, whose dependencies the digest covers until a file is accepted
	reloadMutex        sync.Mutex
	tenantsDigest      [32]byte
	rejectedTenantFile *TenantFile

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
	// coalescer and expiryWindow: expiry-only PATCHes of one sandbox share one ledger write per window
	coalescer    *expiryCoalescer
	expiryWindow time.Duration
	// actions of the polls (bindings.go), each running at most once at a time
	actionsMutex   sync.Mutex
	actionsRunning map[string]bool
	actionsPending atomic.Int64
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
	ledger := flags.String("ledger", envOr("BROKER_LEDGER", ""), "binding ledger of the api: configmap or file (required with role api)")
	ledgerDir := flags.String("ledger-dir", envOr("BROKER_LEDGER_DIR", ""), "directory of the file ledger")
	ledgerNamespace := flags.String("ledger-namespace", envOr("BROKER_LEDGER_NAMESPACE", ""), "state namespace of the configmap ledger")
	ledgerServiceAccount := flags.String("ledger-serviceaccount-dir", envOr("BROKER_LEDGER_SERVICEACCOUNT_DIR", DefaultServiceAccountDir), "token, ca.crt of the configmap ledger")
	ledgerKubernetesURL := flags.String("ledger-kubernetes-url", envOr("BROKER_LEDGER_KUBERNETES_URL", ""), "Kubernetes API of the configmap ledger (default from KUBERNETES_SERVICE_HOST/PORT)")
	apiURL := flags.String("api-url", envOr("BROKER_API_URL", ""), "the api the transfer role reads its bindings feed from (transfer without api)")
	publicURL := flags.String("public-url", envOr("BROKER_PUBLIC_URL", ""), "base URL clients use (the create answer's url); default from the request")
	transferURL := flags.String("transfer-url", envOr("BROKER_TRANSFER_URL", ""), "address of the transfer role the runners use (given at bind)")
	trustedProxies := flags.String("trusted-proxies", envOr("BROKER_TRUSTED_PROXIES", ""), "CIDRs whose X-Forwarded-For is trusted (the ingress)")
	gatewayHeaders := flags.String("gateway-headers", envOr("BROKER_GATEWAY_HEADERS", "X-Gateway-Token"), "headers of a gateway in front, removed before forwarding")
	gatewayIDHeader := flags.String("gateway-id-header", envOr("BROKER_GATEWAY_ID_HEADER", ""), "header with a gateway's token id, written to the audit line")
	pollInterval := flags.Duration("poll-interval", 2*time.Second, "interval of the runner polls")
	logFormat := flags.String("log-format", envOr("BROKER_LOG_FORMAT", "json"), "json or text (operational log on stderr)")
	tenantSecretsRoot := flags.String("tenant-secrets-root", envOr("BROKER_TENANT_SECRETS_ROOT", ""),
		"directory of the tenants' secret directories: each drive.credentialFile must lie in <root>/<tenant id>/ (default: no check)")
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
		IngressListen: strings.TrimSpace(*ingressListen), TenantsFile: *tenants, TenantSecretsRoot: strings.TrimSpace(*tenantSecretsRoot),
		LegacySigningKeyFile: os.Getenv("BROKER_SIGNING_KEY_FILE"), LegacyPublicKeysFile: os.Getenv("BROKER_PUBLIC_KEYS_FILE"),
		AudienceKeys: map[string]AudienceKeyConfig{}, Ledger: strings.TrimSpace(*ledger), LedgerDir: *ledgerDir,
		LedgerNamespace: *ledgerNamespace, LedgerServiceAccountDir: *ledgerServiceAccount, LedgerKubernetesURL: *ledgerKubernetesURL,
		APIURL:    strings.TrimRight(*apiURL, "/"),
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
	if config.TenantSecretsRoot != "" {
		// absolute once, when it is read: the containment check compares it with the resolved credential paths, which
		// are absolute (a relative root would refuse every tenant)
		absoluteRoot, err := filepath.Abs(config.TenantSecretsRoot)
		if err != nil {
			return Config{}, fmt.Errorf("BROKER_TENANT_SECRETS_ROOT: %w", err)
		}
		config.TenantSecretsRoot = absoluteRoot
	}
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
	for _, audience := range allAudiences {
		name := audienceEnvName[audience]
		config.AudienceKeys[audience] = AudienceKeyConfig{SigningKeyFile: os.Getenv("BROKER_" + name + "_SIGNING_KEY_FILE"),
			SigningKeyID: os.Getenv("BROKER_" + name + "_SIGNING_KEY_ID"), PublicKeysFile: os.Getenv("BROKER_" + name + "_PUBLIC_KEYS_FILE")}
	}
	if config.Roles["edge"] && !config.Roles["api"] {
		return Config{}, fmt.Errorf("role edge runs in the api process in this release (BROKER_ROLES=api,edge): it reads the binding ledger in memory")
	}
	if config.Roles["api"] {
		switch config.Ledger {
		case "configmap":
			if config.LedgerNamespace == "" {
				return Config{}, fmt.Errorf("BROKER_LEDGER=configmap needs BROKER_LEDGER_NAMESPACE (the state namespace of the ledger)")
			}
		case "file":
			if config.LedgerDir == "" {
				return Config{}, fmt.Errorf("BROKER_LEDGER=file needs BROKER_LEDGER_DIR")
			}
		case "":
			return Config{}, fmt.Errorf("role api needs BROKER_LEDGER (configmap: ConfigMaps in BROKER_LEDGER_NAMESPACE; file: a directory BROKER_LEDGER_DIR): the binding ledger is written before every bind, PATCH and release")
		default:
			return Config{}, fmt.Errorf("BROKER_LEDGER is configmap or file, not %q", config.Ledger)
		}
	}
	if config.Roles["transfer"] && !config.Roles["api"] && config.APIURL == "" {
		return Config{}, fmt.Errorf("role transfer without api needs BROKER_API_URL (it reads the api's bindings feed)")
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

func newLogger(format string) *slog.Logger {
	if format == "text" {
		return slog.New(slog.NewTextHandler(os.Stderr, nil))
	}
	return slog.New(slog.NewJSONHandler(os.Stderr, nil))
}

// newBroker wires the state of every role; tests build it with fakes. store: the ledger's store (api role).
func newBroker(config Config, tenants *TenantFile, keys *KeyRing, store LedgerStore, discoverer Discoverer, auditOutput io.Writer, logger *slog.Logger) *Broker {
	broker := &Broker{config: config, keys: keys, limiter: newRateLimiter(),
		audit: newAuditWriter(auditOutput), metrics: newMetrics(), logger: logger, now: time.Now,
		pending: map[string]int{}, released: map[string]releasedSandbox{},
		locks: newKeyedLocks(), streamIdle: streamIdleTimeout, transfers: newTransferBudgets(), coalescer: newExpiryCoalescer(),
		expiryWindow: DefaultExpiryCoalesceWindow, actionsRunning: map[string]bool{}}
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
	if config.Roles["api"] && store != nil {
		broker.ledger = newLedger(store, broker.metrics, logger, func(tenant string) int64 {
			if found := broker.tenantFile().tenantsByID[tenant]; found != nil {
				return found.Limits.LedgerWriteBytesPerMinute
			}
			return DefaultLedgerWriteBytesPerMinute
		})
		broker.runners = newRunnerClient(keys)
		// the pools of the tenant file in force: a reload's pools count from the next poll
		broker.table = newTable(discoverer, broker.runners, func() map[string]*PoolConfig { return broker.tenantFile().Pools },
			broker.ledger, broker.verifyReceipt, logger)
		broker.table.reconcile = broker.runActions
	}
	if config.Roles["transfer"] && broker.table == nil {
		broker.feed = newRoutingFeed(config.APIURL, keys, logger, broker.metrics)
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
	keys, err := loadKeyRing(config, tenants.Issuer)
	if err != nil {
		return err
	}
	if config.LegacySigningKeyFile != "" || config.LegacyPublicKeysFile != "" {
		logger.Warn("BROKER_SIGNING_KEY_FILE and BROKER_PUBLIC_KEYS_FILE are no longer read; the keys per audience are in force")
	}
	var store LedgerStore
	if config.Roles["api"] {
		switch config.Ledger {
		case "file":
			store, err = newFileLedgerStore(config.LedgerDir)
		case "configmap":
			store, err = newConfigMapLedgerStore(config.LedgerKubernetesURL, config.LedgerNamespace, config.LedgerServiceAccountDir)
		}
		if err != nil {
			return err
		}
	}
	broker := newBroker(config, tenants, keys, store, &dnsDiscoverer{resolver: net.DefaultResolver}, os.Stdout, logger)
	if err := broker.startTenantFile(content, broker.loadCredentials); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	// every role reads the tenant file: reload it on a change of its content and at once on SIGHUP
	broker.watchTenants(ctx, config.TenantsReloadInterval)
	var servers []*http.Server
	if broker.ledger != nil {
		// creates, PATCHes and releases answer 503 until every shard is loaded
		go broker.ledger.run(ctx)
	}
	if broker.feed != nil {
		go broker.feed.run(ctx)
	}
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

// startTenantFile takes the reload digest of the tenant file in force, then (transfer role) reads its drive credentials
// with loadCredentials and checks the transfer capacity. The digest comes first, as in the reload path: a credential or
// tenant-id file rotated while the credentials are read differs from the digest, so the next tick reloads it.
func (broker *Broker) startTenantFile(content []byte, loadCredentials func() error) error {
	broker.tenantsDigest = broker.sourceDigest(content, broker.tenantFile())
	if broker.config.Roles["transfer"] {
		if err := loadCredentials(); err != nil {
			return err
		}
		broker.checkTransferCapacity(broker.tenantFile())
	}
	return nil
}

// loadCredentials reads the drive credentials of the tenant file in force (at start, before any call).
func (broker *Broker) loadCredentials() error {
	return loadCredentialsInto(broker.tenantFile(), broker.config.TenantSecretsRoot)
}

// loadCredentialsInto reads the drive credential of every tenant with a drive into the file (transfer role). Each
// tenant's credential is its own: on a multi-tenant drive service a credential of kind TRANSFER of that tenant, which
// the drive accepts only on the working-copy routes. Two tenants with the same credential are refused (the drive
// would serve both as one tenant); with secretsRoot set, the file must lie in <secretsRoot>/<tenant id>/ and that
// directory's tenant-id file must name the tenant, so an entry copied from another tenant cannot name its secret.
// Without secretsRoot, uniqueness does not prove ownership: two tenants whose credential paths were swapped both pass.
func loadCredentialsInto(file *TenantFile, secretsRoot string) error {
	credentials := map[string]string{}
	tenantsByCredentialHash := map[[32]byte]string{}
	for _, tenant := range file.Tenants {
		if tenant.Drive == nil {
			continue
		}
		var credential string
		var err error
		if secretsRoot != "" {
			credential, err = readTenantSecretCredential(secretsRoot, tenant.ID, tenant.Drive.CredentialFile)
			if err != nil {
				return fmt.Errorf("tenant %s: drive.credentialFile: %w", tenant.ID, err)
			}
		} else {
			credential, err = readCredential(tenant.Drive.CredentialFile)
			if err != nil {
				return fmt.Errorf("tenant %s: drive credential: %w", tenant.ID, err)
			}
		}
		credentialHash := sha256.Sum256([]byte(credential))
		if otherTenantID, taken := tenantsByCredentialHash[credentialHash]; taken {
			return fmt.Errorf("tenants %s and %s name the same drive credential: each tenant needs a TRANSFER credential of its own on the drive",
				otherTenantID, tenant.ID)
		}
		tenantsByCredentialHash[credentialHash] = tenant.ID
		credentials[tenant.ID] = credential
	}
	file.credentials = credentials
	return nil
}

// tenantIDMarkerFile: the file in a tenant's secret directory that names the tenant (written with its secrets).
const tenantIDMarkerFile = "tenant-id"

// maximumCredentialFileBytes bounds the read of a credential file and of a tenant-id file.
const maximumCredentialFileBytes = 64 << 10

// readTenantSecretCredential reads a tenant's drive credential from <secretsRoot>/<tenantID>/. It refuses a path outside
// that directory (symbolic links resolved, as a Kubernetes secret volume's ..data link stays inside it) and a directory
// whose tenant-id file does not name the tenant. The tenant-id file and the credential are read through ONE handle of
// the tenant directory (os.Root: every step below it is opened relative to that handle, a link leading out of it is
// refused), so a link or directory swapped after the path check can neither lead to another tenant's secret nor
// separate the marker that was checked from the credential that is read.
func readTenantSecretCredential(secretsRoot, tenantID, path string) (string, error) {
	checked, err := checkTenantSecretPath(secretsRoot, tenantID, path)
	if err != nil {
		return "", err
	}
	return checked.readCredential()
}

// checkedTenantSecretPath is a credential path found inside a tenant's secret directory, not read yet.
type checkedTenantSecretPath struct {
	tenantID string
	// path as the tenant file names it; directoryPath <root>/<tenant id> as configured (both for messages)
	path, directoryPath string
	// directory: the tenant directory with its links resolved; relative: the credential's path below it
	directory, relative string
}

// checkTenantSecretPath resolves the tenant directory and the credential path (symbolic links followed) and answers the
// credential's place below the directory; a path outside it is refused.
func checkTenantSecretPath(secretsRoot, tenantID, path string) (checkedTenantSecretPath, error) {
	tenantDirectoryPath := filepath.Join(secretsRoot, tenantID)
	tenantDirectory, err := filepath.EvalSymlinks(tenantDirectoryPath)
	if err != nil {
		return checkedTenantSecretPath{}, fmt.Errorf("the secret directory of the tenant (%s) is not readable: %w", tenantDirectoryPath, err)
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return checkedTenantSecretPath{}, fmt.Errorf("%s is not readable: %w", path, err)
	}
	relative, err := filepath.Rel(tenantDirectory, resolved)
	if err != nil || relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) || filepath.IsAbs(relative) {
		return checkedTenantSecretPath{}, fmt.Errorf("%s is not in the secret directory of the tenant (%s)", path, tenantDirectoryPath)
	}
	return checkedTenantSecretPath{tenantID: tenantID, path: path, directoryPath: tenantDirectoryPath, directory: tenantDirectory,
		relative: relative}, nil
}

// readCredential reads the tenant-id file and the credential of a checked path through one handle of the tenant
// directory; what changed on disk since the check cannot lead out of it.
func (checked checkedTenantSecretPath) readCredential() (string, error) {
	root, err := os.OpenRoot(checked.directory)
	if err != nil {
		return "", fmt.Errorf("the secret directory of the tenant (%s) is not readable: %w", checked.directoryPath, err)
	}
	defer root.Close()
	marker, err := readRootRegularFile(root, tenantIDMarkerFile)
	if err != nil {
		return "", fmt.Errorf("the secret directory of the tenant has no readable %s file: %w", tenantIDMarkerFile, err)
	}
	if strings.TrimSpace(string(marker)) != checked.tenantID {
		return "", fmt.Errorf("the %s file of the secret directory names another tenant", tenantIDMarkerFile)
	}
	content, err := readRootRegularFile(root, checked.relative)
	if err != nil {
		return "", fmt.Errorf("%s is not readable inside the secret directory of the tenant (%s): %w", checked.path, checked.directoryPath, err)
	}
	return credentialFromContent(checked.path, content)
}

// readRootRegularFile reads a regular file below the root handle (at most maximumCredentialFileBytes); the type is
// checked on the opened descriptor, the one that is read.
func readRootRegularFile(root *os.Root, name string) ([]byte, error) {
	opened, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer opened.Close()
	info, err := opened.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", name)
	}
	content, err := io.ReadAll(io.LimitReader(opened, maximumCredentialFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(content) > maximumCredentialFileBytes {
		return nil, fmt.Errorf("%s is larger than %d bytes", name, maximumCredentialFileBytes)
	}
	return content, nil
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
	flags, keyID, output, merge, audiences := keygenFlags()
	if err := flags.Parse(arguments); err != nil {
		return 2
	}
	if !regexpKeyID(*keyID) {
		fmt.Fprintln(os.Stderr, "keygen: -kid must match [A-Za-z0-9._-]{1,64}")
		return 2
	}
	if *audiences {
		return runKeygenAudiences(*keyID, *output, *merge)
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

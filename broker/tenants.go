package main

// The tenant file: pools, tenants, their API keys (sha256 only), quotas, ceilings, drive upstream and
// audit detail. One file per deployment, read at start and again when its content changes (reload.go). Key hashes are
// not secrets; plaintext keys never appear.

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Scopes of an API key.
const (
	ScopeCreate  = "sandboxes:create"
	ScopeRead    = "sandboxes:read"
	ScopeRelease = "sandboxes:release"
	ScopeConnect = "sandboxes:connect"
	ScopeInspect = "sandboxes:inspect"
)

var knownScopes = map[string]bool{ScopeCreate: true, ScopeRead: true, ScopeRelease: true, ScopeConnect: true, ScopeInspect: true}

// Defaults of a tenant where the tenant file names none.
const (
	DefaultLiveSandboxes      = 4
	DefaultCreatePerMinute    = 60
	DefaultControlPerMinute   = 600
	DefaultDataPerMinute      = 1200
	DefaultMaxLifetimeSeconds = 86400
	DefaultMaxIdleSeconds     = 7200
	DefaultMaxExecSeconds     = 1800
	DefaultMaxTokenTTLSeconds = 86400
	DefaultInternalPort       = 8081
	DefaultDataPort           = 8080

	// transfer budgets (transfer.go): concurrent streams, bytes per minute in both directions, the bounded lifetime of
	// one stream
	// DefaultTransferStreamsPerSandbox: the default of limits.transferStreams is this times quota.liveSandboxes, the
	// runner's parallel drive transfers per sandbox (RUNNER_DRIVE_TRANSFER_WORKERS, default 4), so every live sandbox of
	// a tenant can move its files at once (4 × 4 = 16 with the default quota)
	DefaultTransferStreamsPerSandbox = 4
	DefaultTransferBytesPerMinute    = int64(2 << 30)
	DefaultTransferMaxSeconds        = 1800
	maxTransferStreams               = 1024
	minTransferBytesPerMinute        = int64(1 << 20)
	maxTransferBytesPerMinute        = int64(1 << 40)
	maxTransferMaxSeconds            = 86400
)

var (
	tenantIDPattern = regexp.MustCompile(`^[a-z0-9-]{2,40}$`)
	keyIDPattern    = regexp.MustCompile(`^[a-z0-9]{12}$`)
	keySecretChars  = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	poolNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	sha256Pattern   = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

type TenantFile struct {
	APIVersion string                 `json:"apiVersion"`
	Issuer     string                 `json:"issuer"`
	Pools      map[string]*PoolConfig `json:"pools"`
	Tenants    []*Tenant              `json:"tenants"`

	tenantsByID map[string]*Tenant
	keysByID    map[string]*APIKey
	poolNames   []string
	// credentials: the drive credential per tenant id (transfer role only), read with this file
	credentials map[string]string
}

// PoolConfig: the runner pods of one image and size. `service` is the DNS name of the headless Service (every A record
// is a pod); `endpoints` is a fixed list of host names instead (each resolved, e.g. two compose services).
type PoolConfig struct {
	Service      string   `json:"service,omitempty"`
	Endpoints    []string `json:"endpoints,omitempty"`
	RuntimeClass string   `json:"runtimeClass,omitempty"`
	InternalPort int      `json:"internalPort,omitempty"`
	DataPort     int      `json:"dataPort,omitempty"`

	name string
}

type Tenant struct {
	ID      string         `json:"id"`
	Keys    []*APIKey      `json:"keys"`
	Pools   []string       `json:"pools"`
	Quota   TenantQuota    `json:"quota"`
	Limits  TenantLimits   `json:"limits"`
	Drive   *TenantDrive   `json:"drive,omitempty"`
	Network *TenantNetwork `json:"network,omitempty"`
	Audit   *TenantAudit   `json:"audit,omitempty"`

	pools map[string]bool
	// file: the tenant file this tenant was read with (its pools; a reload never mixes two files in one call)
	file *TenantFile
}

type APIKey struct {
	ID           string     `json:"id"`
	SHA256       string     `json:"sha256"`
	Scopes       []string   `json:"scopes"`
	SourceRanges []string   `json:"sourceRanges,omitempty"`
	ExpiresAt    *time.Time `json:"expiresAt,omitempty"`

	hash     []byte
	networks []*net.IPNet
	scopes   map[string]bool
	tenant   *Tenant
}

type TenantQuota struct {
	LiveSandboxes    int `json:"liveSandboxes,omitempty"`
	CreatePerMinute  int `json:"createPerMinute,omitempty"`
	ControlPerMinute int `json:"controlPerMinute,omitempty"`
	DataPerMinute    int `json:"dataPerMinute,omitempty"`
}

type TenantLimits struct {
	MaxLifetimeSeconds int   `json:"maxLifetimeSeconds,omitempty"`
	MaxIdleSeconds     int   `json:"maxIdleSeconds,omitempty"`
	MaxExecSeconds     int   `json:"maxExecSeconds,omitempty"`
	MemoryBytes        int64 `json:"memoryBytes,omitempty"`
	WorkspaceBytes     int64 `json:"workspaceBytes,omitempty"`
	MaxTokenTTLSeconds int   `json:"maxTokenTtlSeconds,omitempty"`
	// transfer role: concurrent streams, bytes per minute (both directions) and the lifetime of one stream (not
	// renewed by progress)
	TransferStreams        int   `json:"transferStreams,omitempty"`
	TransferBytesPerMinute int64 `json:"transferBytesPerMinute,omitempty"`
	TransferMaxSeconds     int   `json:"transferMaxSeconds,omitempty"`
	// LedgerWriteBytesPerMinute: bytes the api may send to the binding ledger for this tenant per sliding minute
	// (default 4 MiB); above it a mutation answers 429 LEDGER_BUDGET, a release waits
	LedgerWriteBytesPerMinute int64 `json:"ledgerWriteBytesPerMinute,omitempty"`
}

// TenantDrive: the tenant's drive service. The transfer role forwards the working-copy routes to `upstream` with the
// credential read from `credentialFile` (Authorization: Bearer). On a multi-tenant drive service that is a credential
// of kind TRANSFER of this tenant (the drive accepts it only on /drive-content/workingCopies/, and it selects the
// tenant there); a single-tenant drive takes the host's credential as before. Each tenant names a credential file of
// its own and no two tenants hold the same credential (loadCredentialsInto). `hosts`: further host names the runner
// may name in its requests (the upstream's own host name always counts). `hostId` is informational: the drive service
// binds a working-copy token to the host of the credential, so the credential carries it.
type TenantDrive struct {
	Upstream       string   `json:"upstream"`
	CredentialFile string   `json:"credentialFile"`
	Hosts          []string `json:"hosts,omitempty"`
	HostID         string   `json:"hostId,omitempty"`

	upstream     *url.URL
	allowedHosts map[string]bool
}

type TenantNetwork struct {
	Mode string `json:"mode"`
}

type TenantAudit struct {
	// CommandText: "hash" (default, only the SHA-256 of a command is logged) or "full"
	CommandText string `json:"commandText"`
}

// loadTenantFile reads and checks the tenant file (YAML or JSON).
func loadTenantFile(path string) (*TenantFile, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("tenant file: %w", err)
	}
	return parseTenantFile(content)
}

func parseTenantFile(content []byte) (*TenantFile, error) {
	tree, err := parseYAML(content)
	if err != nil {
		return nil, fmt.Errorf("tenant file: %w", err)
	}
	encoded, err := json.Marshal(tree)
	if err != nil {
		return nil, fmt.Errorf("tenant file: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.DisallowUnknownFields()
	file := &TenantFile{}
	if err := decoder.Decode(file); err != nil {
		return nil, fmt.Errorf("tenant file: %w", err)
	}
	if err := file.validate(); err != nil {
		return nil, fmt.Errorf("tenant file: %w", err)
	}
	return file, nil
}

func (file *TenantFile) validate() error {
	if file.APIVersion != "v1" {
		return fmt.Errorf("apiVersion must be v1")
	}
	if strings.TrimSpace(file.Issuer) == "" {
		return fmt.Errorf("issuer is required")
	}
	if len(file.Pools) == 0 {
		return fmt.Errorf("at least one pool is required")
	}
	for name, pool := range file.Pools {
		if pool == nil {
			return fmt.Errorf("pool %s is empty", name)
		}
		if !poolNamePattern.MatchString(name) {
			return fmt.Errorf("pool name %q must match %s", name, poolNamePattern)
		}
		if (pool.Service == "") == (len(pool.Endpoints) == 0) {
			return fmt.Errorf("pool %s needs exactly one of service and endpoints", name)
		}
		if pool.InternalPort == 0 {
			pool.InternalPort = DefaultInternalPort
		}
		if pool.DataPort == 0 {
			pool.DataPort = DefaultDataPort
		}
		if pool.InternalPort < 1 || pool.InternalPort > 65535 || pool.DataPort < 1 || pool.DataPort > 65535 {
			return fmt.Errorf("pool %s: ports must be 1-65535", name)
		}
		pool.name = name
		file.poolNames = append(file.poolNames, name)
	}
	sort.Strings(file.poolNames)
	if len(file.Tenants) == 0 {
		return fmt.Errorf("at least one tenant is required")
	}
	file.tenantsByID = map[string]*Tenant{}
	file.keysByID = map[string]*APIKey{}
	tenantsByCredentialFile := map[string]string{}
	for _, tenant := range file.Tenants {
		if tenant == nil || !tenantIDPattern.MatchString(tenant.ID) {
			return fmt.Errorf("tenant id must match %s", tenantIDPattern)
		}
		if file.tenantsByID[tenant.ID] != nil {
			return fmt.Errorf("tenant %s appears twice", tenant.ID)
		}
		file.tenantsByID[tenant.ID] = tenant
		if err := tenant.validate(file); err != nil {
			return fmt.Errorf("tenant %s: %w", tenant.ID, err)
		}
		if tenant.Drive != nil {
			// one credential per tenant: a second tenant naming the same file would reach the drive as the first
			credentialFile := filepath.Clean(tenant.Drive.CredentialFile)
			if otherTenantID, taken := tenantsByCredentialFile[credentialFile]; taken {
				return fmt.Errorf("tenant %s: drive.credentialFile is the one of tenant %s; each tenant needs a drive credential of its own", tenant.ID, otherTenantID)
			}
			tenantsByCredentialFile[credentialFile] = tenant.ID
		}
	}
	return nil
}

func (tenant *Tenant) validate(file *TenantFile) error {
	if len(tenant.Pools) == 0 {
		return fmt.Errorf("pools must name at least one pool")
	}
	tenant.pools = map[string]bool{}
	tenant.file = file
	for _, pool := range tenant.Pools {
		if file.Pools[pool] == nil {
			return fmt.Errorf("unknown pool %s", pool)
		}
		tenant.pools[pool] = true
	}
	defaultInt(&tenant.Quota.LiveSandboxes, DefaultLiveSandboxes)
	defaultInt(&tenant.Quota.CreatePerMinute, DefaultCreatePerMinute)
	defaultInt(&tenant.Quota.ControlPerMinute, DefaultControlPerMinute)
	defaultInt(&tenant.Quota.DataPerMinute, DefaultDataPerMinute)
	defaultInt(&tenant.Limits.MaxLifetimeSeconds, DefaultMaxLifetimeSeconds)
	defaultInt(&tenant.Limits.MaxIdleSeconds, DefaultMaxIdleSeconds)
	defaultInt(&tenant.Limits.MaxExecSeconds, DefaultMaxExecSeconds)
	defaultInt(&tenant.Limits.MaxTokenTTLSeconds, DefaultMaxTokenTTLSeconds)
	if tenant.Limits.LedgerWriteBytesPerMinute == 0 {
		tenant.Limits.LedgerWriteBytesPerMinute = DefaultLedgerWriteBytesPerMinute
	}
	if tenant.Limits.LedgerWriteBytesPerMinute < 64<<10 {
		return fmt.Errorf("limits.ledgerWriteBytesPerMinute must be at least 65536 (one full ledger shard)")
	}
	if tenant.Quota.LiveSandboxes < 0 || tenant.Quota.CreatePerMinute < 0 || tenant.Quota.ControlPerMinute < 0 ||
		tenant.Quota.DataPerMinute < 0 || tenant.Limits.MaxLifetimeSeconds < 60 || tenant.Limits.MaxIdleSeconds < 60 ||
		tenant.Limits.MaxExecSeconds < 1 || tenant.Limits.MaxTokenTTLSeconds < 60 || tenant.Limits.MemoryBytes < 0 ||
		tenant.Limits.WorkspaceBytes < 0 {
		return fmt.Errorf("quota and limits must be positive (lifetime, idle and token ceilings at least 60 s)")
	}
	if err := tenant.Limits.validateTransfer(tenant.Quota.LiveSandboxes); err != nil {
		return err
	}
	if tenant.Network == nil {
		tenant.Network = &TenantNetwork{Mode: "none"}
	}
	if tenant.Network.Mode != "none" {
		return fmt.Errorf("network.mode %q is not offered in version 1 (none)", tenant.Network.Mode)
	}
	if tenant.Audit == nil {
		tenant.Audit = &TenantAudit{CommandText: "hash"}
	}
	if tenant.Audit.CommandText == "" {
		tenant.Audit.CommandText = "hash"
	}
	if tenant.Audit.CommandText != "hash" && tenant.Audit.CommandText != "full" {
		return fmt.Errorf("audit.commandText is hash or full")
	}
	if tenant.Drive != nil {
		if err := tenant.Drive.validate(); err != nil {
			return err
		}
	}
	if len(tenant.Keys) == 0 {
		return fmt.Errorf("at least one key is required")
	}
	for _, key := range tenant.Keys {
		if key == nil || !keyIDPattern.MatchString(key.ID) {
			return fmt.Errorf("key id must match %s", keyIDPattern)
		}
		if file.keysByID[key.ID] != nil {
			return fmt.Errorf("key id %s appears twice", key.ID)
		}
		key.SHA256 = strings.ToLower(key.SHA256)
		if !sha256Pattern.MatchString(key.SHA256) {
			return fmt.Errorf("key %s: sha256 must be 64 hex characters", key.ID)
		}
		key.hash, _ = hex.DecodeString(key.SHA256)
		if len(key.Scopes) == 0 {
			return fmt.Errorf("key %s: scopes are required", key.ID)
		}
		key.scopes = map[string]bool{}
		for _, scope := range key.Scopes {
			if !knownScopes[scope] {
				return fmt.Errorf("key %s: unknown scope %s", key.ID, scope)
			}
			key.scopes[scope] = true
		}
		for _, sourceRange := range key.SourceRanges {
			_, network, err := net.ParseCIDR(sourceRange)
			if err != nil {
				return fmt.Errorf("key %s: sourceRanges entry %q is not a CIDR", key.ID, sourceRange)
			}
			key.networks = append(key.networks, network)
		}
		key.tenant = tenant
		file.keysByID[key.ID] = key
	}
	return nil
}

func (drive *TenantDrive) validate() error {
	upstream, err := url.Parse(drive.Upstream)
	if err != nil || (upstream.Scheme != "http" && upstream.Scheme != "https") || upstream.Host == "" ||
		(upstream.Path != "" && upstream.Path != "/") || upstream.RawQuery != "" || upstream.User != nil {
		return fmt.Errorf("drive.upstream must be http(s)://host[:port]")
	}
	if drive.CredentialFile == "" {
		return fmt.Errorf("drive.credentialFile is required")
	}
	drive.upstream = upstream
	drive.allowedHosts = map[string]bool{strings.ToLower(upstream.Hostname()): true}
	for _, host := range drive.Hosts {
		host = strings.ToLower(strings.TrimSpace(host))
		if host == "" || strings.ContainsAny(host, ":/ ") {
			return fmt.Errorf("drive.hosts entries are bare host names")
		}
		drive.allowedHosts[host] = true
	}
	return nil
}

// validateTransfer fills the transfer limits a tenant file leaves out (streams: DefaultTransferStreamsPerSandbox per
// live sandbox of the quota, at most the cap) and refuses negative or absurd values.
func (limits *TenantLimits) validateTransfer(liveSandboxes int) error {
	defaultInt(&limits.TransferStreams, min(DefaultTransferStreamsPerSandbox*max(liveSandboxes, 1), maxTransferStreams))
	if limits.TransferBytesPerMinute == 0 {
		limits.TransferBytesPerMinute = DefaultTransferBytesPerMinute
	}
	defaultInt(&limits.TransferMaxSeconds, DefaultTransferMaxSeconds)
	if limits.TransferStreams < 1 || limits.TransferStreams > maxTransferStreams {
		return fmt.Errorf("limits.transferStreams must be 1-%d", maxTransferStreams)
	}
	if limits.TransferBytesPerMinute < minTransferBytesPerMinute || limits.TransferBytesPerMinute > maxTransferBytesPerMinute {
		return fmt.Errorf("limits.transferBytesPerMinute must be %d (1 MiB) to %d (1 TiB)", minTransferBytesPerMinute, maxTransferBytesPerMinute)
	}
	if limits.TransferMaxSeconds < 60 || limits.TransferMaxSeconds > maxTransferMaxSeconds {
		return fmt.Errorf("limits.transferMaxSeconds must be 60-%d", maxTransferMaxSeconds)
	}
	return nil
}

func defaultInt(value *int, fallback int) {
	if *value == 0 {
		*value = fallback
	}
}

func (tenant *Tenant) allowsPool(pool string) bool {
	return tenant.pools[pool]
}

func (key *APIKey) hasScope(scope string) bool {
	return key.scopes[scope]
}

// dummyKeyHash keeps the work of an unknown key id equal to that of a known one.
var dummyKeyHash = sha256.Sum256([]byte("sbk_000000000000_unknown"))

// authenticateKey checks an X-API-Key value: format `sbk_<12 key id>_<43 secret>`, sha256 compared in constant time,
// expiry, source ranges. Unknown id, wrong secret and a malformed key all answer UNAUTHENTICATED.
func (file *TenantFile) authenticateKey(presented string, source net.IP, now time.Time) (*APIKey, *apiError) {
	keyID, ok := parseAPIKeyID(presented)
	presentedHash := sha256.Sum256([]byte(presented))
	key := file.keysByID[keyID]
	expected := dummyKeyHash[:]
	if ok && key != nil {
		expected = key.hash
	}
	matches := subtle.ConstantTimeCompare(presentedHash[:], expected) == 1
	if !ok || key == nil || !matches {
		return nil, newAPIError(401, "UNAUTHENTICATED", "a valid X-API-Key is required")
	}
	if key.ExpiresAt != nil && !now.Before(*key.ExpiresAt) {
		return nil, newAPIError(401, "KEY_EXPIRED", "this API key has expired")
	}
	if len(key.networks) > 0 {
		allowed := false
		for _, network := range key.networks {
			if source != nil && network.Contains(source) {
				allowed = true
				break
			}
		}
		if !allowed {
			return nil, newAPIError(403, "SOURCE_NOT_ALLOWED", "this API key is not allowed from this address")
		}
	}
	return key, nil
}

// parseAPIKeyID answers the key id of a well-formed key.
func parseAPIKeyID(presented string) (string, bool) {
	if len(presented) != 4+12+1+43 || !strings.HasPrefix(presented, "sbk_") || presented[16] != '_' {
		return "", false
	}
	keyID, secret := presented[4:16], presented[17:]
	if !keyIDPattern.MatchString(keyID) || !keySecretChars.MatchString(secret) {
		return "", false
	}
	return keyID, true
}

// readCredential reads a drive credential file (one line, surrounding blanks trimmed).
func readCredential(path string) (string, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return credentialFromContent(path, content)
}

// credentialFromContent checks the content of a drive credential file: one non-empty line, surrounding blanks trimmed.
func credentialFromContent(path string, content []byte) (string, error) {
	credential := strings.TrimSpace(string(content))
	if credential == "" || strings.ContainsAny(credential, "\r\n") {
		return "", fmt.Errorf("credential file %s must hold one non-empty line", path)
	}
	return credential, nil
}

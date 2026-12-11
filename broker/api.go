package main

// The control plane: API key → tenant and scopes, then create / list / get / patch / delete / token /
// inspect reads, /v1/me, /v1/pools. Every route sees only the key's tenant: another tenant's sandbox id answers 404,
// never 403.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Body limits and defaults of the control plane.
const (
	createBodyLimit         = 256 << 10
	controlBodyLimit        = 64 << 10
	defaultIdleSeconds      = 900
	defaultTokenTTLSeconds  = 3600
	minTokenTTLSeconds      = 60
	maxWaitSeconds          = 60
	maxListLimit            = 200
	defaultListLimit        = 50
	maxMetadataKeys         = 16
	capacityRetryAfter      = "2"
	transferTokenGraceAfter = 300 * time.Second
)

var (
	workspaceKeyPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	envNamePattern      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
	metadataKeyPattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	refusedEnvNames     = map[string]bool{"BASH_ENV": true, "ENV": true, "HOME": true, "PATH": true, "IFS": true,
		"SHELLOPTS": true, "BASHOPTS": true, "PROMPT_COMMAND": true, "PS4": true}
	dataScopes = map[string]bool{"exec": true, "files": true, "drive": true}
)

type requestLimits struct {
	MemoryBytes    *int64 `json:"memoryBytes,omitempty"`
	WorkspaceBytes *int64 `json:"workspaceBytes,omitempty"`
	MaxExecSeconds *int   `json:"maxExecSeconds,omitempty"`
}

type createRequest struct {
	WorkspaceKey       string            `json:"workspaceKey"`
	Pool               string            `json:"pool,omitempty"`
	Env                map[string]string `json:"env,omitempty"`
	IdleTimeoutSeconds *int              `json:"idleTimeoutSeconds,omitempty"`
	MaxLifetimeSeconds *int              `json:"maxLifetimeSeconds,omitempty"`
	Limits             *requestLimits    `json:"limits,omitempty"`
	Network            *TenantNetwork    `json:"network,omitempty"`
	Metadata           map[string]string `json:"metadata,omitempty"`
	IfExists           string            `json:"ifExists,omitempty"`
	WaitSeconds        *int              `json:"waitSeconds,omitempty"`
	TokenTTLSeconds    *int              `json:"tokenTtlSeconds,omitempty"`
}

type patchSandboxRequest struct {
	IdleTimeoutSeconds    *int              `json:"idleTimeoutSeconds,omitempty"`
	ExtendLifetimeSeconds *int              `json:"extendLifetimeSeconds,omitempty"`
	Metadata              map[string]string `json:"metadata,omitempty"`
}

type tokenRequest struct {
	TTLSeconds  *int     `json:"ttlSeconds,omitempty"`
	Scope       []string `json:"scope,omitempty"`
	RevokeOlder bool     `json:"revokeOlder,omitempty"`
}

// publicHandler serves api and edge on one listener (version 1).
func (broker *Broker) publicHandler() http.Handler {
	routes := &router{}
	routes.handle("GET", "/healthz", func(writer http.ResponseWriter, request *http.Request, _ map[string]string) {
		broker.serveHealth(writer, request)
	})
	routes.handle("GET", "/openapi.json", broker.serveOpenAPI)
	routes.handle("GET", "/swagger.json", broker.serveOpenAPI)
	if broker.config.Roles["api"] {
		routes.handle("POST", "/v1/sandboxes", broker.withKey(ScopeCreate, broker.createSandbox))
		routes.handle("GET", "/v1/sandboxes", broker.withKey(ScopeRead, broker.listSandboxes))
		routes.handle("GET", "/v1/sandboxes/{id}", broker.withKey(ScopeRead, broker.getSandbox))
		routes.handle("PATCH", "/v1/sandboxes/{id}", broker.withKey(ScopeCreate, broker.patchSandbox))
		routes.handle("DELETE", "/v1/sandboxes/{id}", broker.withKey(ScopeRelease, broker.deleteSandbox))
		routes.handle("POST", "/v1/sandboxes/{id}/token", broker.withKey(ScopeConnect, broker.mintSandboxToken))
		for _, kind := range []string{"processes", "events", "history", "disk"} {
			routes.handle("GET", "/v1/sandboxes/{id}/"+kind, broker.withKey(ScopeInspect, broker.inspectSandbox(kind)))
		}
		routes.handle("GET", "/v1/pools", broker.withKey(ScopeRead, broker.listPools))
		routes.handle("GET", "/v1/me", broker.withKey("", broker.describeKey))
		// the bindings feed of the transfer role: a sandbox-status token, no API key
		routes.handle("GET", "/internal/v1/bindings", broker.serveBindings)
	}
	if broker.config.Roles["edge"] {
		for _, edge := range edgeRoutes {
			routes.handle(edge.method, "/v1/sandboxes/{id}"+edge.path, broker.forwardData(edge))
		}
	}
	return broker.withAudit("api", http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		matched, params := routes.match(request.Method, request.URL.Path)
		if matched == nil {
			writeAPIError(writer, request, newAPIError(404, "ROUTE_NOT_FOUND", "no such route"))
			return
		}
		auditOf(request).Route = matched.method + " " + matched.pattern
		matched.handler(writer, request, params)
	}))
}

func (broker *Broker) serveHealth(writer http.ResponseWriter, _ *http.Request) {
	roles := make([]string, 0, len(broker.config.Roles))
	for role := range broker.config.Roles {
		roles = append(roles, role)
	}
	sort.Strings(roles)
	answer := map[string]any{"status": "ok", "roles": roles, "version": version, "apiVersion": apiVersion}
	if broker.ledger != nil {
		answer["ledgerLoaded"] = broker.ledger.ready()
	}
	if broker.table != nil {
		age, polled := broker.table.snapshotAge()
		answer["tablePolled"] = polled
		if polled {
			answer["tableAgeMs"] = age.Milliseconds()
		}
	}
	writeJSON(writer, http.StatusOK, answer)
}

type keyHandler func(http.ResponseWriter, *http.Request, map[string]string, *APIKey)

// withKey authenticates X-API-Key, checks the scope ("" = any key) and the control rate of the key.
func (broker *Broker) withKey(scope string, next keyHandler) func(http.ResponseWriter, *http.Request, map[string]string) {
	return func(writer http.ResponseWriter, request *http.Request, params map[string]string) {
		record := auditOf(request)
		key, err := broker.tenantFile().authenticateKey(request.Header.Get("X-API-Key"), broker.clientAddress(request), broker.now())
		if err != nil {
			writeAPIError(writer, request, err)
			return
		}
		record.Tenant, record.KeyID = key.tenant.ID, key.ID
		if id := params["id"]; id != "" {
			record.SandboxID = id
		}
		if scope != "" && !key.hasScope(scope) {
			writeAPIError(writer, request, newAPIError(403, "FORBIDDEN", "this key lacks the scope "+scope).with("scope", scope))
			return
		}
		class, perMinute := "control", key.tenant.Quota.ControlPerMinute
		if scope == ScopeCreate && request.Method == http.MethodPost {
			class, perMinute = "create", key.tenant.Quota.CreatePerMinute
		}
		if decision := broker.limiter.take(class+":"+key.ID, perMinute); !decision.allowed {
			writeAPIError(writer, request, decision.error())
			return
		}
		next(writer, request, params, key)
	}
}

// ownSandbox answers the key tenant's sandbox: the ledger's live binding of that tenant, at its runner. 404 for an
// unknown id or another tenant's, 410 for a released one, 503 while the ledger is not loaded or the binding's runner
// is not present.
func (broker *Broker) ownSandbox(ctx context.Context, key *APIKey, id string) (*SandboxEntry, *apiError) {
	if !broker.ledger.ready() {
		return nil, newAPIError(503, "UNAVAILABLE", "the broker is starting (its binding ledger is not loaded)").header("Retry-After", capacityRetryAfter)
	}
	live := broker.ledger.live(key.tenant.ID, id)
	if live == nil {
		broker.releasedMutex.Lock()
		released, wasReleased := broker.released[id]
		broker.releasedMutex.Unlock()
		if (wasReleased && released.tenant == key.tenant.ID) || broker.ledger.tombstoned(key.tenant.ID, id) {
			return nil, newAPIError(410, "SANDBOX_GONE", "the sandbox was released")
		}
		return nil, newAPIError(404, "SANDBOX_NOT_FOUND", "no such sandbox")
	}
	entry := broker.table.lookup(ctx, id)
	if entry == nil || entry.Tenant != key.tenant.ID {
		if broker.ledger.live(key.tenant.ID, id) == nil {
			return nil, newAPIError(410, "SANDBOX_GONE", "the sandbox is gone (released, expired or its pod was lost)")
		}
		// the binding's runner is not in the table (gone from discovery and silent past the grace, or restarted): the
		// binding ends here and now, so the 410 holds (a runner that returns is told to release it, never resumed)
		// and a create of the workspace key binds anew at once; before the table's first complete poll: 503
		if !broker.endLostBinding(ctx, key.tenant.ID, id) {
			return nil, newAPIError(503, "UNAVAILABLE", "the sandbox's runner does not answer").header("Retry-After", "2")
		}
		return nil, newAPIError(410, "SANDBOX_GONE", "the sandbox is gone (its pod was lost)")
	}
	return entry, nil
}

// endLostBinding releases a live binding whose runner the table does not hold (gone from discovery and silent past the
// grace): only after the table's first complete poll and while no mutation of the sandbox runs, and only while the
// ledger still names that runner. Answers whether the binding is no longer live.
func (broker *Broker) endLostBinding(ctx context.Context, tenant, sandboxID string) bool {
	live := broker.ledger.live(tenant, sandboxID)
	if live == nil {
		return true
	}
	identity := live.identity()
	if !broker.table.ready() || !broker.ledger.settled(sandboxID, time.Now()) || broker.table.runnerOf(identity) != nil {
		return false
	}
	broker.runAction(tableAction{kind: "tombstone", tenant: tenant, sandboxID: sandboxID, reason: "runner lost", identity: identity})
	return broker.ledger.live(tenant, sandboxID) == nil
}

func (broker *Broker) sandboxURL(request *http.Request, id string) string {
	base := broker.config.PublicURL
	if base == "" {
		scheme := "http"
		if request.TLS != nil {
			scheme = "https"
		}
		if forwarded := request.Header.Get("X-Forwarded-Proto"); forwarded == "https" || forwarded == "http" {
			if broker.trustsForwardedHeaders(request, peerAddress(request)) {
				scheme = forwarded
			}
		}
		base = scheme + "://" + request.Host
	}
	return base + "/v1/sandboxes/" + id
}

func validateEnv(environment map[string]string) *apiError {
	for name, value := range environment {
		if !envNamePattern.MatchString(name) || refusedEnvNames[name] || strings.HasPrefix(name, "LD_") ||
			strings.HasPrefix(name, "BASH_FUNC_") || strings.ContainsRune(value, 0) {
			return newAPIError(400, "INVALID_ENV", "env names must be plain identifiers; BASH_ENV, ENV, HOME, PATH, IFS, SHELLOPTS, BASHOPTS, PROMPT_COMMAND, PS4, LD_* and BASH_FUNC_* are refused; values hold no NUL")
		}
	}
	return nil
}

func validateMetadata(metadata map[string]string) *apiError {
	if len(metadata) > maxMetadataKeys {
		return newAPIError(400, "INVALID_BODY", "metadata holds at most 16 keys")
	}
	for name, value := range metadata {
		if !metadataKeyPattern.MatchString(name) || len(value) > 256 {
			return newAPIError(400, "INVALID_BODY", "metadata keys match [A-Za-z0-9][A-Za-z0-9._-]{0,63}, values have at most 256 bytes")
		}
	}
	return nil
}

func limitError(field string, limit int64) *apiError {
	return newAPIError(400, "INVALID_LIMITS", field+" is above the tenant's ceiling or out of range").with("field", field).with("limit", limit)
}

// tokenLifetime answers the expiry of a data token: ttl within 60 s … the tenant's ceiling, never past the sandbox.
// Without a requested ttl the default follows a lower ceiling of the tenant.
func tokenLifetime(tenant *Tenant, requested *int, now, sandboxExpires time.Time) (time.Time, *apiError) {
	ttl := min(defaultTokenTTLSeconds, tenant.Limits.MaxTokenTTLSeconds)
	if requested != nil {
		ttl = *requested
	}
	if ttl < minTokenTTLSeconds || ttl > tenant.Limits.MaxTokenTTLSeconds {
		return time.Time{}, limitError("ttlSeconds", int64(tenant.Limits.MaxTokenTTLSeconds))
	}
	expires := now.Add(time.Duration(ttl) * time.Second)
	if !sandboxExpires.IsZero() && expires.After(sandboxExpires) {
		expires = sandboxExpires
	}
	return expires, nil
}

// mintData signs a data token bound to the sandbox's runner (key fingerprint and boot of the ledger's binding).
func (broker *Broker) mintData(entry *SandboxEntry, scopes []string, expires time.Time) string {
	token, _ := broker.keys.sign(AudienceData, Claims{Subject: entry.SandboxID, Tenant: entry.Tenant,
		Gen: entry.View.Generation, Scopes: scopes, ExpiresAt: expires.Unix(), RunnerKey: entry.Runner.Identity.Fingerprint,
		Boot: entry.Runner.Identity.BootID}, broker.now())
	return token
}

// mintTransfer signs the sandbox's transfer token (its generation: a revocation ends older ones at the transfer role).
func (broker *Broker) mintTransfer(tenant, sandboxID string, generation int64, sandboxExpires time.Time) (string, error) {
	return broker.keys.sign(AudienceTransfer, Claims{Subject: sandboxID, Tenant: tenant, Gen: generation,
		Scopes: []string{"transfer"}, ExpiresAt: sandboxExpires.Add(transferTokenGraceAfter).Unix()}, broker.now())
}

// workspaceLockKey and sandboxLockKey name the keyed locks: creates of one (tenant, workspace key), PATCH and token
// calls of one sandbox (an extension or a revokeOlder reads the entry under the lock, so two never undo each other).
func workspaceLockKey(tenant, workspaceKey string) string {
	return "workspace\x00" + tenant + "\x00" + workspaceKey
}

func sandboxLockKey(id string) string {
	return "sandbox\x00" + id
}

// freshEntry asks the sandbox's runner for its current account (restoreState, expiry) instead of the table's view of
// up to one poll ago. The answer counts only from the runner the ledger names (its signed identity). gone: that
// runner answered and holds no such sandbox (the binding is then released in the ledger). A runner that does not
// answer leaves the table's view.
func (broker *Broker) freshEntry(ctx context.Context, entry *SandboxEntry) (*SandboxEntry, bool) {
	asked := time.Now()
	status, proof, err := broker.runners.status(context.WithoutCancel(ctx), entry.Runner)
	if err != nil || !proof.signed || proof.identity != entry.Runner.Identity {
		return entry, false
	}
	if status.Sandbox == nil || status.Sandbox.SandboxID != entry.SandboxID || status.Sandbox.Tenant != entry.Tenant {
		if broker.ledger.settled(entry.SandboxID, asked) {
			identity := entry.Runner.Identity
			if _, err := broker.ledger.release(ctx, entry.Tenant, entry.SandboxID, &identity); err == nil {
				broker.table.remove(entry.SandboxID)
				return nil, true
			}
		}
		return entry, false
	}
	fresh := *entry
	view := *status.Sandbox
	view.Generation, view.ExpiresAt, view.WorkspaceKey = entry.View.Generation, entry.View.ExpiresAt, entry.View.WorkspaceKey
	fresh.View = view
	fresh.Draining = status.State == RunnerDraining || status.Draining
	if status.Sandbox.Limits != nil {
		fresh.Limits = status.Sandbox.Limits
	}
	broker.table.put(&fresh)
	return &fresh, false
}

func (broker *Broker) createSandbox(writer http.ResponseWriter, request *http.Request, _ map[string]string, key *APIKey) {
	tenant := key.tenant
	record := auditOf(request)
	var body createRequest
	if err := decodeJSONBody(writer, request, createBodyLimit, &body); err != nil {
		writeAPIError(writer, request, err)
		return
	}
	if !workspaceKeyPattern.MatchString(body.WorkspaceKey) {
		writeAPIError(writer, request, newAPIError(400, "INVALID_WORKSPACE_KEY", "workspaceKey must match [A-Za-z0-9][A-Za-z0-9._-]{0,127}"))
		return
	}
	pool := body.Pool
	if pool == "" {
		pool = tenant.Pools[0]
	}
	record.Pool = pool
	if !tenant.allowsPool(pool) {
		writeAPIError(writer, request, newAPIError(403, "POOL_NOT_ALLOWED", "this tenant may not use that pool"))
		return
	}
	if err := validateEnv(body.Env); err != nil {
		writeAPIError(writer, request, err)
		return
	}
	if err := validateMetadata(body.Metadata); err != nil {
		writeAPIError(writer, request, err)
		return
	}
	if body.IfExists != "" && body.IfExists != "return" && body.IfExists != "fail" {
		writeAPIError(writer, request, newAPIError(400, "INVALID_BODY", "ifExists is return or fail"))
		return
	}
	if body.Network != nil && body.Network.Mode != tenant.Network.Mode {
		writeAPIError(writer, request, newAPIError(400, "INVALID_BODY", "network.mode "+strconv.Quote(body.Network.Mode)+" is not offered (none)"))
		return
	}
	waitSeconds := 0
	if body.WaitSeconds != nil {
		waitSeconds = *body.WaitSeconds
		if waitSeconds < 0 || waitSeconds > maxWaitSeconds {
			writeAPIError(writer, request, newAPIError(400, "INVALID_BODY", "waitSeconds is 0-60"))
			return
		}
	}
	idleSeconds := min(defaultIdleSeconds, tenant.Limits.MaxIdleSeconds)
	if body.IdleTimeoutSeconds != nil {
		idleSeconds = *body.IdleTimeoutSeconds
	}
	if idleSeconds < 60 || idleSeconds > tenant.Limits.MaxIdleSeconds {
		writeAPIError(writer, request, limitError("idleTimeoutSeconds", int64(tenant.Limits.MaxIdleSeconds)))
		return
	}
	lifetimeSeconds := tenant.Limits.MaxLifetimeSeconds
	if body.MaxLifetimeSeconds != nil {
		lifetimeSeconds = *body.MaxLifetimeSeconds
	}
	if lifetimeSeconds < 60 || lifetimeSeconds > tenant.Limits.MaxLifetimeSeconds {
		writeAPIError(writer, request, limitError("maxLifetimeSeconds", int64(tenant.Limits.MaxLifetimeSeconds)))
		return
	}
	limits := &requestLimits{}
	if body.Limits != nil {
		limits = body.Limits
	}
	if limits.MaxExecSeconds == nil {
		ceiling := tenant.Limits.MaxExecSeconds
		limits.MaxExecSeconds = &ceiling
	} else if *limits.MaxExecSeconds < 1 || *limits.MaxExecSeconds > tenant.Limits.MaxExecSeconds {
		writeAPIError(writer, request, limitError("limits.maxExecSeconds", int64(tenant.Limits.MaxExecSeconds)))
		return
	}
	for _, check := range []struct {
		name    string
		value   **int64
		ceiling int64
	}{{"limits.memoryBytes", &limits.MemoryBytes, tenant.Limits.MemoryBytes}, {"limits.workspaceBytes", &limits.WorkspaceBytes, tenant.Limits.WorkspaceBytes}} {
		if *check.value == nil {
			if check.ceiling > 0 {
				ceiling := check.ceiling
				*check.value = &ceiling
			}
			continue
		}
		if **check.value < 1 || (check.ceiling > 0 && **check.value > check.ceiling) {
			writeAPIError(writer, request, limitError(check.name, check.ceiling))
			return
		}
	}

	if _, err := tokenLifetime(tenant, body.TokenTTLSeconds, broker.now(), time.Time{}); err != nil {
		writeAPIError(writer, request, err)
		return
	}

	// after the start, decide only on a loaded ledger and a table polled once completely (else a workspace key a
	// runner already holds is bound a second time, and the quota counts too few)
	if !broker.table.ready() {
		writeAPIError(writer, request, newAPIError(503, "UNAVAILABLE", "the broker is starting; nothing was created").
			header("Retry-After", capacityRetryAfter))
		return
	}

	unlock, lockErr := broker.locks.acquire(request.Context(), workspaceLockKey(tenant.ID, body.WorkspaceKey))
	if lockErr != nil {
		return
	}
	defer unlock()

	// the ledger names the workspace's sandbox and its runner; a runner's own claim never does
	if bound := broker.ledger.findByWorkspace(tenant.ID, body.WorkspaceKey); bound != nil {
		existing := broker.table.lookup(request.Context(), bound.SandboxID)
		if existing == nil || existing.Runner.Identity != bound.identity() {
			// a runner gone from the table: its binding ends now and the create binds anew (as the 410 of the
			// control plane and the edge says); a runner still in the table that does not confirm it yet: 503
			if broker.ledger.live(tenant.ID, bound.SandboxID) != nil && !broker.endLostBinding(request.Context(), tenant.ID, bound.SandboxID) {
				writeAPIError(writer, request, newAPIError(503, "UNAVAILABLE", "the workspace's sandbox is on a runner that does not answer").
					with("sandboxId", bound.SandboxID).header("Retry-After", "2"))
				return
			}
		} else if fresh, gone := broker.freshEntry(request.Context(), existing); !gone {
			record.SandboxID = fresh.SandboxID
			if body.IfExists == "fail" {
				writeAPIError(writer, request, newAPIError(409, "WORKSPACE_ACTIVE", "a live sandbox holds this workspace key").with("sandboxId", fresh.SandboxID))
				return
			}
			tokenExpires, err := tokenLifetime(tenant, body.TokenTTLSeconds, broker.now(), parseTime(fresh.View.ExpiresAt))
			if err != nil {
				writeAPIError(writer, request, err)
				return
			}
			broker.metrics.observeCreation(tenant.ID, fresh.Pool, false, 0)
			writeJSON(writer, http.StatusOK, broker.createAnswer(request, fresh, false, broker.mintData(fresh, []string{"exec", "files", "drive"}, tokenExpires), tokenExpires))
			return
		}
	}

	// a tenant whose ledger shard is near its 64 KiB is refused alone; the others go on. Expired tombstones are pruned
	// first: no other mutation may come to a full shard without a live binding
	if broker.ledger.tenantFull(tenant.ID) {
		broker.ledger.pruneFullShards(context.WithoutCancel(request.Context()), tenant.ID)
	}
	if broker.ledger.tenantFull(tenant.ID) {
		writeAPIError(writer, request, newAPIError(503, "CAPACITY_EXHAUSTED", "the tenant's binding ledger is near its limit; release sandboxes or use shorter token lifetimes").
			with("reason", "LEDGER_SHARD_FULL").header("Retry-After", capacityRetryAfter))
		return
	}
	if !broker.reserveQuota(tenant) {
		writeAPIError(writer, request, newAPIError(429, "TENANT_QUOTA_EXCEEDED", "the tenant's live sandboxes reached its quota").
			with("limit", tenant.Quota.LiveSandboxes).header("Retry-After", capacityRetryAfter))
		return
	}
	defer broker.releaseQuota(tenant)

	now := broker.now()
	expiresAt := now.Add(time.Duration(lifetimeSeconds) * time.Second).UTC().Truncate(time.Second)
	spec := &bindSpec{tenant: tenant, pool: pool, workspaceKey: body.WorkspaceKey, expiresAt: expiresAt,
		request: bindRequest{Tenant: tenant.ID, WorkspaceKey: body.WorkspaceKey, Env: body.Env, IdleTimeoutSeconds: idleSeconds,
			ExpiresAt: expiresAt.Format(time.RFC3339), Generation: 1, Limits: limits,
			Network: map[string]string{"mode": tenant.Network.Mode}, Metadata: body.Metadata}}
	started := time.Now()
	address, sandboxID, answer, err := broker.allocate(request.Context(), spec, time.Duration(waitSeconds)*time.Second)
	if sandboxID != "" {
		record.SandboxID = sandboxID
	}
	if err != nil {
		if request.Context().Err() != nil {
			return
		}
		broker.metrics.observeCreation(tenant.ID, pool, false, 0)
		writeAPIError(writer, request, err)
		return
	}
	createdAt := now.UTC().Format(time.RFC3339)
	if answer.CreatedAt != "" {
		createdAt = answer.CreatedAt
	}
	if answer.IdleTimeoutSeconds > 0 {
		idleSeconds = answer.IdleTimeoutSeconds
	}
	entry := &SandboxEntry{SandboxID: sandboxID, Tenant: tenant.ID, Pool: pool, Runner: address, Info: answer.Runner,
		Limits: answer.Limits, View: RunnerSandbox{SandboxID: sandboxID, Tenant: tenant.ID, WorkspaceKey: body.WorkspaceKey,
			Generation: 1, RestoreState: restoreStateOf(RunnerSandbox{RestoreState: answer.RestoreState}), UID: answer.UID, CreatedAt: createdAt, LastActivityAt: now.UTC().Format(time.RFC3339),
			ExpiresAt: expiresAt.Format(time.RFC3339), IdleTimeoutSeconds: idleSeconds, Metadata: body.Metadata, Limits: answer.Limits}}
	broker.table.put(entry)
	tokenExpires, _ := tokenLifetime(tenant, body.TokenTTLSeconds, now, expiresAt)
	broker.metrics.observeCreation(tenant.ID, pool, true, time.Since(started).Seconds())
	broker.lifecycle(request, "created", entry)
	writeJSON(writer, http.StatusCreated, broker.createAnswer(request, entry, true, broker.mintData(entry, []string{"exec", "files", "drive"}, tokenExpires), tokenExpires))
}

func (broker *Broker) reserveQuota(tenant *Tenant) bool {
	broker.pendingMutex.Lock()
	defer broker.pendingMutex.Unlock()
	if broker.ledger.countLive(tenant.ID)+broker.pending[tenant.ID] >= tenant.Quota.LiveSandboxes {
		return false
	}
	broker.pending[tenant.ID]++
	return true
}

func (broker *Broker) releaseQuota(tenant *Tenant) {
	broker.pendingMutex.Lock()
	defer broker.pendingMutex.Unlock()
	broker.pending[tenant.ID]--
}

// bindSpec: what a create binds; each attempt gets its own sandbox id, ledger entry, receipt and transfer token.
type bindSpec struct {
	tenant       *Tenant
	pool         string
	workspaceKey string
	expiresAt    time.Time
	request      bindRequest
}

// allocate binds an idle runner of the pool; a busy one (503, 409) or one that could not be reached (dial error)
// passes to the next. Each attempt first writes version 1 of the binding into the ledger (naming the runner), then
// binds with its receipt; a failed bind writes the release. With wait > 0 it waits for a free runner (polls of the
// table), then answers 503 CAPACITY_EXHAUSTED. A bind runs on its own context: a caller that leaves does not leave a
// bind of unknown outcome behind, and no further runner is tried for it. Bind attempts end wait + bindBudget after
// the start.
func (broker *Broker) allocate(ctx context.Context, spec *bindSpec, wait time.Duration) (RunnerAddress, string, *bindAnswer, *apiError) {
	deadline := time.Now().Add(wait)
	attemptsEnd := deadline.Add(bindBudget)
	refreshed := false
	for {
		changes := broker.table.changes()
		candidates := broker.table.idleRunners(spec.pool)
		if len(candidates) == 0 && !refreshed {
			broker.table.refresh(ctx)
			refreshed = true
			continue
		}
		for _, address := range candidates {
			if ctx.Err() != nil {
				return RunnerAddress{}, "", nil, newAPIError(503, "UNAVAILABLE", "the call was canceled")
			}
			if time.Now().After(attemptsEnd) {
				break
			}
			sandboxID, answer, next, apiErr := broker.attemptBind(ctx, spec, address)
			if answer != nil {
				return address, sandboxID, answer, nil
			}
			if apiErr != nil {
				return RunnerAddress{}, sandboxID, nil, apiErr
			}
			if !next {
				break
			}
		}
		if ctx.Err() != nil {
			return RunnerAddress{}, "", nil, newAPIError(503, "UNAVAILABLE", "the call was canceled")
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return RunnerAddress{}, "", nil, newAPIError(503, "CAPACITY_EXHAUSTED", "every runner of the pool is busy").
				with("pool", spec.pool).header("Retry-After", capacityRetryAfter)
		}
		// wait for the next poll (at most 500 ms, so a release seen by another replica is found soon)
		timer := time.NewTimer(min(remaining, 500*time.Millisecond))
		select {
		case <-changes:
		case <-timer.C:
			broker.table.refresh(ctx)
		case <-ctx.Done():
		}
		timer.Stop()
	}
}

// attemptBind: ledger version 1 naming this runner, the bind with its receipt, the release in the ledger when the
// runner does not hold the sandbox.
func (broker *Broker) attemptBind(ctx context.Context, spec *bindSpec, address RunnerAddress) (string, *bindAnswer, bool, *apiError) {
	own := context.WithoutCancel(ctx)
	tenant := spec.tenant
	sandboxID := newSandboxID()
	ledgerEntry := LedgerEntry{SandboxID: sandboxID, Pool: spec.pool, WorkspaceKey: spec.workspaceKey, Generation: 1,
		RunnerKeyFingerprint: address.Identity.Fingerprint, BootID: address.Identity.BootID, Version: 1,
		ExpiresAt: spec.expiresAt.Format(time.RFC3339), RevokedBefore: 1}
	endTouch := broker.ledger.beginTouch(sandboxID)
	defer endTouch()
	if err := broker.ledger.bindEntry(own, tenant.ID, ledgerEntry); err != nil {
		return "", nil, false, ledgerFailure(err)
	}
	receipt, err := broker.mintReceipt(tenant.ID, &ledgerEntry)
	if err != nil {
		broker.ledger.discard(own, tenant.ID, sandboxID)
		return "", nil, false, newAPIError(500, "INTERNAL", "the receipt could not be signed")
	}
	bind := spec.request
	bind.SandboxID, bind.Receipt = sandboxID, receipt
	if tenant.Drive != nil && broker.config.TransferURL != "" {
		transfer, err := broker.mintTransfer(tenant.ID, sandboxID, 1, spec.expiresAt)
		if err != nil {
			broker.ledger.discard(own, tenant.ID, sandboxID)
			return "", nil, false, newAPIError(500, "INTERNAL", "the transfer token could not be signed")
		}
		bind.Transfer = &bindTransfer{URL: broker.config.TransferURL, Token: transfer}
	}
	answer, next, apiErr := broker.bindRunner(ctx, spec.pool, address, &bind)
	if answer != nil {
		broker.table.acknowledge(sandboxID, 1)
		return sandboxID, answer, false, nil
	}
	if apiErr != nil && apiErr.Code == "UPSTREAM_UNCLEAR" {
		// the runner may hold it: the binding stays; a poll confirms it (receipt) or releases it (runner without it)
		return sandboxID, nil, false, apiErr
	}
	// the runner refused the bind or never took it (an unclear one was released on the runner): the id was never
	// handed out, so the entry goes without a tombstone (a failed attempt must not fill the tenant's shard)
	if err := broker.ledger.discard(own, tenant.ID, sandboxID); err != nil {
		broker.logger.Error("ledger discard after a failed bind did not land; the next poll retries it", "sandbox", sandboxID, "error", err.Error())
	}
	return sandboxID, nil, next, apiErr
}

// bindBudget: how long bind attempts may go on past the create's wait (one bind may take up to 30 s).
const bindBudget = 30 * time.Second

// bindRunner binds one runner. It answers the bind (success), next (go on with the next runner) or an error that ends
// the create. Only a dial error, a 503 or a 409 lets the next runner take the same sandbox id. A bind of
// unknown outcome (the call went out, no answer) binds the same runner once more — the runner answers a repeated bind
// of its sandbox with 200 — and when that stays unclear, the runner is released before any other is tried.
func (broker *Broker) bindRunner(ctx context.Context, pool string, address RunnerAddress, bind *bindRequest) (*bindAnswer, bool, *apiError) {
	own := context.WithoutCancel(ctx)
	answer, err := broker.runners.bind(own, address, bind)
	if err == nil {
		return answer, false, nil
	}
	var refusal *runnerError
	if !errors.As(err, &refusal) {
		broker.logger.Warn("bind failed", "pool", pool, "runner", address.Host, "error", err.Error())
		broker.table.markBusy(address)
		return nil, true, nil
	}
	switch {
	case refusal.Status == 0 && refusal.dial, refusal.Status == http.StatusServiceUnavailable, refusal.Status == http.StatusConflict:
		broker.table.markBusy(address)
		return nil, true, nil
	case refusal.Status == http.StatusBadRequest || refusal.Status == http.StatusRequestEntityTooLarge:
		return nil, false, newAPIError(refusal.Status, refusal.Code, refusal.Message)
	case refusal.Status != 0:
		broker.logger.Warn("bind refused", "pool", pool, "runner", address.Host, "status", refusal.Status, "code", refusal.Code)
		broker.table.markBusy(address)
		return nil, true, nil
	}
	broker.logger.Warn("bind outcome unknown, binding the same runner again", "pool", pool, "runner", address.Host, "sandbox", bind.SandboxID)
	if answer, err := broker.runners.bind(own, address, bind); err == nil {
		return answer, false, nil
	}
	broker.table.markBusy(address)
	if _, err := broker.runners.release(own, address, bind.SandboxID); err != nil {
		var releaseRefusal *runnerError
		if !errors.As(err, &releaseRefusal) || (releaseRefusal.Status != http.StatusNotFound && releaseRefusal.Status != http.StatusGone) {
			broker.logger.Warn("bind outcome unknown and the runner not released", "pool", pool, "runner", address.Host, "sandbox", bind.SandboxID)
			return nil, false, newAPIError(502, "UPSTREAM_UNCLEAR", "a runner may hold the new sandbox, its bind did not answer; repeat the create (the workspace key finds it)")
		}
	}
	return nil, true, nil
}

// restoreStateOf answers the sandbox's restoreState, always one of none | running | done (PHP refuses an answer
// without it). A runner that does not report it yet: its restored flag means a restore began (running, the
// client waits), no flag means none.
func restoreStateOf(view RunnerSandbox) string {
	switch view.RestoreState {
	case "none", "running", "done":
		return view.RestoreState
	}
	if view.Restored != nil && *view.Restored {
		return "running"
	}
	return "none"
}

// createAnswer: the create answer of the control plane.
func (broker *Broker) createAnswer(request *http.Request, entry *SandboxEntry, created bool, token string, tokenExpires time.Time) map[string]any {
	answer := map[string]any{
		"sandboxId": entry.SandboxID, "created": created, "state": "ready", "url": broker.sandboxURL(request, entry.SandboxID),
		"token": token, "tokenExpiresAt": tokenExpires.UTC().Format(time.RFC3339), "createdAt": entry.View.CreatedAt,
		"expiresAt": entry.View.ExpiresAt, "idleTimeoutSeconds": entry.View.IdleTimeoutSeconds, "pool": entry.Pool,
		"workspaceKey": entry.View.WorkspaceKey, "workspace": "/workspace", "limits": nonNilMap(entry.Limits),
		"runner": runnerInfoView(entry.Info),
	}
	answer["restoreState"] = restoreStateOf(entry.View)
	if entry.View.UID != nil {
		answer["uid"] = *entry.View.UID
	}
	return answer
}

func runnerInfoView(info RunnerInfo) map[string]any {
	capabilities := map[string]bool{"drive": false, "fuse": false, "transfer": false}
	for name, value := range info.Capabilities {
		capabilities[name] = value
	}
	apiVersionValue := info.APIVersion
	if apiVersionValue == "" {
		apiVersionValue = apiVersion
	}
	return map[string]any{"apiVersion": apiVersionValue, "contractVersion": info.ContractVersion, "toolkit": info.Toolkit,
		"imageConfigHash": info.ImageConfigHash, "capabilities": capabilities}
}

func nonNilMap[V any](value map[string]V) map[string]V {
	if value == nil {
		return map[string]V{}
	}
	return value
}

// sandboxView: one entry of GET /v1/sandboxes (and the answer of GET and PATCH /v1/sandboxes/{id}).
func sandboxView(entry *SandboxEntry) map[string]any {
	view := map[string]any{
		"sandboxId": entry.SandboxID, "workspaceKey": entry.View.WorkspaceKey, "state": entry.state(), "pool": entry.Pool,
		"createdAt": entry.View.CreatedAt, "lastActivityAt": entry.View.LastActivityAt, "expiresAt": entry.View.ExpiresAt,
		"idleTimeoutSeconds": entry.View.IdleTimeoutSeconds, "runningExecs": entry.View.RunningExecs,
		"memory": nonNilMap(entry.View.Memory), "disk": nonNilMap(entry.View.Disk), "metadata": nonNilMap(entry.View.Metadata),
	}
	view["restoreState"] = restoreStateOf(entry.View)
	return view
}

func (broker *Broker) listSandboxes(writer http.ResponseWriter, request *http.Request, _ map[string]string, key *APIKey) {
	query := request.URL.Query()
	limit := defaultListLimit
	if value := query.Get("limit"); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil || parsed < 1 || parsed > maxListLimit {
			writeAPIError(writer, request, newAPIError(400, "INVALID_BODY", "limit is 1-200"))
			return
		}
		limit = parsed
	}
	after := ""
	if cursor := query.Get("cursor"); cursor != "" {
		decoded, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil {
			writeAPIError(writer, request, newAPIError(400, "INVALID_BODY", "cursor is not one of ours"))
			return
		}
		after = string(decoded)
	}
	workspaceKey := query.Get("workspaceKey")
	entries := broker.tenantSandboxes(key.tenant.ID)
	views := []map[string]any{}
	answer := map[string]any{}
	for _, entry := range entries {
		if entry.SandboxID <= after || (workspaceKey != "" && entry.View.WorkspaceKey != workspaceKey) {
			continue
		}
		if len(views) == limit {
			answer["nextCursor"] = base64.RawURLEncoding.EncodeToString([]byte(views[len(views)-1]["sandboxId"].(string)))
			break
		}
		views = append(views, sandboxView(entry))
	}
	answer["sandboxes"] = views
	writeJSON(writer, http.StatusOK, answer)
}

func (broker *Broker) getSandbox(writer http.ResponseWriter, request *http.Request, params map[string]string, key *APIKey) {
	entry, err := broker.ownSandbox(request.Context(), key, params["id"])
	if err != nil {
		writeAPIError(writer, request, err)
		return
	}
	// restoreState moves within a poll interval (a client waits for done): read it from the runner
	fresh, gone := broker.freshEntry(request.Context(), entry)
	if gone {
		writeAPIError(writer, request, newAPIError(410, "SANDBOX_GONE", "the sandbox is gone (released, expired or its pod was lost)"))
		return
	}
	writeJSON(writer, http.StatusOK, sandboxView(fresh))
}

// runnerRefusal maps a runner's refusal on a sandbox route to the client's answer: a lost sandbox is 410; like the
// edge, 503 UNAVAILABLE only when nothing reached the runner, 502 UPSTREAM_UNCLEAR when the call went out and its
// answer did not come.
func (broker *Broker) runnerRefusal(ctx context.Context, sandboxID string, err error) *apiError {
	var refusal *runnerError
	if errors.As(err, &refusal) {
		if refusal.Code == "RUNNER_ANSWER_TOO_LARGE" {
			return newAPIError(502, refusal.Code, refusal.Message)
		}
		if refusal.Status == http.StatusGone {
			// the runner released this sandbox (it never moves between pods): no poll needed
			broker.table.remove(sandboxID)
			return newAPIError(410, "SANDBOX_GONE", "the sandbox is gone (released, expired or its pod was lost)")
		}
		if refusal.Status == http.StatusNotFound || refusal.Status == 0 {
			broker.table.refresh(ctx)
			if broker.table.sandbox(sandboxID) == nil {
				return newAPIError(410, "SANDBOX_GONE", "the sandbox is gone (released, expired or its pod was lost)")
			}
			if refusal.Status == 0 && !refusal.dial {
				return newAPIError(502, "UPSTREAM_UNCLEAR", "the call reached the sandbox's runner, its answer did not arrive; the outcome is unknown")
			}
			return newAPIError(503, "UNAVAILABLE", "the sandbox's runner could not be reached; nothing was sent").header("Retry-After", "1")
		}
		if refusal.Status >= 400 && refusal.Status < 500 {
			apiErr := newAPIError(refusal.Status, refusal.Code, refusal.Message)
			return apiErr
		}
	}
	return newAPIError(503, "UNAVAILABLE", "the sandbox's runner refused the call").header("Retry-After", "1")
}

// patchSandbox: PATCH /v1/sandboxes/{id}. A PATCH that changes the ledger (a longer lifetime) writes it first and
// sends the runner the new receipt; one that only extends the lifetime and/or sets the idle timeout is coalesced with
// the sandbox's other such PATCHes into one ledger write per window (expiryWindow, 10 s) and answered after it.
// Metadata and the idle timeout alone are no ledger fields: they go to the runner without a write.
func (broker *Broker) patchSandbox(writer http.ResponseWriter, request *http.Request, params map[string]string, key *APIKey) {
	var body patchSandboxRequest
	if err := decodeJSONBody(writer, request, controlBodyLimit, &body); err != nil {
		writeAPIError(writer, request, err)
		return
	}
	tenant := key.tenant
	if body.IdleTimeoutSeconds != nil && (*body.IdleTimeoutSeconds < 60 || *body.IdleTimeoutSeconds > tenant.Limits.MaxIdleSeconds) {
		writeAPIError(writer, request, limitError("idleTimeoutSeconds", int64(tenant.Limits.MaxIdleSeconds)))
		return
	}
	if body.ExtendLifetimeSeconds != nil && *body.ExtendLifetimeSeconds < 1 {
		writeAPIError(writer, request, limitError("extendLifetimeSeconds", int64(tenant.Limits.MaxLifetimeSeconds)))
		return
	}
	if body.Metadata != nil {
		if err := validateMetadata(body.Metadata); err != nil {
			writeAPIError(writer, request, err)
			return
		}
	}
	if body.ExtendLifetimeSeconds != nil && body.Metadata == nil {
		if _, apiErr := broker.ownSandbox(request.Context(), key, params["id"]); apiErr != nil {
			writeAPIError(writer, request, apiErr)
			return
		}
		change := &expiryChange{extendSeconds: *body.ExtendLifetimeSeconds, idleSeconds: body.IdleTimeoutSeconds,
			maxLifetime: tenant.Limits.MaxLifetimeSeconds}
		broker.coalesceExpiry(request.Context(), tenant, params["id"], change)
		if request.Context().Err() != nil {
			return
		}
		if change.result != nil {
			writeAPIError(writer, request, change.result)
			return
		}
		if change.entry == nil {
			writeAPIError(writer, request, newAPIError(410, "SANDBOX_GONE", "the sandbox was released"))
			return
		}
		writeJSON(writer, http.StatusOK, sandboxView(change.entry))
		return
	}

	unlock, lockErr := broker.locks.acquire(request.Context(), sandboxLockKey(params["id"]))
	if lockErr != nil {
		return
	}
	defer unlock()
	entry, apiErr := broker.ownSandbox(request.Context(), key, params["id"])
	if apiErr != nil {
		writeAPIError(writer, request, apiErr)
		return
	}
	patch := &patchRequest{IdleTimeoutSeconds: body.IdleTimeoutSeconds}
	if body.Metadata != nil {
		patch.Metadata = &body.Metadata
	}
	var view *RunnerSandbox
	var err error
	if body.ExtendLifetimeSeconds != nil {
		created, expires := parseTime(entry.View.CreatedAt), parseTime(entry.View.ExpiresAt)
		newExpires := expires.Add(time.Duration(*body.ExtendLifetimeSeconds) * time.Second)
		if created.IsZero() || expires.IsZero() || newExpires.Sub(created) > time.Duration(tenant.Limits.MaxLifetimeSeconds)*time.Second {
			writeAPIError(writer, request, limitError("extendLifetimeSeconds", int64(tenant.Limits.MaxLifetimeSeconds)))
			return
		}
		endTouch := broker.ledger.beginTouch(entry.SandboxID)
		defer endTouch()
		updated, ledgerErr := broker.ledger.update(request.Context(), tenant.ID, entry.SandboxID, func(ledgerEntry *LedgerEntry) {
			ledgerEntry.ExpiresAt = newExpires.UTC().Format(time.RFC3339)
		})
		if ledgerErr != nil {
			writeAPIError(writer, request, ledgerFailure(ledgerErr))
			return
		}
		view, err = broker.sendReceipt(request.Context(), tenant.ID, updated, entry.Runner, patch)
	} else {
		view, err = broker.runners.patch(request.Context(), entry.Runner, entry.SandboxID, patch)
	}
	if err != nil {
		writeAPIError(writer, request, broker.runnerRefusal(request.Context(), entry.SandboxID, err))
		return
	}
	if view.SandboxID == entry.SandboxID {
		entry.View = *view
		if view.Limits != nil {
			entry.Limits = view.Limits
		}
		broker.table.put(entry)
	}
	if fresh := broker.table.sandbox(entry.SandboxID); fresh != nil {
		entry = fresh
	}
	writeJSON(writer, http.StatusOK, sandboxView(entry))
}

// deleteSandbox: DELETE /v1/sandboxes/{id}. The tombstone is written first (never refused for budget: it waits), then
// the runner releases the sandbox. A runner that does not answer owes the release: the next poll sends it again.
func (broker *Broker) deleteSandbox(writer http.ResponseWriter, request *http.Request, params map[string]string, key *APIKey) {
	unlock, lockErr := broker.locks.acquire(request.Context(), sandboxLockKey(params["id"]))
	if lockErr != nil {
		return
	}
	defer unlock()
	entry, apiErr := broker.ownSandbox(request.Context(), key, params["id"])
	if apiErr != nil {
		writeAPIError(writer, request, apiErr)
		return
	}
	started := time.Now()
	endTouch := broker.ledger.beginTouch(entry.SandboxID)
	defer endTouch()
	identity := entry.Runner.Identity
	if _, err := broker.ledger.release(request.Context(), key.tenant.ID, entry.SandboxID, &identity); err != nil {
		writeAPIError(writer, request, ledgerFailure(err))
		return
	}
	broker.table.remove(entry.SandboxID)
	broker.releasedMutex.Lock()
	broker.released[entry.SandboxID] = releasedSandbox{tenant: key.tenant.ID, at: time.Now()}
	broker.releasedMutex.Unlock()
	broker.lifecycle(request, "released", entry)
	_, err := broker.runners.release(context.WithoutCancel(request.Context()), entry.Runner, entry.SandboxID)
	if err != nil {
		var refusal *runnerError
		if errors.As(err, &refusal) && (refusal.Status == http.StatusNotFound || refusal.Status == http.StatusGone) {
			broker.table.acknowledgeRelease(entry.SandboxID)
			writeAPIError(writer, request, newAPIError(410, "SANDBOX_GONE", "the sandbox is gone"))
			return
		}
		writeAPIError(writer, request, broker.runnerRefusal(request.Context(), entry.SandboxID, err))
		return
	}
	broker.table.acknowledgeRelease(entry.SandboxID)
	writeJSON(writer, http.StatusOK, map[string]any{"released": true, "durationMs": time.Since(started).Milliseconds()})
}

// mintSandboxToken: POST /v1/sandboxes/{id}/token. revokeOlder writes generation + 1 and revokedBefore into the ledger
// first, then sends the runner the new generation with its receipt (and a transfer token of that generation).
func (broker *Broker) mintSandboxToken(writer http.ResponseWriter, request *http.Request, params map[string]string, key *APIKey) {
	unlock, lockErr := broker.locks.acquire(request.Context(), sandboxLockKey(params["id"]))
	if lockErr != nil {
		return
	}
	defer unlock()
	entry, apiErr := broker.ownSandbox(request.Context(), key, params["id"])
	if apiErr != nil {
		writeAPIError(writer, request, apiErr)
		return
	}
	var body tokenRequest
	if request.ContentLength != 0 {
		if err := decodeJSONBody(writer, request, controlBodyLimit, &body); err != nil {
			writeAPIError(writer, request, err)
			return
		}
	}
	scopes := []string{"exec", "files", "drive"}
	if body.Scope != nil {
		if len(body.Scope) == 1 && body.Scope[0] == "read" {
			scopes = []string{"read"}
		} else {
			seen := map[string]bool{}
			scopes = nil
			for _, scope := range body.Scope {
				if !dataScopes[scope] || seen[scope] {
					writeAPIError(writer, request, newAPIError(400, "INVALID_BODY", `scope is a subset of ["exec","files","drive"] or exactly ["read"]`))
					return
				}
				seen[scope] = true
				scopes = append(scopes, scope)
			}
			if len(scopes) == 0 {
				writeAPIError(writer, request, newAPIError(400, "INVALID_BODY", "scope must not be empty"))
				return
			}
		}
	}
	expires, err := tokenLifetime(key.tenant, body.TTLSeconds, broker.now(), parseTime(entry.View.ExpiresAt))
	if err != nil {
		writeAPIError(writer, request, err)
		return
	}
	if body.RevokeOlder {
		endTouch := broker.ledger.beginTouch(entry.SandboxID)
		defer endTouch()
		updated, ledgerErr := broker.ledger.update(request.Context(), key.tenant.ID, entry.SandboxID, func(ledgerEntry *LedgerEntry) {
			ledgerEntry.Generation++
			ledgerEntry.RevokedBefore = ledgerEntry.Generation
		})
		if ledgerErr != nil {
			writeAPIError(writer, request, ledgerFailure(ledgerErr))
			return
		}
		view, err := broker.sendReceipt(request.Context(), key.tenant.ID, updated, entry.Runner, &patchRequest{})
		if err != nil {
			writeAPIError(writer, request, broker.runnerRefusal(request.Context(), entry.SandboxID, err))
			return
		}
		if view.SandboxID == entry.SandboxID {
			entry.View = *view
		}
		entry.View.Generation = updated.Generation
		broker.table.put(entry)
	}
	writeJSON(writer, http.StatusOK, map[string]any{"token": broker.mintData(entry, scopes, expires),
		"tokenExpiresAt": expires.UTC().Format(time.RFC3339), "generation": entry.View.Generation})
}

// tenantSandboxes answers a tenant's live bindings with their runner's view (the ledger's fields where no runner
// confirmed one yet), sorted by id.
func (broker *Broker) tenantSandboxes(tenant string) []*SandboxEntry {
	var result []*SandboxEntry
	for _, binding := range broker.ledger.entries(tenant) {
		if entry := broker.table.sandbox(binding.SandboxID); entry != nil && entry.Tenant == tenant {
			result = append(result, entry)
			continue
		}
		result = append(result, &SandboxEntry{SandboxID: binding.SandboxID, Tenant: tenant, Pool: binding.Pool,
			View: RunnerSandbox{SandboxID: binding.SandboxID, Tenant: tenant, WorkspaceKey: binding.WorkspaceKey,
				Generation: binding.Generation, ExpiresAt: binding.ExpiresAt}})
	}
	return result
}

func (broker *Broker) inspectSandbox(kind string) keyHandler {
	runnerKind := kind
	if kind == "history" {
		runnerKind = "execs"
	}
	return func(writer http.ResponseWriter, request *http.Request, params map[string]string, key *APIKey) {
		entry, apiErr := broker.ownSandbox(request.Context(), key, params["id"])
		if apiErr != nil {
			writeAPIError(writer, request, apiErr)
			return
		}
		query := url.Values{}
		if limit := request.URL.Query().Get("limit"); limit != "" {
			parsed, err := strconv.Atoi(limit)
			if err != nil || parsed < 1 || parsed > 1000 {
				writeAPIError(writer, request, newAPIError(400, "INVALID_BODY", "limit is 1-1000"))
				return
			}
			query.Set("limit", strconv.Itoa(parsed))
		}
		answer, err := broker.runners.inspect(request.Context(), entry.Runner, entry.SandboxID, runnerKind, query)
		if err != nil {
			writeAPIError(writer, request, broker.runnerRefusal(request.Context(), entry.SandboxID, err))
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		writer.Header().Set("Cache-Control", "no-store")
		writer.WriteHeader(http.StatusOK)
		writer.Write(answer)
	}
}

func (broker *Broker) listPools(writer http.ResponseWriter, request *http.Request, _ map[string]string, key *APIKey) {
	pools := []map[string]any{}
	for _, name := range key.tenant.Pools {
		view := broker.table.poolView(name, key.tenant.file.Pools[name])
		entry := map[string]any{"name": name, "total": view.Total, "idle": view.Idle, "runtimeClass": view.RuntimeClass,
			"limits": nonNilMap(view.Limits)}
		if view.Runner != nil {
			entry["runner"] = runnerInfoView(*view.Runner)
		} else {
			entry["runner"] = map[string]any{}
		}
		pools = append(pools, entry)
	}
	writeJSON(writer, http.StatusOK, map[string]any{"pools": pools})
}

func (broker *Broker) describeKey(writer http.ResponseWriter, _ *http.Request, _ map[string]string, key *APIKey) {
	tenant := key.tenant
	writeJSON(writer, http.StatusOK, map[string]any{
		"tenant": tenant.ID, "keyId": key.ID, "scopes": key.Scopes, "pools": tenant.Pools,
		"quota": map[string]any{"liveSandboxes": tenant.Quota.LiveSandboxes, "createPerMinute": tenant.Quota.CreatePerMinute,
			"controlPerMinute": tenant.Quota.ControlPerMinute, "dataPerMinute": tenant.Quota.DataPerMinute},
		"limits": map[string]any{"maxLifetimeSeconds": tenant.Limits.MaxLifetimeSeconds, "maxIdleSeconds": tenant.Limits.MaxIdleSeconds,
			"maxExecSeconds": tenant.Limits.MaxExecSeconds, "maxTokenTtlSeconds": tenant.Limits.MaxTokenTTLSeconds,
			"memoryBytes": tenant.Limits.MemoryBytes, "workspaceBytes": tenant.Limits.WorkspaceBytes},
		"usage": map[string]any{"liveSandboxes": broker.ledger.countLive(tenant.ID)},
	})
}

// lifecycle writes an audit line for created / released.
func (broker *Broker) lifecycle(request *http.Request, event string, entry *SandboxEntry) {
	call := auditOf(request)
	record := &auditRecord{Kind: "lifecycle", Event: event, RequestID: call.RequestID, Role: "api", Tenant: entry.Tenant,
		KeyID: call.KeyID, SandboxID: entry.SandboxID, Pool: entry.Pool, Method: request.Method, Route: call.Route}
	broker.audit.write(record)
}

func parseTime(value string) time.Time {
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}
	}
	return parsed
}

func (broker *Broker) serveOpenAPI(writer http.ResponseWriter, request *http.Request, _ map[string]string) {
	document := openAPIDocument()
	server := broker.config.PublicURL
	if server == "" {
		server = "/"
	}
	document["servers"] = []map[string]any{{"url": server}}
	writer.Header().Set("Content-Type", "application/json")
	writer.Header().Set("Access-Control-Allow-Origin", "*")
	encoder := json.NewEncoder(writer)
	encoder.SetEscapeHTML(false)
	encoder.Encode(document)
}

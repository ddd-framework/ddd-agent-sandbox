package main

// The internal port of service mode (README "Service mode"): bind, status, release, PATCH, the administration
// reads and /metrics, for the broker only. Every route but /healthz needs a broker token: the status route one of
// audience sandbox-status or sandbox-internal, every other route sandbox-internal; an internal token bound to another
// runner (rk, boot) is refused, one without binding only under RUNNER_REQUIRE_BOUND_TOKENS=1 (identity.go).

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var (
	sandboxIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	tenantPattern    = regexp.MustCompile(`^[a-z0-9-]{2,40}$`)
)

// InternalHandler answers the handler of RUNNER_INTERNAL_PORT.
func InternalHandler(runner *Runner) http.Handler {
	api := &API{runner: runner, service: true}
	mux := http.NewServeMux()
	// the probes carry no token: /healthz answers as on PORT in direct mode
	mux.HandleFunc("GET /healthz", api.health)
	// the status route: a status token (the broker's polls, before it knows this runner's key) or an internal one
	mux.HandleFunc("GET /internal/v1/status", api.statusGuard(api.status))
	routes := map[string]http.HandlerFunc{
		"POST /internal/v1/bind":                          api.bind,
		"POST /internal/v1/sandboxes/{id}/release":        api.releaseSandbox,
		"PATCH /internal/v1/sandboxes/{id}":               api.patchSandbox,
		"GET /internal/v1/sessions":                       api.listSessions,
		"GET /internal/v1/sandboxes/{id}/processes":       api.listProcesses,
		"GET /internal/v1/sandboxes/{id}/execs":           api.listExecs,
		"GET /internal/v1/sandboxes/{id}/events":          api.listEvents,
		"GET /internal/v1/sandboxes/{id}/disk":            api.readDisk,
		"GET /internal/v1/sandboxes/{id}/files":           api.listFiles,
		"GET /internal/v1/sandboxes/{id}/files/{path...}": api.readFile,
		"GET /metrics": api.metricsText,
	}
	for pattern, handler := range routes {
		mux.HandleFunc(pattern, api.internalGuard(handler))
	}
	mux.HandleFunc("/", func(writer http.ResponseWriter, _ *http.Request) {
		writeError(writer, http.StatusNotFound, "ROUTE_NOT_FOUND", "no such route")
	})
	return mux
}

// internalGuard: a broker token with audience sandbox-internal (signature, key id, expiry; same work on every refusal),
// bound to this runner.
func (api *API) internalGuard(next http.HandlerFunc) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		if _, refusal := api.runner.auth.verifyBound(bearerToken(request), AudienceInternal, api.runner.config.AuthIssuer, time.Now()); refusal != nil {
			api.runner.metrics.tokenRefused(refusal.metricReason())
			writeAuthError(writer, refusal)
			return
		}
		next(writer, request)
	}
}

// statusGuard: a token of audience sandbox-status, or an internal token bound to this runner.
func (api *API) statusGuard(next http.HandlerFunc) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		auth, issuer, token := api.runner.auth, api.runner.config.AuthIssuer, bearerToken(request)
		_, refusal := auth.verify(token, AudienceStatus, issuer, time.Now())
		if refusal != nil {
			_, refusal = auth.verifyBound(token, AudienceInternal, issuer, time.Now())
		}
		if refusal != nil {
			api.runner.metrics.tokenRefused(refusal.metricReason())
			writeAuthError(writer, refusal)
			return
		}
		next(writer, request)
	}
}

// bindTransfer: the transfer role's address (url, or endpoint) and the sandbox's transfer token.
type bindTransfer struct {
	URL      string `json:"url,omitempty"`
	Endpoint string `json:"endpoint,omitempty"`
	Token    string `json:"token"`
}

func (transfer *bindTransfer) address() string {
	if transfer.URL != "" {
		return transfer.URL
	}
	return transfer.Endpoint
}

// bindNetwork: version 1 knows only mode none (D11).
type bindNetwork struct {
	Mode string `json:"mode"`
}

type bindRequest struct {
	SandboxID          string            `json:"sandboxId"`
	Tenant             string            `json:"tenant"`
	WorkspaceKey       string            `json:"workspaceKey"`
	Env                map[string]string `json:"env,omitempty"`
	Generation         int64             `json:"generation,omitempty"`
	IdleTimeoutSeconds int               `json:"idleTimeoutSeconds,omitempty"`
	MaxLifetimeSeconds int               `json:"maxLifetimeSeconds,omitempty"`
	ExpiresAt          *time.Time        `json:"expiresAt,omitempty"`
	Limits             *SandboxLimits    `json:"limits,omitempty"`
	Transfer           *bindTransfer     `json:"transfer,omitempty"`
	Network            *bindNetwork      `json:"network,omitempty"`
	Metadata           map[string]string `json:"metadata,omitempty"`
	// Receipt: version 1 of the binding in the broker's ledger (required under RUNNER_REQUIRE_BOUND_TOKENS=1)
	Receipt string `json:"receipt,omitempty"`
}

// bind: POST /internal/v1/bind. Atomic: of two concurrent binds one gets 201, the other 503 RUNNER_BUSY. A bind
// that repeats the bound sandbox (same id, tenant, key) answers 200 with created false, so a broker may retry.
func (api *API) bind(writer http.ResponseWriter, request *http.Request) {
	var body bindRequest
	if !decodeJSON(writer, request, &body, 256<<10, "body must be JSON {sandboxId, tenant, workspaceKey, env?, generation?, idleTimeoutSeconds?, maxLifetimeSeconds?, limits?, transfer?, metadata?}") {
		return
	}
	switch {
	case !sandboxIDPattern.MatchString(body.SandboxID):
		writeError(writer, http.StatusBadRequest, "INVALID_BODY", "sandboxId must match [A-Za-z0-9_-]{1,64}")
		return
	case !tenantPattern.MatchString(body.Tenant):
		writeError(writer, http.StatusBadRequest, "INVALID_BODY", "tenant must match [a-z0-9-]{2,40}")
		return
	case body.WorkspaceKey == "" || len(body.WorkspaceKey) > 256:
		writeError(writer, http.StatusBadRequest, "INVALID_WORKSPACE_KEY", "workspaceKey is required (at most 256 characters)")
		return
	case len(body.Metadata) > 16:
		writeError(writer, http.StatusBadRequest, "INVALID_BODY", "metadata holds at most 16 keys")
		return
	case body.Network != nil && body.Network.Mode != "none":
		writeError(writer, http.StatusBadRequest, "INVALID_BODY", "network.mode must be none")
		return
	}
	for name, value := range body.Env {
		if !ValidEnvName(name) || strings.ContainsRune(value, 0) {
			writeError(writer, http.StatusBadRequest, "INVALID_ENV", "env names must be plain identifiers; BASH_ENV, ENV, HOME, PATH, LD_* and similar are refused")
			return
		}
	}
	limits := SandboxLimits{}
	if body.Limits != nil {
		limits = *body.Limits
	}
	if body.IdleTimeoutSeconds < 0 || body.MaxLifetimeSeconds < 0 || body.Generation < 0 || limits.MemoryBytes < 0 ||
		limits.WorkspaceBytes < 0 || limits.MaxExecSeconds < 0 {
		writeError(writer, http.StatusBadRequest, "INVALID_LIMITS", "timeouts, limits and generation must not be negative")
		return
	}
	var transfer *transferClient
	if body.Transfer != nil {
		var err error
		transfer, err = newTransferClient(Config{TransferProxyURL: body.Transfer.address(), TransferProxyToken: body.Transfer.Token})
		if err != nil || transfer == nil || body.Transfer.Token == "" {
			writeError(writer, http.StatusBadRequest, "INVALID_BODY", "transfer needs a url http://host:port and a token")
			return
		}
	}
	base := api.runner.config
	idle := clampSeconds(body.IdleTimeoutSeconds, base.ServiceIdle, base.ServiceMaxIdle)
	lifetime := clampSeconds(body.MaxLifetimeSeconds, base.ServiceLifetime, base.ServiceMaxLifetime)
	now := time.Now()
	if body.ExpiresAt != nil {
		if !body.ExpiresAt.After(now) {
			writeError(writer, http.StatusBadRequest, "INVALID_LIMITS", "expiresAt must lie in the future")
			return
		}
		lifetime = min(body.ExpiresAt.Sub(now), base.ServiceMaxLifetime)
	}
	binding := &serviceBinding{SandboxID: body.SandboxID, Tenant: body.Tenant, Limits: limits, created: now,
		generation: body.Generation, idle: idle, deadline: now.Add(lifetime), metadata: body.Metadata}
	if body.Receipt != "" || api.runner.auth.requireBound {
		if body.Receipt == "" {
			writeAuthError(writer, errReceiptRequired)
			return
		}
		expect := receiptExpect{sandboxID: body.SandboxID, tenant: body.Tenant, workspaceKey: body.WorkspaceKey, deadline: body.ExpiresAt}
		if body.Generation > 0 {
			expect.generation = &body.Generation
		}
		claims, refusal := api.runner.checkReceipt(body.Receipt, expect)
		if refusal != nil {
			writeAuthError(writer, refusal)
			return
		}
		binding.receipt, binding.receiptVersion = body.Receipt, claims.Version
	}
	// the repeat of the bound sandbox is recognised inside the claim, under its lock: only a busy binding answers 200,
	// one in its release is refused like any other bind
	session, created, err := api.runner.claim(claimSpec{workspaceKey: body.WorkspaceKey, environment: body.Env, service: binding,
		limits: limits, transfer: transfer})
	if err == nil && !created {
		writeJSON(writer, http.StatusOK, api.bindAnswer(session, false))
		return
	}
	if err != nil {
		code := "RUNNER_BUSY"
		switch {
		case errors.Is(err, ErrRunnerBroken):
			code = "RUNNER_BROKEN"
		case errors.Is(err, ErrRunnerDraining):
			code = "RUNNER_DRAINING"
		}
		api.runner.metrics.bindRefused(code)
		writer.Header().Set("Retry-After", "2")
		writeError(writer, http.StatusServiceUnavailable, code, "this runner takes no bind now")
		return
	}
	api.runner.metrics.bound()
	session.history.event(EventSessionClaimed, "bind: tenant "+body.Tenant)
	api.runner.logger.Info("sandbox bound", "sandbox", session.ID, "tenant", body.Tenant, "uid", session.UID,
		"workspaceKey", session.WorkspaceKey, "generation", body.Generation, "idleSeconds", int(idle.Seconds()),
		"lifetimeSeconds", int(lifetime.Seconds()), "transfer", transfer != nil)
	writeJSON(writer, http.StatusCreated, api.bindAnswer(session, true))
}

// clampSeconds: 0 → fallback, else at most ceiling.
func clampSeconds(seconds int, fallback, ceiling time.Duration) time.Duration {
	if seconds == 0 {
		return fallback
	}
	return min(time.Duration(seconds)*time.Second, ceiling)
}

func (api *API) bindAnswer(session *Session, created bool) map[string]any {
	config, transfer := session.config, session.currentTransfer()
	lifetime := session.service.lifetime()
	return map[string]any{
		"sandboxId": session.ID, "created": created, "state": "ready", "uid": session.UID,
		"workspace": config.Workspace, "createdAt": session.created.UTC(), "expiresAt": lifetime.deadline.UTC(),
		"idleTimeoutSeconds": int(lifetime.idle.Seconds()), "generation": lifetime.generation,
		"restoreState": session.service.restoreState(), "limits": effectiveLimits(config), "runner": api.runnerFacts(transfer),
	}
}

// effectiveLimits are the limits a configuration applies (the pod's, or a bound sandbox's).
func effectiveLimits(config Config) map[string]any {
	return map[string]any{"memoryBytes": config.MemoryLimitBytes, "workspaceBytes": config.QuotaBytes,
		"maxExecSeconds": int(config.MaxTimeout.Seconds()), "maxJobSeconds": int(config.MaxJobTimeout.Seconds()),
		"defaultExecSeconds": int(config.DefaultTimeout.Seconds()), "defaultJobSeconds": int(config.DefaultJobTimeout.Seconds()),
		"maxShells": config.MaxShells, "maxJobs": config.MaxJobs, "maxFileBytes": config.MaxFileBytes}
}

func (api *API) runnerFacts(transfer *transferClient) map[string]any {
	return map[string]any{"apiVersion": "v1", "contractVersion": contractVersion, "apiMode": api.runner.config.APIMode,
		"toolkit": readImageFact(toolkitFile, "unknown"), "imageConfigHash": readImageFact(imageConfigHashFile, ""),
		"capabilities": map[string]bool{"drive": true, "fuse": api.runner.privileged && api.runner.config.DriveFuse, "transfer": transfer != nil}}
}

// sandboxView is the runner's account of its sandbox (status, PATCH): cheap reads only, the broker asks every 2 s.
// memory is measured now (cgroup or RSS sum); disk only where statfs stands in for the walk.
func (api *API) sandboxView(session *Session, config Config) map[string]any {
	binding := session.service
	lifetime := binding.lifetime()
	lastActivity := time.Unix(0, session.lastActivity.Load())
	session.mutex.Lock()
	runningJobs := 0
	for _, job := range session.jobs {
		if job.Running() {
			runningJobs++
		}
	}
	session.mutex.Unlock()
	memory := map[string]any{"limitBytes": config.MemoryLimitBytes, "peakBytes": session.memoryPeak.Load()}
	if session.memoryMeasure != nil && api.runner.memory.mode != MemoryOff {
		if used, err := session.memoryMeasure(); err == nil {
			memory["usedBytes"] = used
		}
	}
	view := map[string]any{
		"sandboxId": session.ID, "tenant": binding.Tenant, "workspaceKey": session.WorkspaceKey,
		"createdAt": session.created.UTC(), "lastActivityAt": lastActivity.UTC(), "expiresAt": lifetime.deadline.UTC(),
		"idleTimeoutSeconds": int(lifetime.idle.Seconds()), "idleExpiresAt": lastActivity.Add(lifetime.idle).UTC(),
		"generation": lifetime.generation, "restoreState": binding.restoreState(),
		"runningExecs": int(session.activeExecs.Load()), "runningJobs": runningJobs,
		"memory": memory, "metadata": lifetime.metadata, "limits": effectiveLimits(config),
	}
	if api.runner.quotaMountsOwn {
		view["disk"] = map[string]any{"usedBytes": session.statfsUsage(), "limitBytes": config.QuotaBytes, "measure": "statfs"}
	}
	if receipt, version := binding.heldReceipt(); receipt != "" {
		view["receipt"], view["receiptVersion"] = receipt, version
	}
	return view
}

// status: GET /internal/v1/status, the runner's account for the broker's table: state, the bound sandbox with its
// receipt, and the runner's identity (key, fingerprint, boot id), signed over the broker's nonce.
func (api *API) status(writer http.ResponseWriter, request *http.Request) {
	nonce, valid := statusNonce(request)
	if !valid {
		writeError(writer, http.StatusBadRequest, "INVALID_NONCE", "nonce is the base64url of 32 random bytes")
		return
	}
	if nonce == "" && api.runner.auth.requireBound {
		writeError(writer, http.StatusBadRequest, "NONCE_REQUIRED", "a status poll carries a nonce (RUNNER_REQUIRE_BOUND_TOKENS=1)")
		return
	}
	api.runner.mutex.Lock()
	state, session, transfer := api.runner.stateLocked(), api.runner.session, api.runner.transfer
	draining, deadline := api.runner.draining, api.runner.drainDeadline
	if session != nil {
		transfer = session.transfer
	}
	api.runner.mutex.Unlock()
	identity := api.runner.auth.identity
	answer := map[string]any{"state": state, "draining": draining, "pod": podName(), "runner": api.runnerFacts(transfer),
		"limits": effectiveLimits(api.runner.config), "runnerKey": base64.RawURLEncoding.EncodeToString(identity.publicKey),
		"runnerKeyFingerprint": identity.fingerprint, "bootId": identity.bootID, "requireBoundTokens": api.runner.auth.requireBound,
		"measurement": api.runner.measurement}
	if draining {
		answer["drainingUntil"] = deadline.UTC()
	}
	if session != nil && session.service != nil {
		answer["sandbox"] = api.sandboxView(session, session.config)
	} else if session != nil {
		// a session of direct mode (mode both): the runner is taken, but by no sandbox
		answer["directSession"] = true
	}
	api.runner.writeSignedStatus(writer, nonce, answer)
}

// releaseSandbox: POST /internal/v1/sandboxes/{id}/release — kill, wipe, idle again.
func (api *API) releaseSandbox(writer http.ResponseWriter, request *http.Request) {
	id := request.PathValue("id")
	if _, refusal := api.runner.boundSandbox(id); refusal != nil {
		writeAuthError(writer, refusal)
		return
	}
	started := time.Now()
	err := api.runner.Release(id, "released")
	switch {
	case errors.Is(err, ErrSessionNotFound):
		writeAuthError(writer, errSandboxGone)
	case err != nil:
		writeError(writer, http.StatusInternalServerError, "WIPE_FAILED", "the runner could not wipe the sandbox and takes no further binds")
	default:
		writeJSON(writer, http.StatusOK, map[string]any{"released": true, "durationMs": time.Since(started).Milliseconds()})
	}
}

type patchRequest struct {
	IdleTimeoutSeconds    int               `json:"idleTimeoutSeconds,omitempty"`
	ExtendLifetimeSeconds int               `json:"extendLifetimeSeconds,omitempty"`
	ExpiresAt             *time.Time        `json:"expiresAt,omitempty"`
	Generation            *int64            `json:"generation,omitempty"`
	Metadata              map[string]string `json:"metadata,omitempty"`
	Transfer              *bindTransfer     `json:"transfer,omitempty"`
	// Receipt: the binding's new version in the broker's ledger; required with a new expiry or generation under
	// RUNNER_REQUIRE_BOUND_TOKENS=1; accepted only above the version held (409 RECEIPT_STALE)
	Receipt string `json:"receipt,omitempty"`
}

// patchSandbox: PATCH /internal/v1/sandboxes/{id} — idle timeout, a later deadline, a higher generation (revokes
// every token of an older one at once).
func (api *API) patchSandbox(writer http.ResponseWriter, request *http.Request) {
	session, refusal := api.runner.boundSandbox(request.PathValue("id"))
	if refusal != nil {
		writeAuthError(writer, refusal)
		return
	}
	var body patchRequest
	if !decodeJSON(writer, request, &body, 64<<10, "body must be JSON {idleTimeoutSeconds?, extendLifetimeSeconds?, expiresAt?, generation?, metadata?, transfer?}") {
		return
	}
	if body.IdleTimeoutSeconds < 0 || body.ExtendLifetimeSeconds < 0 || body.Generation != nil && *body.Generation < 0 {
		writeError(writer, http.StatusBadRequest, "INVALID_LIMITS", "timeouts and generation must not be negative")
		return
	}
	if len(body.Metadata) > 16 {
		writeError(writer, http.StatusBadRequest, "INVALID_BODY", "metadata holds at most 16 keys")
		return
	}
	var receiptVersion int64
	changesLedger := body.ExpiresAt != nil || body.ExtendLifetimeSeconds > 0 || body.Generation != nil
	if body.Receipt != "" || (changesLedger && api.runner.auth.requireBound) {
		if body.Receipt == "" {
			writeAuthError(writer, errReceiptRequired)
			return
		}
		claims, refusal := api.runner.checkReceipt(body.Receipt, receiptExpect{sandboxID: session.ID, tenant: session.service.Tenant,
			workspaceKey: session.WorkspaceKey, generation: body.Generation, deadline: body.ExpiresAt})
		if refusal != nil {
			writeAuthError(writer, refusal)
			return
		}
		if !session.service.receiptIsNewer(claims.Version) {
			api.runner.metrics.tokenRefused("RECEIPT_STALE")
			writeAuthError(writer, errReceiptStale)
			return
		}
		receiptVersion = claims.Version
	}
	base := api.runner.config
	change := bindingChange{extend: time.Duration(body.ExtendLifetimeSeconds) * time.Second, generation: body.Generation,
		metadata: body.Metadata}
	if body.IdleTimeoutSeconds > 0 {
		change.idle = clampSeconds(body.IdleTimeoutSeconds, base.ServiceIdle, base.ServiceMaxIdle)
	}
	if body.ExpiresAt != nil {
		change.deadline = *body.ExpiresAt
	}
	// lifetime and a new transfer token (the old one ends with the old deadline; the address stays unless one is
	// given) change together, and only while this very session is bound: a PATCH delayed past a release and a new
	// bind (even of the same id) answers 410 and changes nothing
	lifetime, err := api.runner.adjustSandbox(session, change, body.Transfer, base.ServiceMaxLifetime)
	switch {
	case errors.Is(err, ErrSessionNotFound):
		writeAuthError(writer, errSandboxGone)
		return
	case errors.Is(err, errStaleGeneration):
		writeError(writer, http.StatusConflict, "GENERATION_STALE", "the generation is below the sandbox's; the transfer was not replaced")
		return
	case err != nil:
		writeError(writer, http.StatusBadRequest, "INVALID_BODY", "transfer needs a token, and a url http://host:port when the bind had none")
		return
	}
	if receiptVersion > 0 {
		session.service.storeReceipt(body.Receipt, receiptVersion)
	}
	api.runner.logger.Info("sandbox adjusted", "sandbox", session.ID, "generation", lifetime.generation, "receiptVersion", receiptVersion,
		"idleSeconds", int(lifetime.idle.Seconds()), "expiresAt", lifetime.deadline.UTC(), "transfer", body.Transfer != nil)
	writeJSON(writer, http.StatusOK, api.sandboxView(session, session.config))
}

// ---------------------------------------------------------------------------------------------------------------------
// Metrics: state, binds, releases, refusals, exec durations, quota and memory events, release (wipe) time.

type runnerMetrics struct {
	binds         atomic.Int64
	execs         atomic.Int64
	execNanos     atomic.Int64
	releaseCount  atomic.Int64
	releaseNanos  atomic.Int64
	quotaEvents   atomic.Int64
	memoryEvents  atomic.Int64
	mutex         sync.Mutex
	bindRefusals  map[string]int64
	releases      map[string]int64
	tokenRefusals map[string]int64
}

func newRunnerMetrics() *runnerMetrics {
	return &runnerMetrics{bindRefusals: map[string]int64{}, releases: map[string]int64{}, tokenRefusals: map[string]int64{}}
}

func (metrics *runnerMetrics) bound() { metrics.binds.Add(1) }

func (metrics *runnerMetrics) bindRefused(code string) {
	metrics.mutex.Lock()
	metrics.bindRefusals[code]++
	metrics.mutex.Unlock()
}

func (metrics *runnerMetrics) tokenRefused(code string) {
	metrics.mutex.Lock()
	metrics.tokenRefusals[code]++
	metrics.mutex.Unlock()
}

func (metrics *runnerMetrics) execEnded(duration time.Duration) {
	metrics.execs.Add(1)
	metrics.execNanos.Add(int64(duration))
}

// released counts a release with its reason and duration (kill and wipe), and the session's quota and memory events.
func (metrics *runnerMetrics) released(reason string, duration time.Duration, session *Session) {
	metrics.releaseCount.Add(1)
	metrics.releaseNanos.Add(int64(duration))
	metrics.quotaEvents.Add(session.quotaGen.Load())
	metrics.memoryEvents.Add(session.memoryGen.Load())
	metrics.mutex.Lock()
	metrics.releases[reason]++
	metrics.mutex.Unlock()
}

// metricsText: GET /metrics in the Prometheus text format. No per-sandbox labels.
func (api *API) metricsText(writer http.ResponseWriter, _ *http.Request) {
	runner := api.runner
	metrics := runner.metrics
	runner.mutex.Lock()
	state, session := runner.stateLocked(), runner.session
	runner.mutex.Unlock()
	quota, memory := metrics.quotaEvents.Load(), metrics.memoryEvents.Load()
	if session != nil {
		quota += session.quotaGen.Load()
		memory += session.memoryGen.Load()
	}
	var out strings.Builder
	gauge := func(name, help string) { fmt.Fprintf(&out, "# HELP %s %s\n# TYPE %s gauge\n", name, help, name) }
	counter := func(name, help string) { fmt.Fprintf(&out, "# HELP %s %s\n# TYPE %s counter\n", name, help, name) }
	gauge("sandbox_runner_state", "1 for the runner's current state")
	for _, name := range []string{StateIdle, StateBusy, StateReleasing, StateDraining, StateBroken} {
		fmt.Fprintf(&out, "sandbox_runner_state{state=%q} %d\n", name, map[bool]int{true: 1}[name == state])
	}
	counter("sandbox_runner_binds_total", "binds taken")
	fmt.Fprintf(&out, "sandbox_runner_binds_total %d\n", metrics.binds.Load())
	counter("sandbox_runner_execs_total", "foreground execs ended")
	fmt.Fprintf(&out, "sandbox_runner_execs_total %d\n", metrics.execs.Load())
	counter("sandbox_runner_exec_seconds_total", "wall time of the ended foreground execs")
	fmt.Fprintf(&out, "sandbox_runner_exec_seconds_total %.3f\n", time.Duration(metrics.execNanos.Load()).Seconds())
	counter("sandbox_runner_release_seconds_total", "time of the releases (kill and wipe)")
	fmt.Fprintf(&out, "sandbox_runner_release_seconds_total %.3f\n", time.Duration(metrics.releaseNanos.Load()).Seconds())
	counter("sandbox_runner_quota_events_total", "workspace quota excesses")
	fmt.Fprintf(&out, "sandbox_runner_quota_events_total %d\n", quota)
	counter("sandbox_runner_memory_events_total", "memory limit excesses")
	fmt.Fprintf(&out, "sandbox_runner_memory_events_total %d\n", memory)
	metrics.mutex.Lock()
	labelled := []struct {
		name, help, label string
		values            map[string]int64
	}{
		{"sandbox_runner_releases_total", "releases by reason", "reason", metrics.releases},
		{"sandbox_runner_bind_refusals_total", "refused binds by code", "code", metrics.bindRefusals},
		{"sandbox_runner_token_refusals_total", "refused tokens by code", "code", metrics.tokenRefusals},
	}
	for _, family := range labelled {
		counter(family.name, family.help)
		keys := make([]string, 0, len(family.values))
		for key := range family.values {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			fmt.Fprintf(&out, "%s{%s=%q} %s\n", family.name, family.label, key, strconv.FormatInt(family.values[key], 10))
		}
	}
	metrics.mutex.Unlock()
	writer.Header().Set("Content-Type", "text/plain; version=0.0.4")
	writer.WriteHeader(http.StatusOK)
	writer.Write([]byte(out.String()))
}

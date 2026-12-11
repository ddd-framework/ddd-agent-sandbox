package main

// Ledger-backed operations of the api: receipts, the mapping of ledger failures to answers, the actions that follow a
// poll (tombstones, owed releases, receipts a runner missed), the coalescing of expiry-only PATCHes, and the bindings
// feed GET /internal/v1/bindings (live bindings and tombstones, status audience, ETag) the transfer role reads.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// DefaultExpiryCoalesceWindow: at most one ledger write per sandbox for expiry-only PATCHes in this window.
const DefaultExpiryCoalesceWindow = 10 * time.Second

// mintReceipt signs the ledger entry of a binding (audience sandbox-receipt); it ends at the sandbox's hard deadline.
func (broker *Broker) mintReceipt(tenant string, entry *LedgerEntry) (string, error) {
	return broker.keys.sign(AudienceReceipt, Claims{Subject: entry.SandboxID, Tenant: tenant, Gen: entry.Generation,
		ExpiresAt: entry.expires().Unix(), RunnerKey: entry.RunnerKeyFingerprint, Boot: entry.BootID, Pool: entry.Pool,
		WorkspaceKey: entry.WorkspaceKey, Version: entry.Version, Epoch: ledgerEpoch, RevokedBefore: entry.RevokedBefore,
		Scopes: []string{"receipt"}}, broker.now())
}

// verifyReceipt checks a receipt a runner returned.
func (broker *Broker) verifyReceipt(token string) (*Claims, error) {
	return broker.keys.verify(token, AudienceReceipt, broker.now())
}

// ledgerFailure maps a failed ledger mutation to the caller's answer (fail closed: nothing proceeds unrecorded).
func ledgerFailure(err error) *apiError {
	var budget *ledgerBudgetError
	switch {
	case errors.As(err, &budget):
		seconds := int(math.Ceil(budget.retryAfter.Seconds()))
		if seconds < 1 {
			seconds = 1
		}
		return newAPIError(429, "LEDGER_BUDGET", "the tenant's ledger write budget (limits.ledgerWriteBytesPerMinute) is spent for this minute").
			header("Retry-After", strconv.Itoa(seconds))
	case errors.Is(err, errShardTooLarge):
		return newAPIError(503, "CAPACITY_EXHAUSTED", "the tenant's binding ledger shard is full; release sandboxes (a release's tombstone takes room for 10 minutes)").
			header("Retry-After", capacityRetryAfter)
	case errors.Is(err, errLedgerNotLoaded):
		return newAPIError(503, "UNAVAILABLE", "the broker is starting (its binding ledger is not loaded); nothing was changed").
			header("Retry-After", capacityRetryAfter)
	case errors.Is(err, errLedgerEntryGone):
		return newAPIError(410, "SANDBOX_GONE", "the sandbox was released")
	default:
		return newAPIError(503, "LEDGER_UNAVAILABLE", "the binding ledger cannot be written; nothing was changed").
			header("Retry-After", capacityRetryAfter)
	}
}

// runActions carries out the consequences of a poll, each at most once at a time.
func (broker *Broker) runActions(actions []tableAction) {
	for _, action := range actions {
		key := action.kind + "\x00" + action.tenant + "\x00" + action.sandboxID
		broker.actionsMutex.Lock()
		if broker.actionsRunning[key] {
			broker.actionsMutex.Unlock()
			continue
		}
		broker.actionsRunning[key] = true
		broker.actionsMutex.Unlock()
		broker.actionsPending.Add(1)
		go func(action tableAction, key string) {
			defer broker.actionsPending.Add(-1)
			defer func() {
				broker.actionsMutex.Lock()
				delete(broker.actionsRunning, key)
				broker.actionsMutex.Unlock()
			}()
			broker.runAction(action)
		}(action, key)
	}
}

func (broker *Broker) runAction(action tableAction) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	switch action.kind {
	case "tombstone":
		identity := action.identity
		released, err := broker.ledger.release(ctx, action.tenant, action.sandboxID, &identity)
		if err != nil {
			broker.logger.Error("ledger release failed; retried at the next poll", "tenant", action.tenant, "sandbox", action.sandboxID,
				"reason", action.reason, "error", err.Error())
			return
		}
		if released {
			broker.table.remove(action.sandboxID)
			broker.logger.Info("binding released in the ledger", "tenant", action.tenant, "sandbox", action.sandboxID, "reason", action.reason)
			broker.audit.write(&auditRecord{Kind: "lifecycle", Event: "released", Role: "api", Tenant: action.tenant,
				SandboxID: action.sandboxID, ErrorCode: "BINDING_ENDED"})
		}
	case "releaseRunner":
		_, err := broker.runners.release(ctx, action.address, action.sandboxID)
		var refusal *runnerError
		if err == nil || (errors.As(err, &refusal) && (refusal.Status == http.StatusNotFound || refusal.Status == http.StatusGone)) {
			broker.table.acknowledgeRelease(action.sandboxID)
			broker.logger.Info("runner released a sandbox without a live binding", "runner", action.address.Host,
				"sandbox", action.sandboxID, "reason", action.reason)
			return
		}
		broker.logger.Warn("runner did not release a sandbox without a live binding; retried at the next poll",
			"runner", action.address.Host, "sandbox", action.sandboxID, "error", err.Error())
	case "resync":
		unlock, err := broker.locks.acquire(ctx, sandboxLockKey(action.sandboxID))
		if err != nil {
			return
		}
		defer unlock()
		entry := broker.ledger.live(action.tenant, action.sandboxID)
		if entry == nil {
			return
		}
		if _, err := broker.sendReceipt(ctx, action.tenant, entry, action.address, &patchRequest{}); err != nil {
			broker.logger.Warn("runner did not take the current receipt; retried at the next poll", "runner", action.address.Host,
				"sandbox", action.sandboxID, "error", err.Error())
		}
	}
}

// sendReceipt sends a PATCH carrying the ledger entry's expiry, generation, a matching transfer token and its
// receipt; on success the runner's acknowledged version moves up.
func (broker *Broker) sendReceipt(ctx context.Context, tenant string, entry *LedgerEntry, address RunnerAddress, patch *patchRequest) (*RunnerSandbox, error) {
	receipt, err := broker.mintReceipt(tenant, entry)
	if err != nil {
		return nil, err
	}
	patch.Receipt = receipt
	patch.ExpiresAt = entry.expires().UTC().Format(time.RFC3339)
	generation := entry.Generation
	patch.Generation = &generation
	if file := broker.tenantFile(); file.tenantsByID[tenant] != nil && file.tenantsByID[tenant].Drive != nil && broker.config.TransferURL != "" {
		transfer, err := broker.mintTransfer(tenant, entry.SandboxID, entry.Generation, entry.expires())
		if err != nil {
			return nil, err
		}
		patch.Transfer = &bindTransfer{Token: transfer}
	}
	view, err := broker.runners.patch(ctx, address, entry.SandboxID, patch)
	if err != nil {
		return nil, err
	}
	broker.table.acknowledge(entry.SandboxID, entry.Version)
	return view, nil
}

// --- expiry PATCH coalescing ----------------------------------------------------------------------------------------

// expiryChange: one expiry-only PATCH waiting for its batch.
type expiryChange struct {
	extendSeconds int
	idleSeconds   *int
	maxLifetime   int
	done          chan struct{}
	result        *apiError
	entry         *SandboxEntry
}

type expiryBatch struct {
	tenant  string
	changes []*expiryChange
}

// expiryCoalescer: per sandbox at most one open batch, flushed at most once per window.
type expiryCoalescer struct {
	mutex     sync.Mutex
	open      map[string]*expiryBatch
	lastWrite map[string]time.Time
}

func newExpiryCoalescer() *expiryCoalescer {
	return &expiryCoalescer{open: map[string]*expiryBatch{}, lastWrite: map[string]time.Time{}}
}

// coalesceExpiry joins an expiry-only PATCH to the sandbox's open batch (or opens one, flushed when the window since
// the sandbox's last write has passed) and waits for that batch's single ledger write.
func (broker *Broker) coalesceExpiry(ctx context.Context, tenant *Tenant, sandboxID string, change *expiryChange) {
	coalescer := broker.coalescer
	change.done = make(chan struct{})
	coalescer.mutex.Lock()
	batch := coalescer.open[sandboxID]
	if batch == nil {
		batch = &expiryBatch{tenant: tenant.ID}
		coalescer.open[sandboxID] = batch
		flushAt := coalescer.lastWrite[sandboxID].Add(broker.expiryWindow)
		delay := time.Until(flushAt)
		for id, at := range coalescer.lastWrite {
			if time.Since(at) > broker.expiryWindow+time.Minute {
				delete(coalescer.lastWrite, id)
			}
		}
		go func() {
			if delay > 0 {
				time.Sleep(delay)
			}
			broker.flushExpiry(sandboxID)
		}()
	}
	batch.changes = append(batch.changes, change)
	coalescer.mutex.Unlock()
	select {
	case <-change.done:
	case <-ctx.Done():
	}
}

// flushExpiry closes the sandbox's batch and applies its changes in order with one ledger write and one runner PATCH.
func (broker *Broker) flushExpiry(sandboxID string) {
	coalescer := broker.coalescer
	coalescer.mutex.Lock()
	batch := coalescer.open[sandboxID]
	delete(coalescer.open, sandboxID)
	coalescer.mutex.Unlock()
	if batch == nil {
		return
	}
	finish := func(result *apiError, entry *SandboxEntry) {
		for _, change := range batch.changes {
			if change.result == nil {
				change.result, change.entry = result, entry
			}
			close(change.done)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	unlock, err := broker.locks.acquire(ctx, sandboxLockKey(sandboxID))
	if err != nil {
		finish(newAPIError(503, "UNAVAILABLE", "the sandbox is busy"), nil)
		return
	}
	defer unlock()
	live := broker.ledger.live(batch.tenant, sandboxID)
	entry := broker.table.lookup(ctx, sandboxID)
	if live == nil || entry == nil || entry.Tenant != batch.tenant {
		finish(newAPIError(410, "SANDBOX_GONE", "the sandbox was released"), nil)
		return
	}
	created, expires := parseTime(entry.View.CreatedAt), live.expires()
	var idle *int
	extended := false
	for _, change := range batch.changes {
		if change.idleSeconds != nil {
			idle = change.idleSeconds
		}
		if change.extendSeconds == 0 {
			continue
		}
		next := expires.Add(time.Duration(change.extendSeconds) * time.Second)
		if created.IsZero() || next.Sub(created) > time.Duration(change.maxLifetime)*time.Second {
			change.result = limitError("extendLifetimeSeconds", int64(change.maxLifetime))
			continue
		}
		expires, extended = next, true
	}
	patch := &patchRequest{IdleTimeoutSeconds: idle}
	var view *RunnerSandbox
	if extended {
		endTouch := broker.ledger.beginTouch(sandboxID)
		defer endTouch()
		updated, err := broker.ledger.update(ctx, batch.tenant, sandboxID, func(ledgerEntry *LedgerEntry) {
			ledgerEntry.ExpiresAt = expires.UTC().Format(time.RFC3339)
		})
		if err != nil {
			finish(ledgerFailure(err), nil)
			return
		}
		coalescer.mutex.Lock()
		coalescer.lastWrite[sandboxID] = time.Now()
		coalescer.mutex.Unlock()
		view, err = broker.sendReceipt(ctx, batch.tenant, updated, entry.Runner, patch)
		if err != nil {
			finish(broker.runnerRefusal(ctx, sandboxID, err), nil)
			return
		}
	} else if idle != nil {
		view, err = broker.runners.patch(ctx, entry.Runner, sandboxID, patch)
		if err != nil {
			finish(broker.runnerRefusal(ctx, sandboxID, err), nil)
			return
		}
	}
	if view != nil && view.SandboxID == sandboxID {
		entry.View = *view
		if view.Limits != nil {
			entry.Limits = view.Limits
		}
		broker.table.put(entry)
	}
	finish(nil, broker.table.sandbox(sandboxID))
}

// --- bindings feed --------------------------------------------------------------------------------------------------

// feedBinding and feedTombstone: the bindings feed's entries.
type feedBinding struct {
	Tenant        string `json:"tenant"`
	SandboxID     string `json:"sandboxId"`
	Generation    int64  `json:"generation"`
	RevokedBefore int64  `json:"revokedBefore"`
	ExpiresAt     string `json:"expiresAt"`
	Version       int64  `json:"version"`
}

type feedTombstone struct {
	Tenant     string `json:"tenant"`
	SandboxID  string `json:"sandboxId"`
	ReleasedAt string `json:"releasedAt"`
	Until      string `json:"until"`
}

type bindingsFeed struct {
	Epoch      int64           `json:"epoch"`
	Bindings   []feedBinding   `json:"bindings"`
	Tombstones []feedTombstone `json:"tombstones"`
}

// serveBindings: GET /internal/v1/bindings (sandbox-status token). ETag over the content; If-None-Match → 304.
func (broker *Broker) serveBindings(writer http.ResponseWriter, request *http.Request, _ map[string]string) {
	if _, err := broker.keys.verify(bearerToken(request.Header.Get("Authorization")), AudienceStatus, broker.now()); err != nil {
		writeAPIError(writer, request, newAPIError(401, "TOKEN_INVALID", "a sandbox-status token is required"))
		return
	}
	if !broker.ledger.ready() {
		writeAPIError(writer, request, newAPIError(503, "UNAVAILABLE", "the binding ledger is not loaded yet").header("Retry-After", "1"))
		return
	}
	feed := bindingsFeed{Epoch: ledgerEpoch, Bindings: []feedBinding{}, Tombstones: []feedTombstone{}}
	for _, entry := range broker.ledger.entries("") {
		feed.Bindings = append(feed.Bindings, feedBinding{Tenant: entry.Tenant, SandboxID: entry.SandboxID, Generation: entry.Generation,
			RevokedBefore: entry.RevokedBefore, ExpiresAt: entry.ExpiresAt, Version: entry.Version})
	}
	for _, tombstone := range broker.ledger.tombstones() {
		feed.Tombstones = append(feed.Tombstones, feedTombstone{Tenant: tombstone.Tenant, SandboxID: tombstone.SandboxID,
			ReleasedAt: tombstone.ReleasedAt, Until: tombstone.Until})
	}
	content, _ := json.Marshal(feed)
	sum := sha256.Sum256(content)
	etag := `"` + hex.EncodeToString(sum[:16]) + `"`
	writer.Header().Set("ETag", etag)
	writer.Header().Set("Cache-Control", "no-store")
	if request.Header.Get("If-None-Match") == etag {
		writer.WriteHeader(http.StatusNotModified)
		return
	}
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(http.StatusOK)
	writer.Write(content)
}

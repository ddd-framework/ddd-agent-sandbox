package main

// The binding ledger: the api's record of which runner holds which sandbox, written before the api answers. It is
// the source of routing: a runner's status only confirms a binding (its receipt names the ledger's version), it never
// creates one.
//
// Per tenant up to 16 shards `sandbox-ledger-<tenant>-<n>` (n = first byte of sha256(sandboxId) mod 16), each
// serialised at most 64 KiB (a write above is refused, never cut). A mutation rewrites exactly one shard with
// compare-and-set on the store's version; a conflict re-reads the shard and applies the mutation again. Shard content:
//
//	{"epoch": 1, "entries": [{sandboxId, pool, workspaceKey, generation, runnerKeyFingerprint, bootId, version,
//	  expiresAt, revokedBefore}], "tombstones": [{sandboxId, releasedAt, until}]}
//
// `epoch` is constant (1): this release has no Lease (one api replica, Recreate). Budget: per tenant
// limits.ledgerWriteBytesPerMinute (bytes sent to the store, sliding minute); above it a mutation is refused with 429
// LEDGER_BUDGET, except a release, which waits (a tombstone is always written). Fail closed: an unreachable store fails
// the mutation (503 LEDGER_UNAVAILABLE); before every shard is loaded nothing routes or binds.

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	ledgerShardCount  = 16
	maxShardBytes     = 64 << 10
	ledgerEpoch       = 1
	ledgerNamePrefix  = "sandbox-ledger-"
	ledgerCASAttempts = 16
	// shardAlertBytes: a tenant shard at or above 80 % of 64 KiB refuses that tenant's creates
	shardAlertBytes = maxShardBytes * 8 / 10
	// DefaultLedgerWriteBytesPerMinute: limits.ledgerWriteBytesPerMinute of a tenant that names none
	DefaultLedgerWriteBytesPerMinute = 4 << 20
	// ledgerBudgetWindow: the sliding window of the write budget
	ledgerBudgetWindow = time.Minute
)

var (
	errLedgerConflict    = errors.New("ledger shard changed since it was read")
	errLedgerUnavailable = errors.New("LEDGER_UNAVAILABLE")
	errLedgerNotLoaded   = errors.New("the ledger is not loaded yet")
	errShardTooLarge     = errors.New("the ledger shard would exceed 64 KiB")
)

// LedgerEntry: one live binding.
type LedgerEntry struct {
	SandboxID            string `json:"sandboxId"`
	Pool                 string `json:"pool"`
	WorkspaceKey         string `json:"workspaceKey"`
	Generation           int64  `json:"generation"`
	RunnerKeyFingerprint string `json:"runnerKeyFingerprint"`
	BootID               string `json:"bootId"`
	Version              int64  `json:"version"`
	ExpiresAt            string `json:"expiresAt"`
	RevokedBefore        int64  `json:"revokedBefore"`
}

func (entry *LedgerEntry) identity() RunnerIdentity {
	return RunnerIdentity{Fingerprint: entry.RunnerKeyFingerprint, BootID: entry.BootID}
}

func (entry *LedgerEntry) expires() time.Time {
	return parseTime(entry.ExpiresAt)
}

// LedgerTombstone: a released binding, kept until every token of the sandbox has ended (until).
type LedgerTombstone struct {
	SandboxID  string `json:"sandboxId"`
	ReleasedAt string `json:"releasedAt"`
	Until      string `json:"until"`
}

// LedgerShard: the content of one shard.
type LedgerShard struct {
	Epoch      int64             `json:"epoch"`
	Entries    []LedgerEntry     `json:"entries"`
	Tombstones []LedgerTombstone `json:"tombstones"`
}

func (shard *LedgerShard) clone() LedgerShard {
	copied := LedgerShard{Epoch: shard.Epoch, Entries: append([]LedgerEntry{}, shard.Entries...),
		Tombstones: append([]LedgerTombstone{}, shard.Tombstones...)}
	return copied
}

func (shard *LedgerShard) entry(sandboxID string) *LedgerEntry {
	for index := range shard.Entries {
		if shard.Entries[index].SandboxID == sandboxID {
			return &shard.Entries[index]
		}
	}
	return nil
}

func (shard *LedgerShard) tombstone(sandboxID string) *LedgerTombstone {
	for index := range shard.Tombstones {
		if shard.Tombstones[index].SandboxID == sandboxID {
			return &shard.Tombstones[index]
		}
	}
	return nil
}

func (shard *LedgerShard) removeEntry(sandboxID string) {
	kept := shard.Entries[:0]
	for _, entry := range shard.Entries {
		if entry.SandboxID != sandboxID {
			kept = append(kept, entry)
		}
	}
	shard.Entries = kept
}

// StoredShard: a shard as the store holds it.
type StoredShard struct {
	Name    string
	Data    []byte
	Version string
}

// LedgerStore keeps the shards. Version "" on Put creates the shard (a conflict when it exists); else the shard is
// replaced only while its version is still that one (errLedgerConflict otherwise). Every other failure is the store
// being unreachable.
type LedgerStore interface {
	LoadAll(ctx context.Context) ([]StoredShard, error)
	Get(ctx context.Context, name string) (StoredShard, bool, error)
	// Encode answers the exact bytes Put sends (their size counts against the shard limit and the write budget)
	Encode(name string, data []byte, version string) ([]byte, error)
	Put(ctx context.Context, name string, payload []byte, version string) (string, error)
}

// ledgerShardName: sandbox-ledger-<tenant>-<n>.
func ledgerShardName(tenant string, index int) string {
	return ledgerNamePrefix + tenant + "-" + strconv.Itoa(index)
}

// parseLedgerShardName answers tenant and index of a shard name.
func parseLedgerShardName(name string) (string, int, bool) {
	if !strings.HasPrefix(name, ledgerNamePrefix) {
		return "", 0, false
	}
	rest := name[len(ledgerNamePrefix):]
	cut := strings.LastIndexByte(rest, '-')
	if cut <= 0 {
		return "", 0, false
	}
	index, err := strconv.Atoi(rest[cut+1:])
	tenant := rest[:cut]
	if err != nil || index < 0 || index >= ledgerShardCount || !tenantIDPattern.MatchString(tenant) {
		return "", 0, false
	}
	return tenant, index, true
}

// ledgerShardIndex: first byte of sha256(sandboxId) mod 16.
func ledgerShardIndex(sandboxID string) int {
	sum := sha256.Sum256([]byte(sandboxID))
	return int(sum[0]) % ledgerShardCount
}

type shardState struct {
	// write serialises the mutations of this shard (held across the store call)
	write sync.Mutex
	// committed, version and payloadBytes are read under Ledger.mutex
	committed    LedgerShard
	version      string
	payloadBytes int
}

type tenantLedger struct {
	shards [ledgerShardCount]*shardState

	budgetMutex sync.Mutex
	writes      []budgetWrite
}

type budgetWrite struct {
	at    time.Time
	bytes int
}

// ledgerBudgetError: 429 LEDGER_BUDGET, with the time until the window has room.
type ledgerBudgetError struct {
	retryAfter time.Duration
}

func (err *ledgerBudgetError) Error() string { return "LEDGER_BUDGET" }

// Ledger: the api's in-memory copy of every shard, written through to the store.
type Ledger struct {
	store   LedgerStore
	logger  *slog.Logger
	metrics *metrics
	now     func() time.Time
	// budgetOf answers a tenant's limits.ledgerWriteBytesPerMinute (the tenant file in force)
	budgetOf func(tenant string) int64

	loaded atomic.Bool
	mutex  sync.RWMutex
	tenant map[string]*tenantLedger

	touchMutex sync.Mutex
	// touching: sandboxes with a mutation between its ledger write and the runner's answer; touched: the end of the
	// last one. A poll that started before either never judges these sandboxes from the runner's answer.
	touching map[string]int
	touched  map[string]time.Time
}

func newLedger(store LedgerStore, registry *metrics, logger *slog.Logger, budgetOf func(string) int64) *Ledger {
	return &Ledger{store: store, logger: logger, metrics: registry, now: time.Now, budgetOf: budgetOf,
		tenant: map[string]*tenantLedger{}, touching: map[string]int{}, touched: map[string]time.Time{}}
}

// ready: every shard was loaded (until then the api routes and binds nothing).
func (ledger *Ledger) ready() bool {
	return ledger != nil && ledger.loaded.Load()
}

// load reads every shard once; it is repeated until it succeeds (run).
func (ledger *Ledger) load(ctx context.Context) error {
	stored, err := ledger.store.LoadAll(ctx)
	if err != nil {
		return err
	}
	ledger.mutex.Lock()
	defer ledger.mutex.Unlock()
	for _, item := range stored {
		tenant, index, ok := parseLedgerShardName(item.Name)
		if !ok {
			continue
		}
		var shard LedgerShard
		if err := json.Unmarshal(item.Data, &shard); err != nil {
			return fmt.Errorf("ledger shard %s: %w", item.Name, err)
		}
		state := ledger.shardLocked(tenant, index)
		state.committed, state.version = shard, item.Version
		if payload, err := ledger.store.Encode(item.Name, item.Data, item.Version); err == nil {
			state.payloadBytes = len(payload)
		}
	}
	ledger.loaded.Store(true)
	ledger.observeShardsLocked()
	return nil
}

// run loads the ledger, retrying every 2 s until it succeeds or ctx ends.
func (ledger *Ledger) run(ctx context.Context) {
	for {
		loadContext, cancel := context.WithTimeout(ctx, 30*time.Second)
		err := ledger.load(loadContext)
		cancel()
		if err == nil {
			ledger.logger.Info("ledger loaded")
			return
		}
		ledger.logger.Error("ledger not loaded; creates answer 503 until it is", "error", err.Error())
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}

func (ledger *Ledger) shardLocked(tenant string, index int) *shardState {
	held := ledger.tenant[tenant]
	if held == nil {
		held = &tenantLedger{}
		ledger.tenant[tenant] = held
	}
	if held.shards[index] == nil {
		held.shards[index] = &shardState{committed: LedgerShard{Epoch: ledgerEpoch}}
	}
	return held.shards[index]
}

func (ledger *Ledger) shardAt(tenant string, index int) (*shardState, *tenantLedger) {
	ledger.mutex.Lock()
	defer ledger.mutex.Unlock()
	return ledger.shardLocked(tenant, index), ledger.tenant[tenant]
}

// ledgerMutation changes one shard; it answers an error to abort the write (nothing is written).
type ledgerMutation func(shard *LedgerShard, now time.Time) error

// mutate applies one mutation of a sandbox's shard and writes it with compare-and-set (retrying from a fresh read on
// a conflict). release: never refused for budget, it waits. It answers the shard as written.
func (ledger *Ledger) mutate(ctx context.Context, tenant, sandboxID string, release bool, change ledgerMutation) (LedgerShard, error) {
	return ledger.mutateShard(ctx, tenant, ledgerShardIndex(sandboxID), release, change)
}

// mutateShard: mutate on the shard with the given index.
func (ledger *Ledger) mutateShard(ctx context.Context, tenant string, index int, release bool, change ledgerMutation) (LedgerShard, error) {
	if !ledger.ready() {
		return LedgerShard{}, errLedgerNotLoaded
	}
	for {
		shard, wait, err := ledger.mutateOnce(ctx, tenant, index, release, change)
		if wait <= 0 {
			return shard, err
		}
		// a release waits for budget WITHOUT its shard: other writes of the shard are answered meanwhile (a refusal
		// or a write), and the release is computed afresh from the shard as it then is
		select {
		case <-ctx.Done():
			// a release must reach the ledger: its caller's context is never canceled (WithoutCancel)
			return LedgerShard{}, errLedgerUnavailable
		case <-time.After(min(wait, time.Second)):
		}
	}
}

// mutateOnce applies one mutation under the shard's write lock. A release without room in the budget answers how
// long to wait (and changes nothing); every other mutation without room is refused.
func (ledger *Ledger) mutateOnce(ctx context.Context, tenant string, index int, release bool, change ledgerMutation) (LedgerShard, time.Duration, error) {
	state, held := ledger.shardAt(tenant, index)
	name := ledgerShardName(tenant, index)
	state.write.Lock()
	defer state.write.Unlock()
	refreshed := false
	for attempt := 0; attempt < ledgerCASAttempts; attempt++ {
		ledger.mutex.RLock()
		next, version := state.committed.clone(), state.version
		ledger.mutex.RUnlock()
		now := ledger.now()
		if err := change(&next, now); err != nil {
			// the copy in memory may be older than the store (another writer): refused once more after a fresh read
			if !refreshed && (errors.Is(err, errLedgerEntryGone) || errors.Is(err, errLedgerIDTaken)) {
				refreshed = true
				if refreshErr := ledger.refreshShard(ctx, tenant, index, name); refreshErr != nil {
					return LedgerShard{}, 0, refreshErr
				}
				continue
			}
			return LedgerShard{}, 0, err
		}
		next.Epoch = ledgerEpoch
		pruneTombstones(&next, now)
		data, err := json.Marshal(next)
		if err != nil {
			return LedgerShard{}, 0, err
		}
		payload, err := ledger.store.Encode(name, data, version)
		if err != nil {
			return LedgerShard{}, 0, err
		}
		if len(payload) > maxShardBytes {
			ledger.metrics.observeLedgerWrite(tenant, "too_large", 0)
			return LedgerShard{}, 0, errShardTooLarge
		}
		if wait := ledger.admit(tenant, held, len(payload)); wait > 0 {
			if release {
				return LedgerShard{}, wait, nil
			}
			ledger.metrics.observeLedgerWrite(tenant, "budget", 0)
			return LedgerShard{}, 0, &ledgerBudgetError{retryAfter: wait}
		}
		newVersion, err := ledger.store.Put(ctx, name, payload, version)
		ledger.metrics.observeLedgerBytes(tenant, len(payload))
		if errors.Is(err, errLedgerConflict) {
			ledger.metrics.observeLedgerWrite(tenant, "conflict", 0)
			if refreshErr := ledger.refreshShard(ctx, tenant, index, name); refreshErr != nil {
				return LedgerShard{}, 0, refreshErr
			}
			// another writer won the shard: back off a little (jittered) before the next attempt
			time.Sleep(time.Duration(1+rand.IntN(10*(attempt+1))) * time.Millisecond)
			continue
		}
		if err != nil {
			ledger.metrics.observeLedgerWrite(tenant, "unavailable", 0)
			ledger.logger.Error("ledger write failed", "tenant", tenant, "shard", name, "error", err.Error())
			// the outcome is unclear (a timeout may follow the commit): read the shard back, so memory routes on what
			// the store holds (a release that landed ends the binding here too); the caller still gets 503
			if refreshErr := ledger.refreshShard(context.WithoutCancel(ctx), tenant, index, name); refreshErr != nil {
				ledger.logger.Error("ledger shard not read back after an unclear write", "tenant", tenant, "shard", name)
			}
			return LedgerShard{}, 0, errLedgerUnavailable
		}
		ledger.mutex.Lock()
		state.committed, state.version, state.payloadBytes = next, newVersion, len(payload)
		ledger.observeShardsLocked()
		ledger.mutex.Unlock()
		ledger.metrics.observeLedgerWrite(tenant, "ok", 0)
		return next, 0, nil
	}
	return LedgerShard{}, 0, errLedgerUnavailable
}

// refreshShard reads one shard from the store after a conflict.
func (ledger *Ledger) refreshShard(ctx context.Context, tenant string, index int, name string) error {
	stored, found, err := ledger.store.Get(ctx, name)
	if err != nil {
		ledger.logger.Error("ledger read failed", "tenant", tenant, "shard", name, "error", err.Error())
		return errLedgerUnavailable
	}
	shard, version := LedgerShard{Epoch: ledgerEpoch}, ""
	if found {
		if err := json.Unmarshal(stored.Data, &shard); err != nil {
			return errLedgerUnavailable
		}
		version = stored.Version
	}
	payloadBytes := 0
	if found {
		if payload, err := ledger.store.Encode(name, stored.Data, version); err == nil {
			payloadBytes = len(payload)
		}
	}
	ledger.mutex.Lock()
	state := ledger.shardLocked(tenant, index)
	state.committed, state.version, state.payloadBytes = shard, version, payloadBytes
	ledger.mutex.Unlock()
	return nil
}

// admit takes room for one write of size bytes in the tenant's sliding minute and answers 0, or answers how long
// until there is room (and takes none). A single write larger than the budget passes only into an empty window. It
// never blocks: a release waits in mutate, without holding its shard.
func (ledger *Ledger) admit(tenant string, held *tenantLedger, size int) time.Duration {
	limit := ledger.budgetOf(tenant)
	if limit <= 0 {
		limit = DefaultLedgerWriteBytesPerMinute
	}
	now := ledger.now()
	held.budgetMutex.Lock()
	defer held.budgetMutex.Unlock()
	kept := held.writes[:0]
	sum := 0
	for _, write := range held.writes {
		if now.Sub(write.at) < ledgerBudgetWindow {
			kept = append(kept, write)
			sum += write.bytes
		}
	}
	held.writes = kept
	if int64(sum+size) <= limit || len(held.writes) == 0 {
		held.writes = append(held.writes, budgetWrite{at: now, bytes: size})
		return 0
	}
	return max(held.writes[0].at.Add(ledgerBudgetWindow).Sub(now), 10*time.Millisecond)
}

// pruneTombstones drops tombstones whose tokens have all ended.
func pruneTombstones(shard *LedgerShard, now time.Time) {
	kept := shard.Tombstones[:0]
	for _, tombstone := range shard.Tombstones {
		if until := parseTime(tombstone.Until); until.IsZero() || now.Before(until) {
			kept = append(kept, tombstone)
		}
	}
	shard.Tombstones = kept
}

// hasExpiredTombstones: the shard keeps a tombstone whose time is over (pruneTombstones would drop it).
func hasExpiredTombstones(shard *LedgerShard, now time.Time) bool {
	for _, tombstone := range shard.Tombstones {
		if until := parseTime(tombstone.Until); !until.IsZero() && !now.Before(until) {
			return true
		}
	}
	return false
}

// errNothingToPrune aborts a prune write whose shard (read afresh) keeps no expired tombstone any more.
var errNothingToPrune = errors.New("the ledger shard keeps no expired tombstone")

// pruneFullShards rewrites every shard of the tenant at or above 80 % of 64 KiB whose expired tombstones, once
// dropped, bring it below 80 %, without them (compare-and-set like every mutation, its size recomputed). Tombstones are
// otherwise pruned only by a mutation of their own shard, and a create is refused on a full shard before it mutates
// anything: a shard full of expired tombstones and without a live binding would refuse the tenant's creates for good.
// A shard that stays full after the prune is not written (the write would spend the tenant's write budget and the
// create would be refused anyway; the next mutation of the shard prunes it). Called before the capacity check of a
// create, only for a full tenant; it writes nothing when no full shard keeps expired tombstones. A failed prune
// (store, budget) leaves the shard as it is and the create refused.
func (ledger *Ledger) pruneFullShards(ctx context.Context, tenant string) error {
	if !ledger.ready() {
		return errLedgerNotLoaded
	}
	now := ledger.now()
	type pruneCandidate struct {
		index   int
		shard   LedgerShard
		version string
	}
	var candidates []pruneCandidate
	ledger.mutex.RLock()
	if held := ledger.tenant[tenant]; held != nil {
		for index, state := range held.shards {
			if state != nil && state.payloadBytes >= shardAlertBytes && hasExpiredTombstones(&state.committed, now) {
				candidates = append(candidates, pruneCandidate{index: index, shard: state.committed.clone(), version: state.version})
			}
		}
	}
	ledger.mutex.RUnlock()
	var failed error
	for _, candidate := range candidates {
		index := candidate.index
		if !ledger.prunedBelowAlert(ledgerShardName(tenant, index), candidate.shard, candidate.version, now) {
			continue
		}
		_, err := ledger.mutateShard(ctx, tenant, index, false, func(shard *LedgerShard, now time.Time) error {
			if !hasExpiredTombstones(shard, now) {
				return errNothingToPrune
			}
			// mutateOnce prunes before it encodes
			return nil
		})
		if err != nil && !errors.Is(err, errNothingToPrune) {
			ledger.logger.Warn("ledger shard with expired tombstones not pruned", "tenant", tenant,
				"shard", ledgerShardName(tenant, index), "error", err.Error())
			failed = err
		}
	}
	return failed
}

// prunedBelowAlert: the shard (a copy), without its expired tombstones, encodes below 80 % of 64 KiB. An encoding error
// answers true: the write path reports it.
func (ledger *Ledger) prunedBelowAlert(name string, shard LedgerShard, version string, now time.Time) bool {
	shard.Epoch = ledgerEpoch
	pruneTombstones(&shard, now)
	data, err := json.Marshal(shard)
	if err != nil {
		return true
	}
	payload, err := ledger.store.Encode(name, data, version)
	if err != nil {
		return true
	}
	return len(payload) < shardAlertBytes
}

// observeShardsLocked: the largest shard of every tenant (metric, capacity).
func (ledger *Ledger) observeShardsLocked() {
	for tenant, held := range ledger.tenant {
		largest := 0
		for _, state := range held.shards {
			if state != nil && state.payloadBytes > largest {
				largest = state.payloadBytes
			}
		}
		ledger.metrics.observeShardMax(tenant, largest)
	}
}

// tenantFull: a shard of the tenant reached 80 % of 64 KiB (its creates answer 503 CAPACITY_EXHAUSTED).
func (ledger *Ledger) tenantFull(tenant string) bool {
	ledger.mutex.RLock()
	defer ledger.mutex.RUnlock()
	held := ledger.tenant[tenant]
	if held == nil {
		return false
	}
	for _, state := range held.shards {
		if state != nil && state.payloadBytes >= shardAlertBytes {
			return true
		}
	}
	return false
}

// live answers a tenant's live entry of a sandbox (nil: none, or released).
func (ledger *Ledger) live(tenant, sandboxID string) *LedgerEntry {
	if !ledger.ready() {
		return nil
	}
	ledger.mutex.RLock()
	defer ledger.mutex.RUnlock()
	held := ledger.tenant[tenant]
	if held == nil {
		return nil
	}
	state := held.shards[ledgerShardIndex(sandboxID)]
	if state == nil {
		return nil
	}
	if entry := state.committed.entry(sandboxID); entry != nil {
		copied := *entry
		return &copied
	}
	return nil
}

// tombstoned: the tenant released the sandbox and its tombstone is still kept.
func (ledger *Ledger) tombstoned(tenant, sandboxID string) bool {
	ledger.mutex.RLock()
	defer ledger.mutex.RUnlock()
	held := ledger.tenant[tenant]
	if held == nil {
		return false
	}
	state := held.shards[ledgerShardIndex(sandboxID)]
	return state != nil && state.committed.tombstone(sandboxID) != nil
}

// TenantEntry: a live entry with its tenant.
type TenantEntry struct {
	Tenant string
	LedgerEntry
}

// TenantTombstone: a tombstone with its tenant.
type TenantTombstone struct {
	Tenant string
	LedgerTombstone
}

// entries answers every live entry (tenant "" = every tenant), sorted by tenant and sandbox id.
func (ledger *Ledger) entries(tenant string) []TenantEntry {
	if !ledger.ready() {
		return nil
	}
	ledger.mutex.RLock()
	defer ledger.mutex.RUnlock()
	var result []TenantEntry
	for name, held := range ledger.tenant {
		if tenant != "" && name != tenant {
			continue
		}
		for _, state := range held.shards {
			if state == nil {
				continue
			}
			for _, entry := range state.committed.Entries {
				result = append(result, TenantEntry{Tenant: name, LedgerEntry: entry})
			}
		}
	}
	sort.Slice(result, func(left, right int) bool {
		if result[left].Tenant != result[right].Tenant {
			return result[left].Tenant < result[right].Tenant
		}
		return result[left].SandboxID < result[right].SandboxID
	})
	return result
}

// tombstones answers every tombstone still kept, sorted.
func (ledger *Ledger) tombstones() []TenantTombstone {
	ledger.mutex.RLock()
	defer ledger.mutex.RUnlock()
	now := ledger.now()
	var result []TenantTombstone
	for name, held := range ledger.tenant {
		for _, state := range held.shards {
			if state == nil {
				continue
			}
			for _, tombstone := range state.committed.Tombstones {
				if until := parseTime(tombstone.Until); !until.IsZero() && !now.Before(until) {
					continue
				}
				result = append(result, TenantTombstone{Tenant: name, LedgerTombstone: tombstone})
			}
		}
	}
	sort.Slice(result, func(left, right int) bool {
		if result[left].Tenant != result[right].Tenant {
			return result[left].Tenant < result[right].Tenant
		}
		return result[left].SandboxID < result[right].SandboxID
	})
	return result
}

// findByWorkspace answers a tenant's live entry of a workspace key.
func (ledger *Ledger) findByWorkspace(tenant, workspaceKey string) *LedgerEntry {
	for _, entry := range ledger.entries(tenant) {
		if entry.WorkspaceKey == workspaceKey {
			copied := entry.LedgerEntry
			return &copied
		}
	}
	return nil
}

// countLive: a tenant's live entries.
func (ledger *Ledger) countLive(tenant string) int {
	return len(ledger.entries(tenant))
}

// beginTouch marks a sandbox as being mutated (polls do not judge it from a runner's answer until endTouch).
func (ledger *Ledger) beginTouch(sandboxID string) func() {
	ledger.touchMutex.Lock()
	ledger.touching[sandboxID]++
	ledger.touchMutex.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			ledger.touchMutex.Lock()
			defer ledger.touchMutex.Unlock()
			ledger.touching[sandboxID]--
			if ledger.touching[sandboxID] <= 0 {
				delete(ledger.touching, sandboxID)
			}
			now := time.Now()
			ledger.touched[sandboxID] = now
			for id, at := range ledger.touched {
				if now.Sub(at) > 5*time.Minute {
					delete(ledger.touched, id)
				}
			}
		})
	}
}

// settled: no mutation of the sandbox runs and none ended after since.
func (ledger *Ledger) settled(sandboxID string, since time.Time) bool {
	ledger.touchMutex.Lock()
	defer ledger.touchMutex.Unlock()
	if ledger.touching[sandboxID] > 0 {
		return false
	}
	return !ledger.touched[sandboxID].After(since)
}

// --- mutations ------------------------------------------------------------------------------------------------------

// ledgerTombstoneLifetime: how long a tombstone is kept. Liveness never hangs on it (the edge, the transfer role and
// the runners admit only a live binding of the ledger, so a released sandbox's tokens fail without it); it serves the
// 410 of a second DELETE or GET, the release a runner still owes, and the feed's "known and ended". Kept short so a
// tenant's churn does not fill its shards (a tombstone until the sandbox's hard deadline let about 400 creates per
// day fill a shard).
const ledgerTombstoneLifetime = 10 * time.Minute

// tombstoneUntil: the end of a tombstone written now.
func tombstoneUntil(now time.Time) time.Time {
	return now.Add(ledgerTombstoneLifetime)
}

// bindEntry writes version 1 of a new binding (before the runner's bind).
func (ledger *Ledger) bindEntry(ctx context.Context, tenant string, entry LedgerEntry) error {
	_, err := ledger.mutate(ctx, tenant, entry.SandboxID, false, func(shard *LedgerShard, _ time.Time) error {
		if shard.entry(entry.SandboxID) != nil || shard.tombstone(entry.SandboxID) != nil {
			return errLedgerIDTaken
		}
		shard.Entries = append(shard.Entries, entry)
		return nil
	})
	return err
}

// update changes a live entry (version + 1); gone: the entry is no longer live.
func (ledger *Ledger) update(ctx context.Context, tenant, sandboxID string, change func(entry *LedgerEntry)) (*LedgerEntry, error) {
	var updated LedgerEntry
	_, err := ledger.mutate(ctx, tenant, sandboxID, false, func(shard *LedgerShard, _ time.Time) error {
		entry := shard.entry(sandboxID)
		if entry == nil {
			return errLedgerEntryGone
		}
		change(entry)
		entry.Version++
		updated = *entry
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &updated, nil
}

// discard removes a live entry without a tombstone: a bind that the runner refused or never received (the sandbox
// id was never handed to the caller); never refused for budget (it waits).
func (ledger *Ledger) discard(ctx context.Context, tenant, sandboxID string) error {
	_, err := ledger.mutate(context.WithoutCancel(ctx), tenant, sandboxID, true, func(shard *LedgerShard, _ time.Time) error {
		if shard.entry(sandboxID) == nil {
			return errLedgerEntryGone
		}
		shard.removeEntry(sandboxID)
		return nil
	})
	if errors.Is(err, errLedgerEntryGone) {
		return nil
	}
	return err
}

var (
	errLedgerEntryGone = errors.New("the ledger holds no live entry of this sandbox")
	errLedgerIDTaken   = errors.New("the sandbox id is taken in the ledger")
)

// release replaces a live entry by its tombstone; never refused for budget (it waits). onlyIdentity: release only
// while the entry still names this runner (lost and restarted runners); answers whether a live entry was released.
func (ledger *Ledger) release(ctx context.Context, tenant, sandboxID string, onlyIdentity *RunnerIdentity) (bool, error) {
	released := false
	_, err := ledger.mutate(context.WithoutCancel(ctx), tenant, sandboxID, true, func(shard *LedgerShard, now time.Time) error {
		entry := shard.entry(sandboxID)
		if entry == nil {
			return errLedgerEntryGone
		}
		if onlyIdentity != nil && entry.identity() != *onlyIdentity {
			return errLedgerEntryGone
		}
		until := tombstoneUntil(now)
		shard.removeEntry(sandboxID)
		shard.Tombstones = append(shard.Tombstones, LedgerTombstone{SandboxID: sandboxID,
			ReleasedAt: now.UTC().Format(time.RFC3339), Until: until.UTC().Format(time.RFC3339)})
		released = true
		return nil
	})
	if errors.Is(err, errLedgerEntryGone) {
		return false, nil
	}
	return released, err
}

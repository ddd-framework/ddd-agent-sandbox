package main

// The table sandbox → pod. The binding ledger (ledger.go) says which runner holds which sandbox; the runners' answers
// only confirm it. Every poll interval (2 s) and on a miss the api asks every runner of every pool for
// GET /internal/v1/status with a fresh nonce; the answer is signed with the runner's own in-memory key and names its
// boot id. Addresses come from the DNS of the pool's headless Service (or its fixed endpoint list).
//
// Per address the table remembers (key fingerprint, boot id). A changed key with the same boot id, or an unsigned or
// badly signed answer from a runner that once signed, marks it suspect (never offered for a bind, metric
// sandbox_runner_suspect, log). A new boot id with a new key is a restart: its old bindings are tombstoned, never
// resumed. A runner's sandbox entry counts only if its receipt verifies, names this runner's key and boot and carries
// the ledger's current version; a receipt older than the one the runner acknowledged, one of another runner, or a
// sandbox the ledger binds elsewhere marks the runner suspect. A ledger binding whose runner neither answers nor is
// discovered for lostRunnerSeconds (60 s) is tombstoned; if the runner returns, the binding is released, not resumed.
// A runner that does not answer keeps its last entry for a short grace (lostAfter), so one missed poll does not turn
// a live sandbox into 410.

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"net"
	"sort"
	"strconv"
	"sync"
	"time"
)

// Runner states as the runner reports them (idle, busy, releasing, draining, broken), plus "unreachable" and
// "suspect". Only an idle, verified, unsuspected runner without a ledger binding takes a bind.
const (
	RunnerIdle        = "idle"
	RunnerBusy        = "busy"
	RunnerReleasing   = "releasing"
	RunnerDraining    = "draining"
	RunnerBroken      = "broken"
	RunnerUnreachable = "unreachable"
	RunnerSuspect     = "suspect"
	RunnerUnverified  = "unverified"
)

// lostRunnerSeconds: a ledger binding whose runner neither answers nor is discovered this long is tombstoned.
const lostRunnerSeconds = 60

// RunnerAddress: one runner pod, and the identity (key, boot) it answered with.
type RunnerAddress struct {
	Pool        string
	Host        string
	InternalURL string
	DataURL     string
	Identity    RunnerIdentity
}

// Discoverer answers the runner pods of a pool.
type Discoverer interface {
	Resolve(ctx context.Context, pool *PoolConfig) ([]RunnerAddress, error)
}

// dnsDiscoverer resolves the pool's Service (every A/AAAA record is a pod) or each of its endpoints.
type dnsDiscoverer struct {
	resolver *net.Resolver
}

func (discoverer *dnsDiscoverer) Resolve(ctx context.Context, pool *PoolConfig) ([]RunnerAddress, error) {
	names := pool.Endpoints
	if pool.Service != "" {
		names = []string{pool.Service}
	}
	seen := map[string]bool{}
	var addresses []RunnerAddress
	var lastErr error
	for _, name := range names {
		hosts, err := discoverer.resolver.LookupHost(ctx, name)
		if err != nil {
			lastErr = err
			continue
		}
		for _, host := range hosts {
			if seen[host] {
				continue
			}
			seen[host] = true
			addresses = append(addresses, RunnerAddress{Pool: pool.name, Host: host,
				InternalURL: "http://" + net.JoinHostPort(host, strconv.Itoa(pool.InternalPort)),
				DataURL:     "http://" + net.JoinHostPort(host, strconv.Itoa(pool.DataPort))})
		}
	}
	if len(addresses) == 0 && lastErr != nil {
		return nil, lastErr
	}
	return addresses, nil
}

// RunnerEntry: one runner as last seen.
type RunnerEntry struct {
	Address  RunnerAddress
	State    string
	Status   *RunnerStatus
	LastSeen time.Time

	// undiscovered: no longer in the pool's DNS, asked directly because it held a sandbox (never offered for a bind)
	undiscovered bool
	// proof: the signature check of this poll's answer; verified: the answer proved the identity in Address
	proof    statusProof
	verified bool
	// answered: the runner answered this poll (not kept from an earlier one)
	answered bool
}

// SandboxEntry: one live sandbox: the ledger's binding, its runner's address, and the runner's last confirmed view.
type SandboxEntry struct {
	SandboxID string
	Tenant    string
	Pool      string
	Runner    RunnerAddress
	Draining  bool
	View      RunnerSandbox
	Info      RunnerInfo
	Limits    map[string]any

	insertedAt time.Time
}

func (entry *SandboxEntry) state() string {
	if entry.Draining {
		return "draining"
	}
	return "ready"
}

// addressRecord: what the table knows of the runner behind one address.
type addressRecord struct {
	pool       string
	identity   RunnerIdentity
	signedOnce bool
	suspect    bool
	reason     string
	// unboundLogged: the runner's acceptance of unbound tokens (RUNNER_REQUIRE_BOUND_TOKENS=0) was logged once
	unboundLogged bool
	// absentSince: since when the address neither answers nor is discovered (zero while it is)
	absentSince time.Time
}

// tableAction: a consequence of a poll, carried out by the broker outside the table's lock.
type tableAction struct {
	kind      string // tombstone (ledger release), releaseRunner (tell the runner), resync (send the current receipt)
	tenant    string
	sandboxID string
	reason    string
	identity  RunnerIdentity
	address   RunnerAddress
}

type Table struct {
	discoverer Discoverer
	client     *runnerClient
	pools      func() map[string]*PoolConfig
	lostAfter  time.Duration
	lostRunner time.Duration
	ledger     *Ledger
	// receipts verifies a receipt token (audience sandbox-receipt)
	receipts func(token string) (*Claims, error)
	// reconcile carries out the actions of a poll (set by the broker; nil: none)
	reconcile func([]tableAction)
	logger    *slog.Logger

	mutex         sync.RWMutex
	runners       map[string][]*RunnerEntry
	sandboxes     map[string]*SandboxEntry
	identities    map[string]*addressRecord
	lostSince     map[string]time.Time
	acked         map[string]int64
	releaseAcked  map[string]time.Time
	changed       chan struct{}
	lastRefreshAt time.Time
	polled        bool
	// complete: a poll resolved every pool and every runner answered (create waits for it after the start)
	complete  bool
	createdAt time.Time

	refreshMutex     sync.Mutex
	lastRefreshStart time.Time
}

func newTable(discoverer Discoverer, client *runnerClient, pools func() map[string]*PoolConfig, ledger *Ledger,
	receipts func(string) (*Claims, error), logger *slog.Logger) *Table {
	return &Table{discoverer: discoverer, client: client, pools: pools, lostAfter: 15 * time.Second,
		lostRunner: lostRunnerSeconds * time.Second, ledger: ledger, receipts: receipts, logger: logger,
		runners: map[string][]*RunnerEntry{}, sandboxes: map[string]*SandboxEntry{}, identities: map[string]*addressRecord{},
		lostSince: map[string]time.Time{}, acked: map[string]int64{}, releaseAcked: map[string]time.Time{},
		changed: make(chan struct{}), createdAt: time.Now()}
}

// run polls until ctx ends.
func (table *Table) run(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	table.refreshIfOlder(ctx, time.Now())
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			table.refreshIfOlder(ctx, time.Now())
		}
	}
}

// refreshIfOlder polls unless a poll started after `since` (concurrent misses share one poll). The poll runs with
// its own context (its calls carry their own time limits): a caller that leaves must not turn every runner of the
// shared table into "unreachable".
func (table *Table) refreshIfOlder(ctx context.Context, since time.Time) {
	table.refreshMutex.Lock()
	if table.lastRefreshStart.After(since) {
		table.refreshMutex.Unlock()
		return
	}
	started := time.Now()
	table.lastRefreshStart = started
	actions := table.poll(context.WithoutCancel(ctx), started)
	table.refreshMutex.Unlock()
	if len(actions) > 0 && table.reconcile != nil {
		table.reconcile(actions)
	}
}

// ready tells whether create may decide on this table: the ledger is loaded, and one complete poll ran (or the start
// lies a loss grace back: a runner that never answered by then counts as lost, as everywhere else).
func (table *Table) ready() bool {
	if !table.ledger.ready() {
		return false
	}
	table.mutex.RLock()
	defer table.mutex.RUnlock()
	return table.complete || (table.polled && time.Since(table.createdAt) >= table.lostAfter)
}

// refresh polls now (a miss): one shared poll for every caller that missed before it started.
func (table *Table) refresh(ctx context.Context) {
	table.refreshIfOlder(ctx, time.Now())
}

func (table *Table) poll(ctx context.Context, started time.Time) []tableAction {
	pools := table.pools()
	type result struct {
		pool    string
		entries []*RunnerEntry
		err     error
	}
	results := make(chan result, len(pools))
	for name, pool := range pools {
		go func(name string, pool *PoolConfig) {
			resolveContext, cancel := context.WithTimeout(ctx, 2*time.Second)
			addresses, err := table.discoverer.Resolve(resolveContext, pool)
			cancel()
			if err != nil {
				results <- result{pool: name, err: err}
				return
			}
			// a runner that left the DNS (readiness while it drains, a partial answer) but held a sandbox is asked
			// directly: only its answer without the sandbox, or the loss grace, ends the sandbox
			resolved := map[string]bool{}
			for _, address := range addresses {
				resolved[address.InternalURL] = true
			}
			undiscovered := map[string]bool{}
			table.mutex.RLock()
			for _, previous := range table.runners[name] {
				if !resolved[previous.Address.InternalURL] && previous.Status != nil && previous.Status.Sandbox != nil {
					addresses = append(addresses, previous.Address)
					undiscovered[previous.Address.InternalURL] = true
				}
			}
			table.mutex.RUnlock()
			entries := make([]*RunnerEntry, len(addresses))
			var wait sync.WaitGroup
			for index, address := range addresses {
				wait.Add(1)
				go func(index int, address RunnerAddress) {
					defer wait.Done()
					address.Identity = RunnerIdentity{}
					entry := &RunnerEntry{Address: address, State: RunnerUnreachable, undiscovered: undiscovered[address.InternalURL]}
					status, proof, err := table.client.status(ctx, address)
					if err == nil {
						entry.State, entry.Status, entry.LastSeen, entry.proof, entry.answered = status.State, status, time.Now(), proof, true
					}
					entries[index] = entry
				}(index, address)
			}
			wait.Wait()
			results <- result{pool: name, entries: entries}
		}(name, pool)
	}
	collected := map[string]result{}
	for range pools {
		item := <-results
		collected[item.pool] = item
	}
	now := time.Now()
	table.mutex.Lock()
	defer table.mutex.Unlock()
	var actions []tableAction
	complete := true
	previousRunners := table.runners
	newRunners := map[string][]*RunnerEntry{}
	seenAddresses := map[string]bool{}
	var restarted []RunnerIdentity
	// released: verified runners outside the DNS that answered without a sandbox (they leave the table, their
	// bindings end now)
	released := map[string]bool{}
	for name := range pools {
		item := collected[name]
		if item.err != nil {
			complete = false
			// DNS failed: keep what this pool held, if it is fresh enough
			for _, entry := range previousRunners[name] {
				if now.Sub(entry.LastSeen) < table.lostAfter {
					kept := *entry
					kept.answered = false
					newRunners[name] = append(newRunners[name], &kept)
					seenAddresses[entry.Address.InternalURL] = true
				}
			}
			continue
		}
		previousByHost := map[string]*RunnerEntry{}
		for _, entry := range previousRunners[name] {
			previousByHost[entry.Address.InternalURL] = entry
		}
		for _, entry := range item.entries {
			if !entry.undiscovered {
				seenAddresses[entry.Address.InternalURL] = true
			}
			if entry.State != RunnerUnreachable {
				table.judgeIdentityLocked(name, entry, &restarted)
				if entry.answered && entry.verified {
					seenAddresses[entry.Address.InternalURL] = true
				}
			}
			if entry.State == RunnerUnreachable || !entry.verified {
				if !entry.undiscovered && entry.State == RunnerUnreachable {
					complete = false
				}
				previous := previousByHost[entry.Address.InternalURL]
				if previous == nil || previous.Status == nil || !previous.verified || now.Sub(previous.LastSeen) >= table.lostAfter ||
					previous.Address.Identity != table.identityOfLocked(entry.Address.InternalURL) {
					if entry.undiscovered {
						continue
					}
					if entry.State != RunnerUnreachable {
						// an answer that proves nothing: listed (never offered), no sandbox of it counts
						entry.State, entry.Status = RunnerUnverified, nil
					}
				} else {
					// keep the last proven answer for the grace, but never offer it for a bind
					kept := *previous
					kept.State, kept.undiscovered, kept.answered = RunnerUnreachable, entry.undiscovered, false
					if entry.State != RunnerUnreachable {
						kept.State = RunnerUnverified
					}
					entry = &kept
				}
			} else if entry.undiscovered {
				if entry.Status.Sandbox == nil {
					// released: a runner outside the DNS is never offered for a bind
					released[entry.Address.Identity.key()] = true
					continue
				}
				if entry.State == RunnerIdle {
					entry.State = RunnerBusy
				}
			}
			if record := table.identities[entry.Address.InternalURL]; record != nil && record.suspect {
				entry.State = RunnerSuspect
			}
			newRunners[name] = append(newRunners[name], entry)
		}
	}
	// addresses gone from discovery and silent: forget them after lostRunnerSeconds (their suspicion with them)
	for address, record := range table.identities {
		if seenAddresses[address] {
			record.absentSince = time.Time{}
			continue
		}
		if record.absentSince.IsZero() {
			record.absentSince = now
		}
		if now.Sub(record.absentSince) >= table.lostRunner {
			delete(table.identities, address)
		}
	}

	// the runners' own accounts: receipts against the ledger. Before the ledger is loaded nothing is judged: an empty
	// ledger would call every sandbox unknown and release it (a broker's restart, its first poll beside the load)
	ledgerReady := table.ledger.ready()
	var bindings []TenantEntry
	if ledgerReady {
		bindings = table.ledger.entries("")
	}
	byIdentity := map[string]*RunnerEntry{}
	accepted := map[string]RunnerSandbox{}
	for _, entries := range newRunners {
		for _, entry := range entries {
			if !entry.Address.Identity.known() {
				continue
			}
			byIdentity[entry.Address.Identity.key()] = entry
			if ledgerReady && entry.answered && entry.verified && entry.Status != nil && entry.Status.Sandbox != nil && entry.Status.Sandbox.SandboxID != "" {
				if view, ok := table.judgeReceiptLocked(entry, started, &actions); ok {
					accepted[view.SandboxID] = view
				}
			}
		}
	}
	for _, identity := range restarted {
		for _, entry := range bindings {
			if entry.identity() == identity {
				actions = append(actions, tableAction{kind: "tombstone", tenant: entry.Tenant, sandboxID: entry.SandboxID,
					reason: "runner restarted", identity: identity})
			}
		}
	}

	// the sandboxes: every ledger binding whose runner is present
	newSandboxes := map[string]*SandboxEntry{}
	liveIdentities := map[string]bool{}
	for _, binding := range bindings {
		identity := binding.identity()
		liveIdentities[identity.key()] = true
		runner := byIdentity[identity.key()]
		if runner == nil && released[identity.key()] && table.ledger.settled(binding.SandboxID, started) {
			actions = append(actions, tableAction{kind: "tombstone", tenant: binding.Tenant, sandboxID: binding.SandboxID,
				reason: "runner holds it no more", identity: identity})
			continue
		}
		if runner == nil {
			since, known := table.lostSince[identity.key()]
			if !known {
				since = now
				table.lostSince[identity.key()] = now
			}
			if now.Sub(since) >= table.lostRunner && table.ledger.settled(binding.SandboxID, started) {
				actions = append(actions, tableAction{kind: "tombstone", tenant: binding.Tenant, sandboxID: binding.SandboxID,
					reason: "runner lost", identity: identity})
			}
			continue
		}
		delete(table.lostSince, identity.key())
		previous := table.sandboxes[binding.SandboxID]
		view, confirmed := accepted[binding.SandboxID]
		if runner.answered && runner.Status != nil && !confirmed {
			reported := runner.Status.Sandbox
			if reported == nil || reported.SandboxID != binding.SandboxID {
				if table.ledger.settled(binding.SandboxID, started) {
					// the runner released it on its own (idle, deadline, drain) or lost it
					actions = append(actions, tableAction{kind: "tombstone", tenant: binding.Tenant, sandboxID: binding.SandboxID,
						reason: "runner holds it no more", identity: identity})
					continue
				}
			}
		}
		if !confirmed {
			if previous != nil {
				view = previous.View
			} else {
				view = RunnerSandbox{SandboxID: binding.SandboxID}
			}
		}
		view.SandboxID, view.Tenant, view.WorkspaceKey = binding.SandboxID, binding.Tenant, binding.WorkspaceKey
		view.Generation, view.ExpiresAt = binding.Generation, binding.ExpiresAt
		entry := &SandboxEntry{SandboxID: binding.SandboxID, Tenant: binding.Tenant, Pool: binding.Pool, Runner: runner.Address,
			View: view, Limits: view.Limits}
		if runner.Status != nil {
			entry.Draining = runner.Status.State == RunnerDraining || runner.Status.Draining
			entry.Info = runner.Status.Runner
		} else if previous != nil {
			entry.Draining, entry.Info = previous.Draining, previous.Info
		}
		if entry.Limits == nil && previous != nil {
			entry.Limits = previous.Limits
		}
		newSandboxes[binding.SandboxID] = entry
	}
	for key := range table.lostSince {
		if !liveIdentities[key] {
			delete(table.lostSince, key)
		}
	}
	// what this replica bound or changed after the poll started is newer than the poll's answers: it stays
	for id, entry := range table.sandboxes {
		if entry.insertedAt.After(started) && table.ledger.live(entry.Tenant, id) != nil {
			newSandboxes[id] = entry
		}
	}
	for id, at := range table.releaseAcked {
		if now.Sub(at) > time.Hour {
			delete(table.releaseAcked, id)
		}
	}
	for id := range table.acked {
		if newSandboxes[id] == nil && table.sandboxes[id] == nil {
			delete(table.acked, id)
		}
	}
	table.runners, table.sandboxes = newRunners, newSandboxes
	table.lastRefreshAt, table.polled = now, true
	if complete {
		table.complete = true
	}
	close(table.changed)
	table.changed = make(chan struct{})
	return actions
}

// judgeIdentityLocked checks a runner's answer against what its address answered before (see the file comment) and
// sets entry.Address.Identity and entry.verified.
func (table *Table) judgeIdentityLocked(pool string, entry *RunnerEntry, restarted *[]RunnerIdentity) {
	url := entry.Address.InternalURL
	record := table.identities[url]
	proof := entry.proof
	if !proof.signed {
		switch {
		case record != nil && record.signedOnce:
			table.suspectLocked(record, url, "an unsigned or badly signed status after a signed one")
		case proof.bad:
			record = &addressRecord{pool: pool}
			table.identities[url] = record
			table.suspectLocked(record, url, "a status signature that does not verify")
		}
		entry.verified = false
		return
	}
	if record == nil {
		record = &addressRecord{pool: pool, identity: proof.identity}
		table.identities[url] = record
	}
	// one runner process answers at one address: the same key and boot at another address is a relayed status (a
	// runner forwarding another's signed answer to draw its tokens), so both addresses turn suspect
	for otherURL, other := range table.identities {
		if otherURL != url && other.identity == proof.identity && proof.identity.known() {
			table.suspectLocked(other, otherURL, "its key and boot answered at another address too")
			table.suspectLocked(record, url, "its key and boot answered at another address too")
			entry.verified = false
			return
		}
	}
	switch {
	case record.identity == proof.identity:
	case record.identity.BootID == proof.identity.BootID:
		table.suspectLocked(record, url, "the runner's key changed without a restart")
		entry.verified = false
		return
	case record.identity.Fingerprint == proof.identity.Fingerprint:
		table.suspectLocked(record, url, "the runner kept its key across a new boot id")
		entry.verified = false
		return
	default:
		// a restart (or another pod on the address): the old identity's bindings end, they are never resumed
		if record.identity.known() {
			*restarted = append(*restarted, record.identity)
			table.logger.Info("runner restarted", "runner", entry.Address.Host, "pool", pool)
		}
		record.identity = proof.identity
	}
	record.signedOnce, record.pool, record.absentSince = true, pool, time.Time{}
	entry.Address.Identity = record.identity
	entry.verified = true
	if entry.Status != nil && !entry.Status.RequireBoundTokens && !record.unboundLogged {
		// the upgrade window only (docs/operations.md); metric sandbox_runner_accepts_unbound_tokens
		record.unboundLogged = true
		table.logger.Warn("runner accepts tokens without runner binding (RUNNER_REQUIRE_BOUND_TOKENS=0); set 1 once the upgrade is done",
			"runner", url, "pool", pool)
	}
}

func (table *Table) suspectLocked(record *addressRecord, url, reason string) {
	if !record.suspect {
		table.logger.Warn("runner suspect: never offered for a bind", "runner", url, "pool", record.pool, "reason", reason)
	}
	record.suspect, record.reason = true, reason
}

// identityOfLocked: the identity last proven at an address.
func (table *Table) identityOfLocked(url string) RunnerIdentity {
	if record := table.identities[url]; record != nil {
		return record.identity
	}
	return RunnerIdentity{}
}

// judgeReceiptLocked checks the sandbox a verified runner reports against the ledger. It answers the view when the
// receipt carries the ledger's current version; otherwise the entry is ignored (and the runner suspect, or an action
// follows: a release the runner still owes, a receipt the runner missed).
func (table *Table) judgeReceiptLocked(entry *RunnerEntry, started time.Time, actions *[]tableAction) (RunnerSandbox, bool) {
	reported := *entry.Status.Sandbox
	id, identity := reported.SandboxID, entry.Address.Identity
	record := table.identities[entry.Address.InternalURL]
	if !table.ledger.settled(id, started) {
		return RunnerSandbox{}, false
	}
	var claims *Claims
	if reported.Receipt != "" {
		var err error
		if claims, err = table.receipts(reported.Receipt); errors.Is(err, errTokenExpired) {
			// the receipt ends with the sandbox's deadline: the runner reaps it on its own; not offered, not suspicious
			return RunnerSandbox{}, false
		}
	}
	valid := claims != nil && claims.Subject == id && claims.Tenant == reported.Tenant &&
		claims.RunnerKey == identity.Fingerprint && claims.Boot == identity.BootID
	live := table.ledger.live(reported.Tenant, id)
	switch {
	case live == nil && table.ledger.tombstoned(reported.Tenant, id):
		if _, acknowledged := table.releaseAcked[id]; acknowledged {
			table.suspectLocked(record, entry.Address.InternalURL, "it reports a sandbox whose release it acknowledged")
			return RunnerSandbox{}, false
		}
		*actions = append(*actions, tableAction{kind: "releaseRunner", tenant: reported.Tenant, sandboxID: id,
			reason: "released in the ledger", address: entry.Address})
		return RunnerSandbox{}, false
	case live == nil:
		if owner := table.ledgerOwnerLocked(id); owner != "" {
			table.suspectLocked(record, entry.Address.InternalURL, "it reports a sandbox of another binding")
			return RunnerSandbox{}, false
		}
		if reported.Receipt != "" && !valid {
			table.suspectLocked(record, entry.Address.InternalURL, "its receipt does not verify or names another runner")
			return RunnerSandbox{}, false
		}
		// unknown to the ledger (bound before it existed, or a ledger that lost it): never resumed, released
		*actions = append(*actions, tableAction{kind: "releaseRunner", tenant: reported.Tenant, sandboxID: id,
			reason: "not in the ledger", address: entry.Address})
		return RunnerSandbox{}, false
	case live.identity() != identity:
		table.suspectLocked(record, entry.Address.InternalURL, "it reports a sandbox the ledger binds to another runner")
		return RunnerSandbox{}, false
	case !valid:
		table.suspectLocked(record, entry.Address.InternalURL, "its receipt is missing, does not verify or names another runner")
		return RunnerSandbox{}, false
	case claims.Version == live.Version:
		if table.acked[id] < claims.Version {
			table.acked[id] = claims.Version
		}
		return reported, true
	case claims.Version > live.Version:
		table.suspectLocked(record, entry.Address.InternalURL, "its receipt is newer than the ledger")
		return RunnerSandbox{}, false
	case claims.Version < table.acked[id]:
		table.suspectLocked(record, entry.Address.InternalURL, "it presents an older receipt than it acknowledged")
		return RunnerSandbox{}, false
	default:
		// the runner missed the PATCH of a newer version (the call failed after the ledger write): send it again
		*actions = append(*actions, tableAction{kind: "resync", tenant: reported.Tenant, sandboxID: id, address: entry.Address})
		return RunnerSandbox{}, false
	}
}

// ledgerOwnerLocked: the tenant whose ledger holds a live binding of the id ("" none).
func (table *Table) ledgerOwnerLocked(id string) string {
	for _, entry := range table.ledger.entries("") {
		if entry.SandboxID == id {
			return entry.Tenant
		}
	}
	return ""
}

// acknowledge notes the receipt version a runner accepted (bind, PATCH): an older one it presents later is a rollback.
func (table *Table) acknowledge(sandboxID string, version int64) {
	table.mutex.Lock()
	defer table.mutex.Unlock()
	if table.acked[sandboxID] < version {
		table.acked[sandboxID] = version
	}
}

// acknowledgeRelease notes that a runner confirmed the release of a sandbox: reporting it again marks it suspect.
func (table *Table) acknowledgeRelease(sandboxID string) {
	table.mutex.Lock()
	defer table.mutex.Unlock()
	table.releaseAcked[sandboxID] = time.Now()
}

// changes answers a channel closed after the next poll.
func (table *Table) changes() <-chan struct{} {
	table.mutex.RLock()
	defer table.mutex.RUnlock()
	return table.changed
}

// sandbox answers a sandbox's entry while the ledger still binds it to the same runner.
func (table *Table) sandbox(id string) *SandboxEntry {
	table.mutex.RLock()
	entry := table.sandboxes[id]
	table.mutex.RUnlock()
	if entry == nil {
		return nil
	}
	live := table.ledger.live(entry.Tenant, id)
	if live == nil || live.identity() != entry.Runner.Identity {
		return nil
	}
	copied := *entry
	copied.View.Generation, copied.View.ExpiresAt = live.Generation, live.ExpiresAt
	return &copied
}

// lookup answers the entry; on a miss it polls once and looks again.
func (table *Table) lookup(ctx context.Context, id string) *SandboxEntry {
	if entry := table.sandbox(id); entry != nil {
		return entry
	}
	table.refresh(ctx)
	return table.sandbox(id)
}

// put records a sandbox this replica just bound or changed. The runner's entry takes the sandbox as its last
// confirmed answer (a bind or PATCH is a sign of life): a missed poll right after it keeps the sandbox for the grace
// instead of falling back to the idle answer before the bind.
func (table *Table) put(entry *SandboxEntry) {
	table.mutex.Lock()
	defer table.mutex.Unlock()
	now := time.Now()
	entry.insertedAt = now
	table.sandboxes[entry.SandboxID] = entry
	for _, runner := range table.runners[entry.Pool] {
		if runner.Address.InternalURL != entry.Runner.InternalURL || runner.Address.Identity != entry.Runner.Identity {
			continue
		}
		status := RunnerStatus{Runner: entry.Info}
		if runner.Status != nil {
			status = *runner.Status
		}
		view := entry.View
		status.Sandbox = &view
		if status.State == "" || status.State == RunnerIdle {
			status.State = RunnerBusy
		}
		runner.Status, runner.LastSeen = &status, now
		if runner.State == RunnerIdle || runner.State == RunnerUnreachable {
			runner.State = RunnerBusy
		}
	}
}

// remove forgets a sandbox this replica released or found gone (the ledger's tombstone keeps it from coming back).
func (table *Table) remove(id string) {
	table.mutex.Lock()
	defer table.mutex.Unlock()
	if entry := table.sandboxes[id]; entry != nil {
		for _, runner := range table.runners[entry.Pool] {
			if runner.Address.InternalURL != entry.Runner.InternalURL {
				continue
			}
			if runner.Status != nil && runner.Status.Sandbox != nil && runner.Status.Sandbox.SandboxID == id {
				status := *runner.Status
				status.Sandbox = nil
				runner.Status = &status
			}
			if runner.State == RunnerBusy {
				runner.State = RunnerIdle
			}
		}
	}
	delete(table.sandboxes, id)
}

// markBusy notes that a runner refused a bind (until the next poll).
func (table *Table) markBusy(address RunnerAddress) {
	table.mutex.Lock()
	defer table.mutex.Unlock()
	for _, runner := range table.runners[address.Pool] {
		if runner.Address.InternalURL == address.InternalURL && runner.State == RunnerIdle {
			runner.State = RunnerBusy
		}
	}
}

// idleRunners answers the runners of a pool that may take a bind, in random order: idle, identity proven in the last
// poll, not suspect, and no live ledger binding of their identity (a bind in flight, a release the runner owes).
func (table *Table) idleRunners(pool string) []RunnerAddress {
	if !table.ledger.ready() {
		// without the ledger the bindings are unknown: nothing is offered
		return nil
	}
	bound := map[string]bool{}
	for _, entry := range table.ledger.entries("") {
		bound[entry.identity().key()] = true
	}
	table.mutex.RLock()
	defer table.mutex.RUnlock()
	var idle []RunnerAddress
	for _, runner := range table.runners[pool] {
		record := table.identities[runner.Address.InternalURL]
		if runner.State != RunnerIdle || !runner.verified || !runner.Address.Identity.known() || record == nil || record.suspect ||
			bound[runner.Address.Identity.key()] {
			continue
		}
		idle = append(idle, runner.Address)
	}
	rand.Shuffle(len(idle), func(left, right int) { idle[left], idle[right] = idle[right], idle[left] })
	return idle
}

// runnerOf answers the current address of a runner identity (nil: not present).
func (table *Table) runnerOf(identity RunnerIdentity) *RunnerAddress {
	table.mutex.RLock()
	defer table.mutex.RUnlock()
	for _, entries := range table.runners {
		for _, runner := range entries {
			if runner.Address.Identity == identity && identity.known() {
				address := runner.Address
				return &address
			}
		}
	}
	return nil
}

// suspectCounts: suspect runners per pool.
func (table *Table) suspectCounts() map[string]int {
	table.mutex.RLock()
	defer table.mutex.RUnlock()
	counts := map[string]int{}
	for _, record := range table.identities {
		if record.suspect {
			counts[record.pool]++
		}
	}
	return counts
}

// unboundCounts: verified runners per pool that accept tokens without runner binding (RUNNER_REQUIRE_BOUND_TOKENS=0).
func (table *Table) unboundCounts() map[string]int {
	table.mutex.RLock()
	defer table.mutex.RUnlock()
	counts := map[string]int{}
	for pool, entries := range table.runners {
		for _, entry := range entries {
			if entry.verified && entry.Status != nil && !entry.Status.RequireBoundTokens {
				counts[pool]++
			}
		}
	}
	return counts
}

// isSuspect: the runner behind the address is suspect.
func (table *Table) isSuspect(address RunnerAddress) bool {
	table.mutex.RLock()
	defer table.mutex.RUnlock()
	record := table.identities[address.InternalURL]
	return record != nil && record.suspect
}

// PoolView: the pool summary of GET /v1/pools and /metrics.
type PoolView struct {
	Name         string
	Total        int
	Idle         int
	States       map[string]int
	RuntimeClass string
	Runner       *RunnerInfo
	Limits       map[string]any
}

func (table *Table) poolView(name string, pool *PoolConfig) PoolView {
	table.mutex.RLock()
	defer table.mutex.RUnlock()
	view := PoolView{Name: name, RuntimeClass: pool.RuntimeClass, States: map[string]int{}}
	for _, runner := range table.runners[name] {
		view.Total++
		view.States[runner.State]++
		if runner.State == RunnerIdle {
			view.Idle++
		}
		if runner.Status != nil && view.Runner == nil {
			info := runner.Status.Runner
			view.Runner, view.Limits = &info, runner.Status.Limits
		}
	}
	return view
}

func (table *Table) snapshotAge() (time.Duration, bool) {
	table.mutex.RLock()
	defer table.mutex.RUnlock()
	if !table.polled {
		return 0, false
	}
	return time.Since(table.lastRefreshAt), true
}

// liveCounts: live bindings by tenant and pool (the ledger's).
func (table *Table) liveCounts() map[[2]string]int {
	counts := map[[2]string]int{}
	for _, entry := range table.ledger.entries("") {
		counts[[2]string{entry.Tenant, entry.Pool}]++
	}
	return counts
}

// sortedSandboxIDs (tests, diagnostics).
func (table *Table) sortedSandboxIDs() []string {
	table.mutex.RLock()
	defer table.mutex.RUnlock()
	ids := make([]string, 0, len(table.sandboxes))
	for id := range table.sandboxes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

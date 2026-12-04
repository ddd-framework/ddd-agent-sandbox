package main

// The table sandbox → pod. The runner is the source of truth: every replica asks every runner of every
// pool for GET /internal/v1/status every poll interval (2 s) and on a miss. Addresses come from the DNS of the pool's
// headless Service (or its fixed endpoint list); no Kubernetes API, no shared store. A runner that does not answer
// keeps its last entry for a short grace (lostAfter), so one missed poll does not turn a live sandbox into 410.

import (
	"context"
	"math/rand/v2"
	"net"
	"sort"
	"strconv"
	"sync"
	"time"
)

// Runner states as the runner reports them (idle, busy, releasing, draining, broken), plus "unreachable". Only an
// idle runner takes a bind.
const (
	RunnerIdle        = "idle"
	RunnerBusy        = "busy"
	RunnerReleasing   = "releasing"
	RunnerDraining    = "draining"
	RunnerBroken      = "broken"
	RunnerUnreachable = "unreachable"
)

// RunnerAddress: one runner pod.
type RunnerAddress struct {
	Pool        string
	Host        string
	InternalURL string
	DataURL     string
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
}

// SandboxEntry: one live sandbox as last seen (from its runner's status, or from a bind of this replica).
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
	lastSeen   time.Time
}

func (entry *SandboxEntry) state() string {
	if entry.Draining {
		return "draining"
	}
	return "ready"
}

type Table struct {
	discoverer Discoverer
	client     *runnerClient
	pools      func() map[string]*PoolConfig
	lostAfter  time.Duration

	mutex         sync.RWMutex
	runners       map[string][]*RunnerEntry
	sandboxes     map[string]*SandboxEntry
	changed       chan struct{}
	lastRefreshAt time.Time
	polled        bool
	// complete: a poll resolved every pool and every runner answered (create waits for it after the start)
	complete  bool
	createdAt time.Time
	// removed: sandboxes this replica released or saw gone, with the time; a poll that started before that time
	// never brings them back
	removed map[string]time.Time

	refreshMutex     sync.Mutex
	lastRefreshStart time.Time
}

func newTable(discoverer Discoverer, client *runnerClient, pools func() map[string]*PoolConfig) *Table {
	return &Table{discoverer: discoverer, client: client, pools: pools, lostAfter: 15 * time.Second,
		runners: map[string][]*RunnerEntry{}, sandboxes: map[string]*SandboxEntry{}, changed: make(chan struct{}),
		createdAt: time.Now(), removed: map[string]time.Time{}}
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
	defer table.refreshMutex.Unlock()
	if table.lastRefreshStart.After(since) {
		return
	}
	started := time.Now()
	table.lastRefreshStart = started
	table.poll(context.WithoutCancel(ctx), started)
}

// ready tells whether create may decide on this table: after one complete poll, or once the start lies a loss
// grace back (a runner that never answered by then counts as lost, as everywhere else).
func (table *Table) ready() bool {
	table.mutex.RLock()
	defer table.mutex.RUnlock()
	return table.complete || (table.polled && time.Since(table.createdAt) >= table.lostAfter)
}

// refresh polls now (a miss): one shared poll for every caller that missed before it started.
func (table *Table) refresh(ctx context.Context) {
	table.refreshIfOlder(ctx, time.Now())
}

func (table *Table) poll(ctx context.Context, started time.Time) {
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
					entry := &RunnerEntry{Address: address, State: RunnerUnreachable, undiscovered: undiscovered[address.InternalURL]}
					status, err := table.client.status(ctx, address)
					if err == nil {
						entry.State, entry.Status, entry.LastSeen = status.State, status, time.Now()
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
	complete := true
	previousRunners := table.runners
	newRunners := map[string][]*RunnerEntry{}
	newSandboxes := map[string]*SandboxEntry{}
	for name := range pools {
		item := collected[name]
		if item.err != nil {
			complete = false
			// DNS failed: keep what this pool held, if it is fresh enough
			for _, entry := range previousRunners[name] {
				if now.Sub(entry.LastSeen) < table.lostAfter {
					newRunners[name] = append(newRunners[name], entry)
				}
			}
			continue
		}
		previousByHost := map[string]*RunnerEntry{}
		for _, entry := range previousRunners[name] {
			previousByHost[entry.Address.InternalURL] = entry
		}
		for _, entry := range item.entries {
			if entry.State == RunnerUnreachable {
				if !entry.undiscovered {
					complete = false
				}
				previous := previousByHost[entry.Address.InternalURL]
				if previous == nil || previous.Status == nil || now.Sub(previous.LastSeen) >= table.lostAfter {
					if entry.undiscovered {
						continue
					}
				} else {
					// keep the last answer for the grace, but never offer it for a bind
					kept := *previous
					kept.State, kept.undiscovered = RunnerUnreachable, entry.undiscovered
					entry = &kept
				}
			} else if entry.undiscovered {
				if entry.Status.Sandbox == nil {
					// released: a runner outside the DNS is never offered for a bind
					continue
				}
				if entry.State == RunnerIdle {
					entry.State = RunnerBusy
				}
			}
			newRunners[name] = append(newRunners[name], entry)
		}
	}
	for name, entries := range newRunners {
		for _, entry := range entries {
			if entry.Status == nil || entry.Status.Sandbox == nil || entry.Status.Sandbox.SandboxID == "" {
				continue
			}
			view := *entry.Status.Sandbox
			if removedAt, removed := table.removed[view.SandboxID]; removed && removedAt.After(started) {
				// released or gone after this poll asked the runner: the answer is older than the release
				continue
			}
			newSandboxes[view.SandboxID] = &SandboxEntry{SandboxID: view.SandboxID, Tenant: view.Tenant, Pool: name,
				Runner: entry.Address, Draining: entry.Status.State == RunnerDraining || entry.Status.Draining, View: view,
				Info: entry.Status.Runner, Limits: view.Limits, lastSeen: entry.LastSeen}
		}
	}
	// what this replica bound or changed after the poll started is newer than the poll's answers: it stays
	for id, entry := range table.sandboxes {
		if entry.insertedAt.After(started) {
			newSandboxes[id] = entry
		}
	}
	for id, removedAt := range table.removed {
		if now.Sub(removedAt) > time.Minute {
			delete(table.removed, id)
		}
	}
	table.runners, table.sandboxes = newRunners, newSandboxes
	table.lastRefreshAt, table.polled = now, true
	if complete {
		table.complete = true
	}
	close(table.changed)
	table.changed = make(chan struct{})
}

// changes answers a channel closed after the next poll.
func (table *Table) changes() <-chan struct{} {
	table.mutex.RLock()
	defer table.mutex.RUnlock()
	return table.changed
}

func (table *Table) sandbox(id string) *SandboxEntry {
	table.mutex.RLock()
	defer table.mutex.RUnlock()
	if entry := table.sandboxes[id]; entry != nil {
		copied := *entry
		return &copied
	}
	return nil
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
	delete(table.removed, entry.SandboxID)
	for _, runner := range table.runners[entry.Pool] {
		if runner.Address.InternalURL != entry.Runner.InternalURL {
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

// remove forgets a sandbox this replica released or found gone; a poll that asked before now never brings it back,
// nor does the grace of its runner's last answer.
func (table *Table) remove(id string) {
	table.mutex.Lock()
	defer table.mutex.Unlock()
	table.removed[id] = time.Now()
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

// idleRunners answers the idle runners of a pool in random order.
func (table *Table) idleRunners(pool string) []RunnerAddress {
	table.mutex.RLock()
	defer table.mutex.RUnlock()
	var idle []RunnerAddress
	for _, runner := range table.runners[pool] {
		if runner.State == RunnerIdle {
			idle = append(idle, runner.Address)
		}
	}
	rand.Shuffle(len(idle), func(left, right int) { idle[left], idle[right] = idle[right], idle[left] })
	return idle
}

// sandboxesOf answers a tenant's live sandboxes sorted by id.
func (table *Table) sandboxesOf(tenant string) []*SandboxEntry {
	table.mutex.RLock()
	defer table.mutex.RUnlock()
	var result []*SandboxEntry
	for _, entry := range table.sandboxes {
		if entry.Tenant == tenant {
			copied := *entry
			result = append(result, &copied)
		}
	}
	sort.Slice(result, func(left, right int) bool { return result[left].SandboxID < result[right].SandboxID })
	return result
}

// findByWorkspace answers a tenant's live sandbox of a workspace key.
func (table *Table) findByWorkspace(tenant, workspaceKey string) *SandboxEntry {
	for _, entry := range table.sandboxesOf(tenant) {
		if entry.View.WorkspaceKey == workspaceKey {
			return entry
		}
	}
	return nil
}

func (table *Table) countLive(tenant string) int {
	return len(table.sandboxesOf(tenant))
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

func (table *Table) liveCounts() map[[2]string]int {
	table.mutex.RLock()
	defer table.mutex.RUnlock()
	counts := map[[2]string]int{}
	for _, entry := range table.sandboxes {
		counts[[2]string{entry.Tenant, entry.Pool}]++
	}
	return counts
}

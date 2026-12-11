package main

// /metrics (lean cut): state and counters in Prometheus text format, on its own listener. Labels: role, route
// template, status, tenant, pool, error code — never a sandbox id.

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
)

type metrics struct {
	mutex     sync.Mutex
	calls     map[string]float64
	refusals  map[string]float64
	creations map[string]float64
	waitSum   map[string]float64
	waitCount map[string]float64
	// reloads of the tenant file by result; tenantFileInvalid is 1 while the file on disk is refused and the previous
	// one stays in force
	reloads           map[string]float64
	tenantFileInvalid float64
	// transfer budgets (transfer.go): open streams by tenant, bytes by tenant and direction (upload: to the drive,
	// download: from it), cuts by reason, refusals by code
	transferStreams map[string]float64
	transferBytes   map[string]float64
	transferCuts    map[string]float64
	// transferThrottled: streams that waited for their tenant's byte budget
	transferThrottled map[string]float64
	transferRefused   map[string]float64
	// ledger (ledger.go): bytes sent to the store and writes by tenant and result, the largest shard per tenant
	ledgerBytes    map[string]float64
	ledgerWrites   map[string]float64
	ledgerShardMax map[string]float64
	// routing feed of the transfer role (transfer.go): seconds since its last fresh view; -1 before the first one
	feedAge float64
}

func newMetrics() *metrics {
	return &metrics{calls: map[string]float64{}, refusals: map[string]float64{}, creations: map[string]float64{},
		waitSum: map[string]float64{}, waitCount: map[string]float64{}, reloads: map[string]float64{},
		transferStreams: map[string]float64{}, transferBytes: map[string]float64{}, transferCuts: map[string]float64{}, transferThrottled: map[string]float64{},
		transferRefused: map[string]float64{},
		ledgerBytes:     map[string]float64{}, ledgerWrites: map[string]float64{}, ledgerShardMax: map[string]float64{}, feedAge: -1}
}

func (registry *metrics) setTransferStreams(tenant string, open int) {
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	registry.transferStreams[labels("tenant", tenant)] = float64(open)
}

func (registry *metrics) addTransferBytes(tenant, direction string, count int) {
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	registry.transferBytes[labels("tenant", tenant, "direction", direction)] += float64(count)
}

func (registry *metrics) addTransferCut(tenant, reason string) {
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	registry.transferCuts[labels("tenant", tenant, "reason", reason)]++
}

func (registry *metrics) addTransferThrottled(tenant string) {
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	registry.transferThrottled[labels("tenant", tenant)]++
}

func (registry *metrics) observeTransferRefused(tenant, code string) {
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	registry.transferRefused[labels("tenant", tenant, "code", code)]++
}

func labels(pairs ...string) string {
	parts := make([]string, 0, len(pairs)/2)
	for index := 0; index+1 < len(pairs); index += 2 {
		value := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(pairs[index+1])
		parts = append(parts, pairs[index]+`="`+value+`"`)
	}
	return "{" + strings.Join(parts, ",") + "}"
}

func (registry *metrics) observeCall(role, route string, status int, tenant, code string) {
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	registry.calls[labels("role", role, "route", route, "status", strconv.Itoa(status))]++
	if code != "" {
		registry.refusals[labels("tenant", tenant, "code", code)]++
	}
}

func (registry *metrics) observeCreation(tenant, pool string, created bool, waitSeconds float64) {
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	registry.creations[labels("tenant", tenant, "pool", pool, "created", strconv.FormatBool(created))]++
	if created {
		registry.waitSum[labels("pool", pool)] += waitSeconds
		registry.waitCount[labels("pool", pool)]++
	}
}

func (registry *metrics) observeReload(ok bool) {
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	if ok {
		registry.reloads[labels("result", "ok")]++
		registry.tenantFileInvalid = 0
		return
	}
	registry.reloads[labels("result", "error")]++
	registry.tenantFileInvalid = 1
}

func (registry *metrics) observeLedgerBytes(tenant string, bytes int) {
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	registry.ledgerBytes[labels("tenant", tenant)] += float64(bytes)
}

// observeLedgerWrite counts a ledger write by result: ok, conflict, budget, too_large, unavailable.
func (registry *metrics) observeLedgerWrite(tenant, result string, _ int) {
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	registry.ledgerWrites[labels("tenant", tenant, "result", result)]++
}

func (registry *metrics) observeShardMax(tenant string, bytes int) {
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	registry.ledgerShardMax[labels("tenant", tenant)] = float64(bytes)
}

func (registry *metrics) observeFeedAge(seconds float64) {
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	registry.feedAge = seconds
}

func writeSeries(builder *strings.Builder, name, kind, help string, series map[string]float64) {
	fmt.Fprintf(builder, "# HELP %s %s\n# TYPE %s %s\n", name, help, name, kind)
	keys := make([]string, 0, len(series))
	for key := range series {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		fmt.Fprintf(builder, "%s%s %s\n", name, key, strconv.FormatFloat(series[key], 'g', -1, 64))
	}
}

func (broker *Broker) serveMetrics(writer http.ResponseWriter, _ *http.Request) {
	var builder strings.Builder
	registry := broker.metrics
	registry.mutex.Lock()
	writeSeries(&builder, "sandbox_broker_requests_total", "counter", "Calls by role, route template and status.", registry.calls)
	writeSeries(&builder, "sandbox_broker_refusals_total", "counter", "Refused calls by tenant and error code.", registry.refusals)
	writeSeries(&builder, "sandbox_broker_creations_total", "counter", "Create calls by tenant, pool and whether a sandbox was bound.", registry.creations)
	writeSeries(&builder, "sandbox_broker_capacity_wait_seconds_sum", "counter", "Time creates waited for a free runner.", registry.waitSum)
	writeSeries(&builder, "sandbox_broker_capacity_wait_seconds_count", "counter", "Creates that bound a runner.", registry.waitCount)
	writeSeries(&builder, "sandbox_broker_tenant_reloads_total", "counter", "Reloads of the tenant file by result (ok, error: refused, the previous file stays).", registry.reloads)
	writeSeries(&builder, "sandbox_broker_tenant_file_invalid", "gauge", "1 while the tenant file on disk is refused and the previous one stays in force.", map[string]float64{"": registry.tenantFileInvalid})
	writeSeries(&builder, "sandbox_transfer_streams", "gauge", "Open transfer streams by tenant.", registry.transferStreams)
	writeSeries(&builder, "sandbox_transfer_bytes_total", "counter", "Transfer body bytes by tenant and direction (upload: to the drive, download: from it).", registry.transferBytes)
	writeSeries(&builder, "sandbox_transfer_cut_total", "counter", "Transfer streams cut by tenant and reason (lifetime, min_rate).", registry.transferCuts)
	writeSeries(&builder, "sandbox_transfer_throttled_total", "counter", "Transfer chunks that waited for their tenant's byte budget (throttled, not cut).", registry.transferThrottled)
	writeSeries(&builder, "sandbox_transfer_refused_total", "counter", "Transfers refused at admission by tenant and code (TRANSFER_STREAMS, TRANSFER_BUDGET).", registry.transferRefused)
	writeSeries(&builder, "sandbox_broker_ledger_write_bytes_total", "counter", "Bytes the api sent to the ledger store, by tenant (counted against limits.ledgerWriteBytesPerMinute).", registry.ledgerBytes)
	writeSeries(&builder, "sandbox_broker_ledger_writes_total", "counter", "Ledger shard writes by tenant and result (ok, conflict, budget, too_large, unavailable).", registry.ledgerWrites)
	writeSeries(&builder, "sandbox_broker_ledger_shard_bytes_max", "gauge", "The largest ledger shard of a tenant in bytes (at 80 % of 65536 the tenant's creates answer 503).", registry.ledgerShardMax)
	if broker.config.Roles["transfer"] && broker.table == nil {
		writeSeries(&builder, "sandbox_broker_routing_feed_age_seconds", "gauge", "Seconds since the transfer role's last fresh bindings feed (-1: none yet; above 5 every transfer answers 503 ROUTING_STALE).", map[string]float64{"": registry.feedAge})
	}
	registry.mutex.Unlock()
	if broker.table != nil {
		live := map[string]float64{}
		for key, count := range broker.table.liveCounts() {
			live[labels("tenant", key[0], "pool", key[1])] = float64(count)
		}
		writeSeries(&builder, "sandbox_broker_live_sandboxes", "gauge", "Live sandboxes by tenant and pool.", live)
		runners := map[string]float64{}
		tenants := broker.tenantFile()
		for _, name := range tenants.poolNames {
			view := broker.table.poolView(name, tenants.Pools[name])
			for state, count := range view.States {
				runners[labels("pool", name, "state", state)] = float64(count)
			}
		}
		writeSeries(&builder, "sandbox_broker_runners", "gauge", "Runner pods by pool and state.", runners)
		suspect := map[string]float64{}
		for pool, count := range broker.table.suspectCounts() {
			suspect[labels("pool", pool)] = float64(count)
		}
		for _, name := range tenants.poolNames {
			if _, seen := suspect[labels("pool", name)]; !seen {
				suspect[labels("pool", name)] = 0
			}
		}
		writeSeries(&builder, "sandbox_runner_suspect", "gauge", "Runners marked suspect (changed key, unsigned status after a signed one, a receipt that does not match the ledger); never offered for a bind.", suspect)
		unbound := map[string]float64{}
		unboundCounts := broker.table.unboundCounts()
		for _, name := range tenants.poolNames {
			unbound[labels("pool", name)] = float64(unboundCounts[name])
		}
		writeSeries(&builder, "sandbox_runner_accepts_unbound_tokens", "gauge", "Verified runners that accept tokens without runner binding (RUNNER_REQUIRE_BOUND_TOKENS=0): the upgrade window only, alert when it stays above 0.", unbound)
		age := map[string]float64{}
		if seconds, polled := broker.table.snapshotAge(); polled {
			age[""] = seconds.Seconds()
		}
		writeSeries(&builder, "sandbox_broker_table_age_seconds", "gauge", "Seconds since the last poll of the runners.", age)
	}
	writer.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	writer.Write([]byte(builder.String()))
}

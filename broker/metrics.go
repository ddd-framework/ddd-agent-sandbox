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
}

func newMetrics() *metrics {
	return &metrics{calls: map[string]float64{}, refusals: map[string]float64{}, creations: map[string]float64{},
		waitSum: map[string]float64{}, waitCount: map[string]float64{}, reloads: map[string]float64{}}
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
		age := map[string]float64{}
		if seconds, polled := broker.table.snapshotAge(); polled {
			age[""] = seconds.Seconds()
		}
		writeSeries(&builder, "sandbox_broker_table_age_seconds", "gauge", "Seconds since the last poll of the runners.", age)
	}
	writer.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	writer.Write([]byte(builder.String()))
}

package main

import (
	"reflect"
	"strings"
	"testing"
)

func TestYAMLSubset(t *testing.T) {
	parsed, err := parseYAML([]byte(`---
# comment
apiVersion: v1
issuer: sandbox.example   # trailing comment
pools:
  default: {service: sandbox-runner.ns.svc, runtimeClass: gvisor}
list:
- a
- "b # not a comment"
- 'it''s'
nested:
  - id: one
    scopes: [x, y,
      z]
    expiresAt: null
  - id: two
    count: 3
    ratio: 0.5
    on: true
url: "http://drive:8080"
plainurl: http://drive:8080/x
empty:
`))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"apiVersion": "v1", "issuer": "sandbox.example",
		"pools":    map[string]any{"default": map[string]any{"service": "sandbox-runner.ns.svc", "runtimeClass": "gvisor"}},
		"list":     []any{"a", "b # not a comment", "it's"},
		"nested":   []any{map[string]any{"id": "one", "scopes": []any{"x", "y", "z"}, "expiresAt": nil}, map[string]any{"id": "two", "count": int64(3), "ratio": 0.5, "on": true}},
		"url":      "http://drive:8080",
		"plainurl": "http://drive:8080/x",
		"empty":    nil,
	}
	if !reflect.DeepEqual(parsed, want) {
		t.Fatalf("got %#v", parsed)
	}
	for name, document := range map[string]string{
		"tab":       "a:\n\tb: 1",
		"anchor":    "a: &x 1",
		"block":     "a: |\n  text",
		"duplicate": "a: 1\na: 2",
		"indent":    "a: 1\n   b: 2",
		"unclosed":  "a: [1, 2",
		"two docs":  "a: 1\n---\nb: 2",
	} {
		if _, err := parseYAML([]byte(document)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestTenantFileOfTheDesign(t *testing.T) {
	file, err := parseTenantFile([]byte(`apiVersion: v1
issuer: sandbox.cluster
pools:
  default: {service: sandbox-runner.agents-sandbox.svc, runtimeClass: gvisor}
tenants:
  - id: acme
    keys:
      - {id: k7f3a9c2d1e0, sha256: ` + strings.Repeat("ab", 32) + `, scopes: [sandboxes:create, sandboxes:read, sandboxes:release, sandboxes:connect], sourceRanges: [], expiresAt: null}
    pools: [default]
    quota: {liveSandboxes: 4, createPerMinute: 60}
    limits: {maxLifetimeSeconds: 86400, maxIdleSeconds: 7200, maxExecSeconds: 1800}
    drive: {upstream: "http://clouddrive:8080", credentialFile: /secrets/drive/acme}
    network: {mode: none}
    audit: {commandText: hash}
`))
	if err != nil {
		t.Fatal(err)
	}
	tenant := file.tenantsByID["acme"]
	if tenant.Quota.ControlPerMinute != DefaultControlPerMinute || file.Pools["default"].InternalPort != 8081 ||
		!tenant.Drive.allowedHosts["clouddrive"] || file.keysByID["k7f3a9c2d1e0"].tenant != tenant {
		t.Fatalf("defaults: %+v", tenant)
	}
	for name, change := range map[string][2]string{
		"unknown key":   {"audit: {commandText: hash}", "audit: {commandText: hash, extra: 1}"},
		"unknown scope": {"sandboxes:connect]", "sandboxes:everything]"},
		"bad pool":      {"pools: [default]", "pools: [missing]"},
		"network":       {"mode: none", "mode: open"},
		"short hash":    {strings.Repeat("ab", 32), "abc"},
	} {
		broken := strings.Replace(`apiVersion: v1
issuer: x
pools: {default: {service: s}}
tenants:
  - id: acme
    keys: [{id: k7f3a9c2d1e0, sha256: `+strings.Repeat("ab", 32)+`, scopes: [sandboxes:connect]}]
    pools: [default]
    network: {mode: none}
    audit: {commandText: hash}
`, change[0], change[1], 1)
		if _, err := parseTenantFile([]byte(broken)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

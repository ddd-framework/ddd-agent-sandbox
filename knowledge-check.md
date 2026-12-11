# Knowledge check 2.0.2

Version: 2.0.2
Since: v2.0.1

## Changelog entries

- **fix(broker): a lowered transfer byte budget holds for open streams** (a stream no longer puts the limit it was
  admitted under back on the tenant's shared bucket; the bucket always runs at the limit of the tenant file in force)
  — `broker/README.md` "Transfer budgets" (bytes-per-minute row); `broker/transfer.go` comments of `bucketLocked` and
  `currentTransferBytesPerMinute`; test `TestTransferLoweredByteBudgetHoldsForOldStreams`.
- **fix(broker): expired tombstones no longer lock a tenant out of creates** (a create rewrites each full shard of its
  tenant that keeps expired tombstones without them before the 80 % check) — `broker/README.md` "Binding ledger" ›
  Shards; `ddd-module-agent-sandbox-specialist` SKILL.md troubleshooting row "`503 LEDGER_UNAVAILABLE` / `429
  LEDGER_BUDGET` / `503 CAPACITY_EXHAUSTED` `LEDGER_SHARD_FULL`"; `broker/ledger.go` comment of `pruneFullShards`;
  test `TestLedgerFullShardOfExpiredTombstonesIsPrunedBeforeACreate`.
- **docs(operations): one tenant per broker until the upgrade is complete** — `docs/operations.md` "Upgrade to 2.0"
  (hard rule), "Several applications on one service (a pool per tenant)", "Adding a tenant", "Moving an application
  from direct mode to service mode" step 2; `ddd-module-agent-sandbox-specialist` SKILL.md rule "Service hardening
  2.0".

## New symbols

None in PHP or TypeScript. The changes are Go code of the broker (`broker/transfer.go`, `broker/ledger.go`,
`broker/api.go`; not indexed): `currentTransferBytesPerMinute`, `pruneFullShards`, `mutateShard`, `shardAt`,
`hasExpiredTombstones`, `errNothingToPrune`; `broker/README.md` names their behaviour.

## Knowledge pass

Over `git diff v2.0.1..HEAD`, `## Unreleased`, `broker/README.md`, `docs/operations.md` and the skill.

- **Upgrade window (operations):** the 1.0 broker adopts a status-claimed binding without a ledger and reuses a
  workspace's sandbox without a pool check; runners with `RUNNER_REQUIRE_BOUND_TOKENS=0` accept unbound internal
  tokens. Documented as a hard rule, not fixable in 2.0 code (the 1.0 broker is the old image).
- **2.0 broker checked, no code change:** a binding comes only from the ledger (`table.go` `poll`: the sandboxes are
  built from `ledger.entries("")`, a runner's status only confirms one with a receipt that names that runner and the
  ledger's version, `judgeReceiptLocked`); a reported sandbox the ledger does not hold is released on the runner, one
  of another binding or with a foreign receipt makes the runner suspect. A ledger entry is written only by a create
  whose pool passed `tenant.allowsPool` and only for an idle runner of that pool (`api.go` `createSandbox`,
  `allocate`, `attemptBind`); workspace reuse reads `ledger.findByWorkspace(tenant.ID, …)` and requires the ledger's
  runner identity.
- **Transfer budget:** the shared bucket's rate comes from the tenant file in force on every admission and every
  chunk; a tenant removed from the file keeps the bucket's last rate (its streams' tokens are refused anyway).
  Lowering clamps the bucket's tokens to the new limit at the next chunk.
- **Tombstone prune:** only shards at or above 80 % that keep an expired tombstone are rewritten, under the shard's
  write lock with compare-and-set; a shard that another writer pruned meanwhile is not written (`errNothingToPrune`).
  The prune write counts against `limits.ledgerWriteBytesPerMinute`; a refused or failed prune leaves the create
  refused (503) and is logged. Shards full of live bindings or of unexpired tombstones stay refused, as before.
- **Verified:** `go vet ./...` and `go test ./...` in `broker/` (both new tests red against the 2.0.1 code) and
  `runner/` (vet for `GOOS=linux`; tests in the image build); broker and runner base images built with their in-image
  tests.
- **Version fields of the release:** `composer.json`, `web/package.json`, `web/i18n-keys.json`, SKILL.md
  `metadata.version`, `SandboxRunnerContract::CONTRACT_VERSION`, `deploy/k8s/base/kustomization.yaml` and
  `deploy/k8s/broker/kustomization.yaml` `newTag`; `MINIMUM_CONTRACT_VERSION` stays 0.8.0 (the HTTP contract did not
  change).
- **Compatibility ranges:** unchanged.
- **Standards:** no new token, secret, setting or foreign-input path.
- Skills updated: `ddd-module-agent-sandbox-specialist` (rule "Service hardening 2.0", troubleshooting row
  `LEDGER_SHARD_FULL`); its description is unchanged (it already names "deploying or upgrading the service" and
  `LEDGER_*`).
- References and READMEs updated: `broker/README.md`, `docs/operations.md`, CHANGELOG.md.

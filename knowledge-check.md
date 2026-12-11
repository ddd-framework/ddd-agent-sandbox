# Knowledge check 2.0.2

Version: 2.0.2
Since: v2.0.1

## Changelog entries

- **fix(broker): a lowered transfer byte budget holds for open streams** (the tenant's shared byte bucket always runs
  at `limits.transferBytesPerMinute` of the tenant file in force; a stream no longer puts the limit it was admitted
  under back on it; a tenant removed from the file keeps the bucket's last rate for its open streams) —
  `broker/README.md` "Transfer budgets" (bytes-per-minute row) and "Tenant file" › "Reload" › "A tenant removed from the
  file"; `broker/transfer.go` comments of `bucketLocked` and `currentTransferBytesPerMinute`; tests
  `TestTransferLoweredByteBudgetHoldsForOldStreams`, `TestTransferStreamOfARemovedTenantKeepsItsBucketRate`.
- **fix(broker): expired tombstones no longer lock a tenant out of creates** (a create of a full tenant rewrites each
  full shard whose expired tombstones, once dropped, bring it below 80 %; a shard that would stay full is not written;
  concurrent creates prune once; a failed prune leaves the create refused) — `broker/README.md` "Binding ledger" ›
  Shards; `ddd-module-agent-sandbox-specialist` SKILL.md troubleshooting row "`503 LEDGER_UNAVAILABLE` / `429
  LEDGER_BUDGET` / `503 CAPACITY_EXHAUSTED` `LEDGER_SHARD_FULL`"; `broker/ledger.go` comments of `pruneFullShards`
  and `prunedBelowAlert`; tests `TestLedgerFullShardOfExpiredTombstonesIsPrunedBeforeACreate`,
  `TestLedgerPruneOfAFullShardWritesOnceUnderConcurrentCreates`, `TestLedgerFullShardThatStaysFullIsNotRewritten`,
  `TestLedgerPruneAfterAnotherReplicaPrunedWritesNothing`, `TestLedgerPruneWithoutWriteBudgetFailsClosed`.
- **docs(operations): one tenant per broker until the upgrade is complete** — `docs/operations.md` "Upgrade to 2.0"
  (hard rule), "Several applications on one service (a pool per tenant)", "Adding a tenant" (removal paragraph),
  "Moving an application from direct mode to service mode"; `ddd-module-agent-sandbox-specialist` SKILL.md rules
  "Service mode 0.7" and "Service hardening 2.0".

## New symbols

None in PHP or TypeScript. The changes are Go code of the broker (`broker/transfer.go`, `broker/ledger.go`,
`broker/api.go`; not indexed): `currentTransferBytesPerMinute`, `pruneFullShards`, `prunedBelowAlert`, `mutateShard`,
`shardAt`, `hasExpiredTombstones`, `errNothingToPrune`; `broker/README.md` names their behaviour.

## Knowledge pass

Fresh-session review over `git diff v2.0.1..HEAD`, `## Unreleased`, `broker/README.md`, `docs/operations.md` and the
skill.

- **Transfer budget (checked):** `consume` reads the rate from the tenant file in force for every chunk;
  `bucketLocked` clamps the tokens to the new limit at the next chunk, so a lowering holds at once for old and new
  streams. A removed tenant (`currentTransferBytesPerMinute` 0) keeps the bucket's rate: no zero rate that would make
  a throttled chunk wait forever or spin. `admitTransfer` still passes the admitting request's tenant limit; a race
  with a reload is clamped by the next chunk. The bucket is per tenant and replica, never deleted.
- **Tombstone prune (checked, one fix):** runs only when `tenantFull`; the candidate scan reads full shards in memory
  under the read lock (no store read, no write while nothing expired). The write goes through `mutateShard` (shard
  write lock, compare-and-set, re-check of expired tombstones on the fresh copy → `errNothingToPrune`, no write when
  another writer pruned first). **Fixed:** a full shard whose expired tombstones did not bring it below 80 % was
  rewritten on every create while any tombstone expired: a write the refused create could not use, spending the
  tenant's write budget (and so its PATCH and revocations, `429 LEDGER_BUDGET`). Now `prunedBelowAlert` encodes the
  pruned copy first and only such a shard is written. The prune counts against the write budget and fails closed
  (`503 CAPACITY_EXHAUSTED`, warning logged).
- **Docs (one fix):** `docs/operations.md` said a removed tenant's sandboxes answer `410` at the edge; for a removed
  tenant the edge answers `404 SANDBOX_NOT_FOUND` (tenant check before the table), keys `401`, transfers
  `403 TRANSFER_REFUSED`, and its sandboxes are not released. Corrected, with the offload before the removal.
  `broker/README.md` now says that open streams of a removed tenant run on at the last rate.
- **Tests:** the two original tests fail on v2.0.1 (bucket back at 2 GiB; create refused 503). The new
  `TestLedgerFullShardThatStaysFullIsNotRewritten` fails on the 2.0.2 candidate before the fix (one wasted write);
  `TestTransferStreamOfARemovedTenantKeepsItsBucketRate` fails when the zero-rate guard is removed.
- **Verified:** `go vet ./...` and `go test -race ./...` in `broker/`; `go vet ./...` and `go test ./...` in `runner/`
  in `golang:1.27.4-trixie`.
- **Version fields of the release:** `composer.json`, `web/package.json`, `web/i18n-keys.json`, SKILL.md
  `metadata.version`, `SandboxRunnerContract::CONTRACT_VERSION`, `deploy/k8s/base/kustomization.yaml` and
  `deploy/k8s/broker/kustomization.yaml` `newTag`; `MINIMUM_CONTRACT_VERSION` stays 0.8.0 (the HTTP contract did not
  change).
- **Compatibility ranges:** unchanged.
- **Standards:** no new token, secret, setting or foreign-input path.
- Skills updated: `ddd-module-agent-sandbox-specialist` (rules "Service mode 0.7" and "Service hardening 2.0",
  troubleshooting row `LEDGER_SHARD_FULL`); its description is unchanged (it already names deploying or upgrading the
  service and the `LEDGER_*` answers).
- References and READMEs updated: `broker/README.md`, `docs/operations.md`, CHANGELOG.md.

## Trigger questions

| Question | Skill picked |
|---|---|
| "Every create of one tenant answers `503 CAPACITY_EXHAUSTED` with reason `LEDGER_SHARD_FULL`, but it has no live sandboxes. Why, and does it clear by itself?" | `ddd-module-agent-sandbox-specialist` (troubleshooting row `LEDGER_SHARD_FULL` → `broker/README.md` "Binding ledger") |
| "We lowered `transferBytesPerMinute` in the tenant file; do running drive transfers slow down or only new ones?" | `ddd-module-agent-sandbox-specialist` (service operation rule → `broker/README.md` "Transfer budgets") |
| "Can a second application use our sandbox broker while we are still upgrading it to 2.0?" | `ddd-module-agent-sandbox-specialist` (rule "Service hardening 2.0" → `docs/operations.md` "One tenant per broker until the upgrade is complete") |
| "How do we move an application from direct runner mode to the sandbox service without a full stop?" | `ddd-module-agent-sandbox-specialist` (rule "Service mode 0.7" → `docs/operations.md` "Moving an application from direct mode to service mode") |

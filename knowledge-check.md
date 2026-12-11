# Knowledge check 2.0.0

Version: 2.0.0
Since: v1.0.2

## Changelog entries

- **feat(runner): session namespaces** (`RUNNER_SESSION_NAMESPACES`, tmpfs per session, allowlist at claim and
  release, teardown and probe, FUSE holder per session, exit code 2 without user namespaces) — `runner/README.md`
  "Session namespaces" (layout, allowlist, release order, env table); `docs/operations.md` "Upgrade to 2.0" step 2 and
  "Measurements of the hardening (S0)"; `ddd-module-agent-sandbox-specialist` SKILL.md rule "Session namespaces 2.0"
  and the troubleshooting rows "the runner exits with code 2" and "`/healthz` `503` `broken` after a release, error
  names a mount, descriptor, namespace or probe finding".
- **fix(runner): SysV IPC counted with `SHM_INFO`, `MSG_INFO`, `SEM_INFO`** — `runner/README.md` "Release and wipe"
  and "Session namespaces"; `runner/ipc.go`, `runner/sysv_count.go` comments; `docs/operations.md` S0 row "SysV IPC
  listing".
- **feat(runner): runner identity, signed status, keys per audience, bound tokens, receipts**, and the upgrade window
  (1.0 key merged into every audience while `RUNNER_REQUIRE_BOUND_TOKENS=0`, warning, status field, broker metric) —
  `runner/README.md` "Runner identity and signed status", "Bound tokens", "Receipts", env table; `broker/README.md`
  table states (suspect, unverified) and metrics (`sandbox_runner_accepts_unbound_tokens{pool}`);
  `docs/operations.md` steps 2 and 5; SKILL.md rule "Service hardening 2.0" and the troubleshooting rows "during the
  upgrade every call of the old broker answers `401 TOKEN_INVALID`" and "`sandbox_runner_accepts_unbound_tokens{pool}`
  above 0".
- **feat(broker)!: keys per audience, binding ledger, bindings feed, `410 SANDBOX_GONE` for a lost runner** —
  `broker/README.md` "Keys and tokens", "Binding ledger", the API table (`DELETE`/`GET` `410`), "Transfer";
  `docs/operations.md` steps 1, 3, 4; SKILL.md rule "Service hardening 2.0", troubleshooting rows `LEDGER_*`,
  `ROUTING_STALE`, the broker refusing to start; the PHP side already treats `SANDBOX_GONE` as an ended session
  (`SandboxRunnerException::ENDED_SESSION_CODES`; SKILL.md row "a command answers `NO_ANSWER` …" and "a `sandbox.exec`
  job ends LOST").
- **fix (review of 2.0)** (start wipe before the start check, fail-closed survivor check, duplicate identity suspect,
  unclear ledger write read back, 10-minute tombstones, no tombstone for a refused bind, a lost runner's binding ended
  at the first `410` or create) — `runner/README.md` "Session namespaces" (Release, Start check); `broker/README.md`
  "Runner identity" (suspect), "Binding ledger" (Routing, Tombstones, Lost runner); SKILL.md rule "Service hardening
  2.0" (tombstones).
- **fix(transfer): throttle instead of cut, the runner waits out `429`, `limits.transferStreams` = 4 ×
  `quota.liveSandboxes`** — `broker/README.md` "Transfer budgets" table and metrics (`sandbox_transfer_throttled_total`);
  `runner/README.md` "Transfers"; `docs/operations.md` step 5 (the defaults that apply); SKILL.md rule "Service
  hardening 2.0".
- **feat(broker): per-tenant transfer budgets** (minimum rate corrected in this pass to 16 KiB/s) —
  `broker/README.md` "Transfer budgets" table; SKILL.md rule "Service hardening 2.0" and row "transfers answer `429
  TRANSFER_STREAMS` / `TRANSFER_BUDGET` or are cut".
- **feat(deploy)!: broker-state, Secret and ConfigMap per audience, render-deploy** (`publicKeysDirectory`,
  `legacyPublicKeysFile`, `ledgerNamespace`, `kubernetesApiCidrs`) — README.md "Service mode" (render-deploy keys);
  `SandboxDeployRenderService::renderServiceMode()` docblock; `deploy/k8s/broker-state/`, `deploy/k8s/service-mode/`
  comments; `docs/operations.md` steps 1–5 and the rollback.
- **test: `runner/test/gvisor-namespaces.sh`** — `docs/operations.md` "Tests of a release"; the script's header.
- **fix(contract): `SandboxRunnerContract::isCompatibleContractVersion()` accepts runners up to the package's major
  from `MINIMUM_CONTRACT_VERSION` on** — the class docblock; SKILL.md "Runner contract" row and troubleshooting row
  "`contract … does not serve this package`"; `docs/operations.md` steps 2 and 7.
- **fix(cache): scope-prefixed cache keys and locks** — SKILL.md rule "Cache keys and lock names built from tenant
  data carry the active database scope"; `docs/operations.md` step 6; test `SandboxCacheKeyScopeTest`.
- **Limits of 2.0** (privilege separation S1-a / W-S10, W-S2, W-S3, `measurement` not compared, no cgroup namespace,
  no `TRANSFER` credential, cluster runs open, one api replica) — `docs/operations.md` "Limits of 2.0"; CHANGELOG
  "Limits of 2.0"; SKILL.md rule "Service hardening 2.0" (names the limits section); `broker/README.md` (no lease,
  fencing or reaping in 2.0); `runner/README.md` `measurement` row ("Reported only").

## New symbols

| Symbol | Declared in | Knowledge |
|---|---|---|
| `SandboxDeployRenderService::DEFAULT_LEDGER_NAMESPACE` | src/Domain/AI/Services/Sandboxes/SandboxDeployRenderService.php | README.md |
| `SandboxDeployRenderService::KEY_AUDIENCES` | src/Domain/AI/Services/Sandboxes/SandboxDeployRenderService.php | README.md |
| `SandboxDeployRenderService::RUNNER_KEY_AUDIENCES` | src/Domain/AI/Services/Sandboxes/SandboxDeployRenderService.php | README.md |

The rest of the change is Go code of the runner and the broker (not indexed); the READMEs name its behaviour, env
variables, codes and metrics.

## Knowledge pass (a fresh session, not the one that built the change)

Done by a session that did not build the change, over `git diff v1.0.2..HEAD`, `## Unreleased`, `docs/operations.md`,
`runner/README.md`, `broker/README.md` and the plan's sandbox items S0–S3, with a review of the code.

- **Found and fixed in this pass (`fix:` commits):**
  - **Upgrade window broken (runner):** with the audience key files present, the 1.0 key file was never consulted
    (`keysOf()` took the audience set first), so every token of the 1.0 broker that still runs was refused from the
    moment the 2.0 runners were rolled out (the documented order). The legacy keys now join every audience's set while
    `RUNNER_REQUIRE_BOUND_TOKENS=0`; a key id naming two keys refuses the start. Test
    `TestRunnerUpgradeWindowAcceptsTheOldBrokersKey` (fails without the fix).
  - **`RUNNER_REQUIRE_BOUND_TOKENS=0` was not visible beyond one field of the start line:** a warning at every start,
    a warning per runner in the broker and the gauge `sandbox_runner_accepts_unbound_tokens{pool}` (test
    `TestRunnerAcceptingUnboundTokensIsCounted`).
  - **Minimum transfer rate 60 times below the plan:** 16 KiB per 60 s instead of 16 KiB/s; a 1 KiB/s trickle (T-S1)
    passed the real window and was cut only in the shortened test window. Now 16 KiB/s scaled with the window (test
    `TestTransferMinimumRateIsSixteenKiBPerSecond`).
  - **The release to 2.0.0 would fail its own checks:** with `CONTRACT_VERSION` 2.0.0, `isCompatibleContractVersion()`
    refused every 1.x runner (only 2.x and 0.8.x) and `SandboxRunnerContractTest` refused a minimum below the 1.x
    major. The rule is now "from the minimum up to the package's major" (test
    `testAMajorThatKeepsTheContractAcceptsTheRunnersOfEarlierMajors`); the minimum stays 0.8.0 (the runner's HTTP
    contract did not change).
  - **From the parallel review (Fable, APPROVE WITH CHANGES, ten findings), each with a test:** the start wiped only
    after the start check, whose probe requires an empty workspace, so a restart with leftovers crash-looped
    (`TestStartUpWipesAPopulatedWorkspace`, `TestStartUpWipesBeforeTheStartCheck` under gVisor); the survivor check
    and the probe's teardown passed over unreadable entries and errors (now only a gone process or a zombie;
    `TestSandboxSurvivorsFailClosed` — under gVisor a zombie's entries answer `EACCES`, found by running
    `gvisor-namespaces.sh`); tombstones lived until the sandbox's deadline + 300 s and each failed bind wrote one, so
    about 400 creates a day filled a tenant's shard, with a misleading "shorter token lifetimes" hint
    (`TestTombstonesAreShortAndFailedBindsLeaveNone`); a stream over the byte budget was cut mid-stream, the runner
    did not repeat a `429`, and 8 streams per tenant starved a drive installation with more than two syncing
    sandboxes (`TestTransferByteBudgetThrottlesAndRefuses`, `TestTransferRetriesAfter429`,
    `TestTransferLimitsInTheTenantFile`); the control plane answered `410` for a lost runner's sandbox while a create
    of its workspace key answered `503` for up to 60 s more, and the comment claimed it never came back
    (`TestLostRunnerBindingEndsAtTheFirst410AndCreateBindsAnew`); one runner identity at two addresses was not
    suspicious (`TestDuplicateRunnerIdentityMakesBothSuspect`); an unclear ledger `Put` left memory behind the store
    (`TestUnclearLedgerWriteReadsTheShardBack`). Not done: an own audience for the bindings feed (it shares the status
    audience; named under "Limits of 2.0"). The flaky T-S1 test (`TestTransferTrickleStreamsDoNotStarveAnotherTenant`,
    a refusal counted as a cut when its connection closed first, slots freed before all calls arrived) now waits for
    the broker's refusal count.
  - **Docs:** every "1.1" / "1.1.0" of the hardening renamed to 2.0; `docs/operations.md` upgrade order corrected
    (PHP first, so no `check-runner` reports a 2.0 runner as incompatible; keys before the runners; the runner needs
    the 1.0 key file for the window), the transfer and ledger defaults that apply, the outage of each step, a rollback
    in order with its outage, "Limits of 2.0"; CHANGELOG limits and footer.
- **Verified in code:** audiences are separate key sets on both sides (two audiences with one key refuse the broker's
  start); receipts are accepted by the runner only for its own key and boot, the bound sandbox, tenant and change, and
  only with a higher version; the broker accepts a runner's entry only with the ledger's current version and marks an
  older or foreign receipt suspect; ledger writes fail closed (`503 LEDGER_UNAVAILABLE`, nothing routes or binds before
  the load), budget refusals never hit a release (it waits without holding its shard); the transfer role refuses on a
  view older than 5 s; a session's tmpfs, IPC and network namespace end with its last process, the release waits for
  that (15 s) and probes as the next, the released and the probe uid; every error of claim or release leaves the runner
  `broken`. The PHP cache-key prefix is empty without an active scope (keys byte-identical, `SandboxCacheKeyScopeTest`).
- **Accepted as documented:** `410 SANDBOX_GONE` for a lost runner makes the PHP side drop the session and create
  again; while the ledger binding is still live (up to `lostRunnerSeconds`) the create answers `503` and is repeated
  over the outage window, a returning runner's sandbox is attached (`created: false`). The status signing key sits on
  the edge and transfer roles too (a status token reads a runner's status, nothing else).
- **Version fields of the release:** `composer.json` `version`, `web/package.json` `version`, `web/i18n-keys.json`
  `version`, SKILL.md `metadata.version`, `SandboxRunnerContract::CONTRACT_VERSION` (release.yml checks it);
  `MINIMUM_CONTRACT_VERSION` stays 0.8.0. The base image tags `deploy/k8s/base/kustomization.yaml` (runner `0.2.0`) and
  `deploy/k8s/broker/kustomization.yaml` (broker `0.7.0`) are stale defaults (overlays and `render-deploy` set their
  own); set them to 2.0.0 with the release.
- **Compatibility ranges:** the sandbox admits `mgamadeus/ddd-agents` and `mgamadeus/ddd-clouddrive` `>=1.0.0 <2.0.0`
  (1.1.6 and 1.0.6 pass); neither they nor `mgamadeus/ddd-agent-browser` (1.0.3) constrain the sandbox; the npm
  package's peers (`@mgamadeus/ddd-admin-ui` `<1`, `@mgamadeus/ddd-web` `<1`) are unaffected.
- **Standards:** the broker's Ed25519 JWTs are the Go service's own token format since 0.7 (outside PHP's
  `JWTPayload`); no new PHP token, link or secret format.
- Skills new or updated, their `description` triggers: `ddd-module-agent-sandbox-specialist` (rules "Session
  namespaces 2.0", "Service hardening 2.0" with the upgrade order and limits, "Runner contract", troubleshooting rows
  for the upgrade window and unbound tokens); its description already names session namespaces, keys per audience,
  binding ledger, transfer budgets, "deploying or upgrading the service", "the runner exits at start or goes broken",
  "LEDGER_* or ROUTING_STALE answers", "a 429 TRANSFER_*", "rollout order".
- References and READMEs updated: `docs/operations.md` (new), `runner/README.md`, `broker/README.md`, README.md,
  CHANGELOG.md.
- Stale knowledge removed (renamed or removed symbols, contradictions, packages that link here): the single-key broker
  variables (`BROKER_SIGNING_KEY_FILE`, `BROKER_SIGNING_KEY_ID`, `BROKER_PUBLIC_KEYS_FILE`) and `publicKeysFile` are
  named only as refused; "1.1"/"1.2" release names of the hardening replaced; no other package names the sandbox's
  deployment.
- Trigger questions (1–2 per feature, a fresh session picks the right skill):
  - "Our sandbox runner pod exits with code 2 right after the update, what is wrong?" → `ddd-module-agent-sandbox-specialist`
  - "In which order do we roll out the sandbox broker, runners and keys for the new release, and how do we roll back?"
    → `ddd-module-agent-sandbox-specialist` (→ `docs/operations.md`)
  - "Every sandbox call answers 401 TOKEN_INVALID after we deployed the new runners" → `ddd-module-agent-sandbox-specialist`
  - "Creates answer 429 LEDGER_BUDGET / 503 LEDGER_UNAVAILABLE" → `ddd-module-agent-sandbox-specialist`
  - "Transfers of one tenant get cut or 429 TRANSFER_STREAMS" → `ddd-module-agent-sandbox-specialist`
  - "After the update a runner pod restarts in a loop with a probe finding in /workspace" →
    `ddd-module-agent-sandbox-specialist`
  - "check-runner says contract does not serve this package after the runner update" → `ddd-module-agent-sandbox-specialist`
  - "A worker serves several tenant databases; are the sandbox's cache keys separated?" →
    `ddd-module-agent-sandbox-specialist` (rule) with `ddd-service-specialist` (database scopes)

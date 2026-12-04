# Knowledge check 0.7.0

Version: 0.7.0
Since: v0.6.1

## Changelog entries

- **Contract 0.7 (breaking for mixed versions)** (`CONTRACT_VERSION` / `MINIMUM_CONTRACT_VERSION` 0.7.0, dev runner
  `0.7.0-dev`, `check-runner` refuses 0.6.x beside 0.7 and the reverse; runner first) — README › Drive store › "Rollout
  order" (0.7.0 raises the minimum) and › "Runner contract" (mixed refusal, dev runner); AGENTS.md › Rules; skill
  `ddd-module-agent-sandbox-specialist`: row "Runner contract" and Troubleshooting row "`contract … does not serve this
  package`" (0.7 refuses every 0.6.x runner and the reverse, `0.7.0-dev` beside 0.7.0).
- **Transport `service` (PHP client)** (port `SandboxRunnerTransport`, `SandboxDirectRunnerTransportService`,
  `SandboxServiceRunnerTransportService`, settings `AI.Sandbox.runner.transport` / `service.*` and env, exec start +
  events with cursor, drive requests and `continue`, retries, outage window, `created: false` / `ALREADY_RESTORED`
  never released, `restoreState`, `SandboxLiveWorkspaceStore::attachLiveSession()`, `SandboxServiceContract` in
  `check-runner`) — README › Installation (config keys and env), › "Transports" (table, shared HTTP layer, handle, PHP
  API) and › "Service mode" ("What the client relies on", outage window); skill rows "HTTP client", "Transports",
  Rules "Transport", Troubleshooting rows for `the sandbox service is not configured`, `API … does not serve this
  package`, `TOKEN_INVALID`, `409 NOT_RESTORED`, `502 UPSTREAM_UNCLEAR`, `NO_ANSWER`.
- **Sandbox service (runner and broker)** (`RUNNER_API_MODE` `direct` / `service` / `both`, broker roles `api,edge` and
  `transfer`, `restoreState`, `409 NOT_RESTORED`, `clientExecId`, repeatable `continue`, `503 UNAVAILABLE` vs
  `502 UPSTREAM_UNCLEAR`, create 503 until the first full poll, direct routes never see a service sandbox) —
  `runner/README.md` › "Service mode" (tokens, data plane, internal port, execs as resources) and › Kubernetes;
  `broker/README.md` (roles, run, tenant file, keys and tokens, routes, table, transfer, tests, "Not in version 1");
  README › "Service mode"; skill row "Sandbox service" and Troubleshooting row "create answers `503 UNAVAILABLE`".
- **Deploy of the service (0.7 prerequisite): exactly one broker replica, strategy `Recreate`** (`render-deploy`
  refuses `brokerReplicas` ≠ 1, requires `brokerDigest` and `transferClusterIP`, `ingress: []`,
  `drive-ingress-from-transfer.example.yaml`, apply order; upgrade runner → broker → PHP) — README › "Service mode"
  (prerequisite, "Images", "Rendering", upgrade order); `broker/README.md` (prerequisite, "Not in version 1"); AGENTS.md
  › Rules (runner → broker → PHP); skill Rules "Service mode 0.7", Commands row `app:agent-sandbox:render-deploy`,
  Troubleshooting row "restores or uploads refused by the drive after the move to the service".
- **Broker image and service tests** (`ghcr.io/ddd-framework/ddd-agent-sandbox-broker:X.Y.Z`, compose test in
  `deploy/compose/`, `runner/test/service-e2e.sh`, CI jobs broker and test kit) — README › "Service mode" › "Images" and
  › Development (Go commands, compose test, CI jobs); AGENTS.md › Layout (`broker/`, `deploy/compose/`); skill rows
  "Sandbox service" and "Service test".
- **Breaking (PHP API):** per-session methods of `SandboxRunnerClientService` take a `SandboxRunnerHandle`;
  `SandboxSession` / `SandboxRunnerClaim` `getRunnerHandle()` / `setRunnerHandle()`; a 0.6 cached session reads as a
  `direct` handle; `continueExec()` takes `seq` or `execId` — README › "Transports" › "PHP API of the client (breaking
  in 0.7)"; skill row "HTTP client" and Troubleshooting row "a host's own call of `SandboxRunnerClientService` fails
  with a TypeError after 0.7".

## New symbols

| Symbol | Declared in | Knowledge |
|---|---|---|
| `SandboxDirectRunnerTransportService` | src/Domain/AI/Services/Sandboxes/Transports/SandboxDirectRunnerTransportService.php | .claude/skills/ddd-module-agent-sandbox-specialist/SKILL.md |
| `SandboxHttpTransportService` | src/Domain/AI/Services/Sandboxes/Transports/SandboxHttpTransportService.php | .claude/skills/ddd-module-agent-sandbox-specialist/SKILL.md |
| `SandboxRunnerHandle` | src/Domain/AI/Entities/Sandboxes/SandboxRunnerHandle.php | .claude/skills/ddd-module-agent-sandbox-specialist/SKILL.md |
| `SandboxRunnerTransport` | src/Domain/AI/Services/Sandboxes/SandboxRunnerTransport.php | .claude/skills/ddd-module-agent-sandbox-specialist/SKILL.md |
| `SandboxServiceContract` | src/Domain/AI/Entities/Sandboxes/SandboxServiceContract.php | .claude/skills/ddd-module-agent-sandbox-specialist/SKILL.md |
| `SandboxServiceRunnerTransportService` | src/Domain/AI/Services/Sandboxes/Transports/SandboxServiceRunnerTransportService.php | .claude/skills/ddd-module-agent-sandbox-specialist/SKILL.md |
| `SandboxServiceSettings` | src/Domain/AI/Entities/Sandboxes/SandboxServiceSettings.php | .claude/skills/ddd-module-agent-sandbox-specialist/SKILL.md |

## Knowledge pass (a fresh session, not the one that built the change)

- Checked by: a fresh session that did not build the change; read `CHANGELOG.md` `## Unreleased`, `git diff v0.6.1`
  and the untracked files (`broker/`, `deploy/compose/`, `deploy/k8s/broker/`, `deploy/k8s/service-mode/`, the new
  runner files, the transports and the new VOs), and checked the statements against `SandboxRunnerClientService`
  (handle signatures, `continueExec()` exec reference), `SandboxSession` / `SandboxRunnerClaim` (handle accessors, the
  0.6 cache fallback), `SandboxLiveWorkspaceStore::attachLiveSession()` and the CI / release workflows.
- Skills new or updated, their `description` triggers: no new skill. `ddd-module-agent-sandbox-specialist`: the
  description names the sandbox service (broker, `RUNNER_API_MODE`, transports direct / service,
  `SandboxRunnerHandle`, compose test) and the triggers "deploying or testing the sandbox service or broker", "moving
  code to SandboxRunnerHandle", "restores answer 403 or NOT_RESTORED" (1021 characters, double quoted, no `#`). New
  rows "Sandbox service" and "Service test"; row "HTTP client" names the 0.7 API break; the direct transport no longer
  called "0.6 contract" (it is the unchanged direct runner API of contract 0.7); Commands row `render-deploy` names the
  service overlay; new Troubleshooting row for the TypeError of host code; contract row names the 0.6/0.7 refusal.
- References and READMEs updated: README › Drive store › "Rollout order" (0.7.0), › "Transports" (PHP API of the
  client), › "Service mode" (broker image), › "Runner contract" (0.7.0 and the mixed refusal), › Development (broker and
  test kit Go commands, compose test, CI jobs); `runner/README.md` › Kubernetes (`deploy/k8s/service-mode/`,
  `deploy/k8s/broker/`); AGENTS.md (intro, Layout rows `broker/`, `deploy/compose/`, transports, rollout rule);
  CHANGELOG (entry "Broker image and service tests", which the release adds and no entry named).
- Stale knowledge removed: "0.6 contract" for the direct transport in the skill; README › "Runner contract" and Drive
  store › "Rollout order" named only 0.6.0 as protocol minor; AGENTS.md named only "runner first, then PHP" and no
  broker. References to a design document that is not in the repository (design section numbers in
  `broker/README.md`, requirement ids in `runner/README.md` › Service mode) removed. `web/` needs no change (the admin
  screens read the same administration answers on both transports).
- Trigger questions (1–2 per feature, a fresh session picks the right skill):
  1. "Can I deploy the PHP of ddd-agent-sandbox 0.7 before the new runner image?" → `ddd-module-agent-sandbox-specialist`
     ("choosing the runner image tag or rollout order"); README › Runner contract: no, runner 0.7 first, a 0.6.x
     runner is refused.
  2. "How do I switch our agents from the runner pods to the sandbox service?" → same skill ("deploying or testing the
     sandbox service or broker"); README › Transports (`AI.Sandbox.runner.transport` = `service`, `service.*` env) and
     › Service mode.
  3. "How many broker replicas can I run, and in which order do I apply the service overlays?" → same skill (Rules
     "Service mode 0.7"); README › Service mode: one `api,edge` replica (`Recreate`), broker → runner overlay → drive
     ingress; upgrade runner → broker → PHP.
  4. "Our code calls `SandboxRunnerClientService::execute()` with an address and a session id and fails after the
     update — what changed?" → same skill ("moving code to SandboxRunnerHandle"); README › Transports › PHP API of
     the client.
  5. "How do I run the sandbox service end to end on my machine?" → same skill ("deploying or testing the sandbox
     service or broker"); README › Development: `deploy/compose/up.sh`, `runner/test/service-e2e.sh`.
  6. "A shell call answers `409 NOT_RESTORED` after 60 s on the service transport." → same skill (trigger
     "NOT_RESTORED"); Troubleshooting row: another process restores the shared sandbox, nothing is released.

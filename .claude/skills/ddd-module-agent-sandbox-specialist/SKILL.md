---
name: ddd-module-agent-sandbox-specialist
description: "Installs/extends ddd-agent-sandbox: the runner (gVisor, namespaces, /healthz), the sandbox service (broker, keys per audience, binding ledger, drive credentials, ingress listener), store ports SandboxWorkspaceStore, SandboxLiveWorkspaceStore, the drive store on ddd-clouddrive (working copy, X-Drive-Token, mounts), file changes, session rules, image.yaml, build-image, render-deploy, admin SandboxesControllerTrait, agent.sandbox.shell, background jobs, Agent.Sandbox skills. Use when adding the sandbox, deploying/upgrading the service, moving to multi-tenant drives, the broker refuses a tenant file, a runner breaks, LEDGER_*, ROUTING_STALE, 429 TRANSFER_*, check-runner fails, rollout order, restores 403/NOT_RESTORED, a save names failed paths, sessions are busy or claimed often, a command runs as a job, network, file lifetimes, drive changes miss the sandbox, a large drive starts slowly, files not local (drive get), typst misses a mount font, a shell call shows no outcome or the turn-end card has wrong files."
metadata:
  author: mgamadeus
  version: "3.7.0"
  framework: mgamadeus/ddd-agent-sandbox >= 0.4.0
---

# Agent sandbox

> Base patterns: See core skills in vendor/mgamadeus/ddd. Agent tools: ddd-module-agents-tools-specialist.

## Pieces

| Piece | Class / file |
|---|---|
| Runner contract | `runner/README.md`; `SandboxRunnerContract` (`CONTRACT_VERSION` = package version; from 1.0: ≥ `MINIMUM_CONTRACT_VERSION` and a major up to the package's, a minor only adds; `MINIMUM_CONTRACT_VERSION` stays 0.8.0 while the runner's HTTP contract is unchanged (2.0 broke the deployment, not the contract), so a 2.x package reads 1.x and 0.8.x runners; while 0.x the same minor as `CONTRACT_VERSION`) |
| HTTP client | `SandboxRunnerClientService` (`getTransportName()`, `getTransport()`, `useTransport()`; direct: `resolveRunnerAddresses($pool)`, `claimSession()`, `readHealth()`; service: `createSandbox()`; per session by `SandboxRunnerHandle`: exec, continue, jobs, files, manifest, drive, release, admin reads; breaking in 0.7: these took `(runnerAddress, sessionId)`, `continueExec()` takes the exec reference (`seq` direct, `execId` service), `SandboxSession` / `SandboxRunnerClaim` carry the handle (`getRunnerHandle()`, `setRunnerHandle()`), a session cached by 0.6 reads as a direct handle (`SandboxRunnerHandle::forDirectSession()`); callers of only `SandboxWorkspacesService` and the stores are unaffected) |
| Transports | port `SandboxRunnerTransport`: `Transports\SandboxDirectRunnerTransportService` (pods, the direct runner API, unchanged since 0.6), `Transports\SandboxServiceRunnerTransportService` (service API v1: `X-API-Key` control plane, `url` + Bearer token data plane, `extraHeaders`, `waitSeconds`, exec start + events with cursor, `request` → `{status: DRIVE_REQUESTS, execId}`, token refresh, fresh-pod restore retries, a random `clientExecId` per start, start / `continue` / create repeated over the outage window (> 5 failures in a row AND ≥ 60 s); `created: false` or `ALREADY_RESTORED` → never released for an own failure (`SandboxRunnerClaim::$isSelfCreated` false), `restoreState` decides: `done` attach (`SandboxRunnerClaim::$isAttached`, `SandboxLiveWorkspaceStore::attachLiveSession()`), `running` wait 1 s / max 60 s, `none` restore here; an unclear restore reads `restoreState`, never releases); both extend `Transports\SandboxHttpTransportService` (the shared HTTP layer: time limits, error answers → `SandboxRunnerException`, no redirects, UNREACHABLE = never connected vs NO_ANSWER = may have run); `SandboxRunnerHandle` (transport, url, sandboxId, token, tokenExpiresAt, pool) kept with `SandboxSession`; `SandboxServiceSettings`, `SandboxServiceContract` (API `v1`) |
| Sandbox service | runner `RUNNER_API_MODE` `direct` (default) / `service` (token-checked sandbox routes, internal routes on 8081) / `both` (`runner/README.md` "Service mode"); broker `broker/` (roles `api,edge` and `transfer`, image `ghcr.io/ddd-framework/ddd-agent-sandbox-broker:<version>`, pinned by digest; `broker/README.md`); Kustomize `deploy/k8s/broker/`, `deploy/k8s/broker-state/` (ledger namespace and RBAC), `deploy/k8s/service-mode/`; operation: tenant-file reload (`BROKER_TENANTS_RELOAD_INTERVAL`, `SIGHUP`; `broker/README.md` "Reload"), ingress listener `BROKER_INGRESS_LISTEN` ("Ingress listener"), runner `/healthz` `apiMode` |
| Service test | `deploy/compose/up.sh` (broker, transfer, two runners `service` / `both`, fake drive, toolbox; throwaway keys), `runner/test/service-e2e.sh` (end-to-end and negative checks), `deploy/compose/down.sh`; test kit `deploy/compose/testkit` (`fakedrive`, `sbxtool`) |
| Workspaces | `SandboxWorkspacesService`: `runShellCommand()`, `readBackgroundJob()`, `readWorkspaceFileBytes()`, `SandboxWorkspacesService::findListedWorkspaceFileSize()` (a file's size from its folder's listing, no shell), `SandboxWorkspacesService::findWorkspaceFileSizeBeforeRead()` (the size before a capped read: the listing first, so the picture reads of `viewWorkspaceImages` and the workspace picture reader do not need the shared files shell a parallel call of the step may hold; a `stat` in that shell only when the listing cannot tell, a cut listing or a runner without the route; null = no such file; never a read without the size known), `runFilesToolCommand()` (the file tools' shell; on `SHELL_BUSY` tried again `SandboxWorkspacesService::FILES_SHELL_BUSY_ATTEMPTS` times, `SandboxWorkspacesService::FILES_SHELL_BUSY_RETRY_PAUSE_MICROSECONDS` apart, then a temporary refusal `SandboxWorkspacesService::FILES_SHELL_BUSY_REFUSAL`), `writeWorkspaceFileBytes()`, `buildStateNoteOnce()`, `releaseSession()`, `offloadAllSessions()`, `sweepWorkspaces()`, `expireWorkspaces()`, `createWorkspaceFromFiles()`, `deleteWorkspace()`, `seedPreloadContent()` |
| Store | port `SandboxWorkspaceStore` (tag `ai.sandbox_workspace_store`, chosen by `AI.Sandbox.workspaces.store`); built in: `SandboxManifestWorkspaceStoreService` (`manifest`) |
| Live store | port `SandboxLiveWorkspaceStore` (extends the store port): claim, record, save, CLI pause, release commit, turn-end commit, pull, state note, reset of the keys it serves live (`isLiveWorkspace()`); breaking in 0.8: `answerPausedCommand()` takes an optional `?callable $continueExec` (the window's continue), an own implementation adds it; call context `SandboxWorkspacesService::setCallContext()` (`SandboxCallContext`) |
| Drive store | beside ddd-agents 1.x, 2.x or 3.x and ddd-clouddrive 1.x or 2.x (client of the drive service): `SandboxDriveWorkspaceStoreService` (`drive`, `Services\Sandboxes\Agents\Drive\`), `SandboxDriveWorkingCopyListener`, `SandboxDriveLibrarySeedService` (overridable `buildLibraryScopeKeys()`), `SandboxDriveMigrationService`; config `AI.Sandbox.drive.*` |
| Drive calls | `runAsOperator()`: the operator's USER call context (host's `DriveCallContextProvider`), also from workers and consoles; own lookups (`agentSpace:<id>`, `evalScratch:<key>`, space by id) SYSTEM `sandbox`, seed SYSTEM `sandbox-library-seed`, migration SYSTEM `sandbox-migration` |
| Drive save | `stageChanges()` in chunks of `DriveWorkingCopiesService::MAX_STAGED_CHANGES` → `SandboxDriveStagingResult` (staged uploads, failure line per refused path) → runner PUTs to the service's staged-blob routes with `X-Drive-Token` (whole or parts) → PHP `DriveWorkingCopiesService::completeStagedBlob()` (parts from `buildPartEtagList()`); a refusal fails only its path (`describeDriveRefusal()`, `describeUploadFailure()` with the runner's `reasonCode`); the save throws `SandboxDriveSaveIncompleteException` (`failedPaths`, `failedLines`) after saving the rest, and `commitDriveChanges()` commits the other paths and reports each failed one in `refusedLines` as `<path>: not saved (<reason>); …` (`buildNotSavedLine()`; summary, CLI answer, turn-end note, error log); every path failed → the error stands |
| Drive restore | restore URLs carry the working-copy token in the fragment `#driveToken=<token>`; the runner (≥ 0.6.0) moves it into `X-Drive-Token`; stream mode reads through `readRestoreBlob()` |
| Rights | `SandboxAccountRights::USE_SANDBOX` (`useSandbox`) on `agent.sandbox.shell` and in `Agent.Sandbox.Shell` |
| Rules per workspace | `SandboxSessionRulesService::findRulesOfWorkspace()` → `SandboxSessionRules` (pool, timeout caps, background jobs, environment) |
| Admin | `SandboxesControllerTrait` → `SandboxesAdminService` (guard, audit, file delivery) → `SandboxAdministrationService` (runner, store); port `SandboxWorkspaceActivity` (tag `ai.sandbox_workspace_activity`) |
| Agent part | `SandboxShellMCPPackage` (`agent.sandbox.shell`), `SandboxAgentWorkspaceKeysService`, `SandboxSettledTurnFlushListener`, `SandboxAgentEvalWorkspaceParticipantService`, `SandboxAgentWorkspaceActivityService` |
| Long commands | beside ddd-agents' `AgentBackgroundJobProviderInterface`: `SandboxShellMCPPackage::shell()` follows a command of an admitted root conversation for `AI.backgroundJobs.detachWindowSeconds` (30; `background: true` `AI.Sandbox.shell.backgroundStartWindowSeconds` 5), then registers a job `sandbox.exec` (`<sandboxId>:<execId>`) via `AgentBackgroundJobsService::startJob()`; port `SandboxDetachableExecTransport` (service transport only; answers `SandboxExecWindowResult` = ended / paused for the host / still running after the window, with `outputSoFar`, and `SandboxExecView` = one read of a detached command: running, paused with `driveRequests` (`SandboxExecDriveRequests` of `SandboxExecDriveRequest`), finished with `result`; README "Long commands as background jobs"), marks `SandboxDetachedExec` / `SandboxDetachedExecs` in `sandboxWorkspace.detachedExecs.<key>`, reference parts `SandboxDetachedExecReference`, the tool's check `SandboxDetachingDecision` (`decideDetaching()`), window helpers `SandboxExecWindowContinuation` / `SandboxExecOutputCollector` (no services); `Agents\BackgroundJobs\SandboxExecBackgroundJobProviderService` (read without claim, LOST, refused drive verbs, outcome + save, cancel); direct transport: `background: true` read once after 5 s |
| Images | `ghcr.io/ddd-framework/ddd-agent-sandbox-runner:<version>` (toolkit `base`) and `:<version>-full` (LibreOffice, Chromium headless shell, Node, Typst, fonts, the full Python list), same tag as the Composer package; every Debian package from a pinned snapshot date (`DEBIAN_SNAPSHOT`, read without the Valid-Until check, so an old snapshot still builds); a project image (`image.yaml` `base: base` / `full`) builds `FROM` the matching tag (`SandboxImageConfigService::renderDockerfile()`: `SandboxRunnerContract::CONTRACT_VERSION`, which the release sets to the package version, plus `-full`) and is tagged `<version>-<short hash>` (`buildImageTag()`); Node packages of `image.yaml` are installed in a stage of their own (`SandboxImageConfigService::NODE_BUILD_IMAGE`, the runner image has no npm): `npm` below `SandboxImageConfigService::NPM_PACKAGES_DIRECTORY` (programs in `/usr/local/bin`, libraries on `NODE_PATH`), `nodeProjects` (`{source, target, pnpm}` = `SandboxImageConfigService::NODE_PROJECT_KEYS`, full only: a project folder's `package.json` and lockfile installed exactly as locked into `/opt/<name>` (`SandboxImageConfigService::NODE_PROJECT_TARGET_PATTERN`, not `/opt/node`, `/opt/pw-browsers` or the `npm` folder, one project per target), `pnpm` an exact version (`SandboxImageConfigService::EXACT_VERSION_PATTERN`) for `SandboxImageNodeProject::LOCKFILE_PNPM`, without it `SandboxImageNodeProject::LOCKFILE_NPM`; read into `SandboxImageConfig::$nodeProjects`, `SandboxImageNodeProjects` of `SandboxImageNodeProject`, `findByTargetDirectory()`; install scripts never run, a `.npmrc` is never copied, the lockfile counts for the hash) so a session without network type-checks and tests the project's own sources |
| File changes of a call | `SandboxCallChangesService` (limits from `AI.fileChanges`: `textMaxBytesPerSide`, `maxDiffedFilesPerCall`, `diffTimeBudgetMilliseconds`, `enabled`; binary endings never read) → `SandboxDriveChanges` (created folders included); `SandboxShellMCPPackage` hands them to ddd-agents as `AIConversationFileChangeDrafts`; `Agents\Trace\SandboxTraceStepEnricherService` (ddd-agents' `AgentTraceStepEnricher`) adds the terminal block of a `shell` step (read through `SandboxShellResultReader`) and marks `writeWorkspaceFile` / `editWorkspaceFile` steps (and stored steps of the old names writeFile, editFile) as file edits; the changed files themselves the trace of ddd-agents attaches from the recorded file changes |
| Outcomes of the workspace tools (conversation view, ddd-agents 0.46.x since 0.8.35) | `SandboxShellMCPPackage::buildCallOutcome()` (a `ToolCallOutcome`; the command label `SandboxShellMCPPackage::buildCommandLabel()`: one line, cut to ddd-agents' label length, an address in it kept as host and path (`ToolCallOutcomeText::shortenAddress()`, no query); saved files counted under `SandboxShellMCPPackage::OUTCOME_UNIT_FILES`), reported through `AgentToolCallProvenance::reportOutcome()` at the end of `finishResponse()` (the answer stays as it is): `shell` → `sandbox.commandRan` (target COMMAND, one line; DONE exit 0, FAILED another exit code, STOPPED none; fact `sandbox.exitCode`), `sandbox.jobStarted` (a command that keeps running as a job; note `sandbox.detached` with `#<job>` or the runner job id), `sandbox.jobChecked` / `sandbox.jobStopped` (shell with jobId); `writeWorkspaceFile` / `editWorkspaceFile` → `sandbox.fileWritten` / `sandbox.fileEdited` (target FILE); saved files counted in `files` and referenced (drive path, mount name, node when the save went to a drive), a file too large to save an issue `TOO_LARGE`; read tools report none |
| Session facts of a call (stored) | every workspace call (shell, readWorkspaceFile, viewWorkspaceImages, writeWorkspaceFile, editWorkspaceFile, searchWorkspaceFiles; also one that throws) stores on its tool row, beside ddd-agents with call metrics (`AgentToolCallProvenance::reportMetric()`; older: nothing), `SandboxShellMCPPackage::METRIC_CLAIMED_SESSION` (`sandbox.claimedSession`, 1 = the call claimed a session), `SandboxShellMCPPackage::METRIC_RESTARTED_SESSION` (`sandbox.restartedSession`, 1 = it lost its session and ran on a new one) and `SandboxShellMCPPackage::METRIC_CLAIM_MS` (`sandbox.claimMs`, claim and restore) through `SandboxShellMCPPackage::reportSessionMetricsOfCall()`, right after a claim or a restart and again at the call's end (the facts of the whole call each time; a key reported again is replaced, so nothing counts twice; a call that throws or times out keeps what the claim reported, stored beside a ddd-agents after 2.22.0; with 2.22.0 only a call that finishes stores them): the workspace service tells the listener of the call (port `SandboxCallSessionFactsListener`, set per call with `SandboxWorkspacesService::setCallSessionFactsListener()`; the package is it from `SandboxShellMCPPackage::beginSessionMetricsOfCall()`, which also empties the call's facts, to `SandboxShellMCPPackage::endSessionMetricsOfCall()` in a `finally` of every workspace tool, which reports the whole call once more and lets go of the call, so a later claim of another claimer of the process never reaches it); the facts of the whole call are `SandboxWorkspacesService::$callClaimedSession` / `SandboxWorkspacesService::$callClaimMilliseconds` (reset by `startCallTimings()`, kept when a later lookup of the call finds the session it claimed; an attach to a sandbox the service still held is no claim), also in the answer fields `claimedSession` / `claimMs`. The `turnEnd` event sums them per turn (`toolCallMetrics`); read a finished run with `app:agent:inspect <id> --no-transcript --tool-metrics` |
| Building blocks of the file changes | `SandboxCallChangeBudget` (what one call may spend on reading changed texts: files, size per text, time; past it a change is recorded without texts); `SandboxKnownFileTexts` (texts the call holds itself for a file it writes: read before, written; used instead of reading the runner again); the "was the folder there before the call" check `SandboxFolderKnownCheck` for `SandboxCallChangesService::buildCreatedDirectoryChanges()`, as `SandboxDriveFolderKnownCheck` (drive workspace: below a path that was there, or the drive holds it; bounded drive lookups, found folders cached in the session) and `SandboxManifestFolderKnownCheck` (manifest workspace: the base manifest holds a file below it); drive-store state as value objects: `SandboxDriveSeenEntry` / `SandboxDriveSeenEntries` (per path the change signature and the facts of what was there before: kind, sha256, size, moved-from path, base version, node; kept in the session cache), `SandboxDriveVersionFact` / `SandboxDriveVersionFacts` (sha256 and size of a drive version), `SandboxDriveCommittedFile` / `SandboxDriveCommittedFiles` (files committed during a recording call, in commit order, with the state seen before); `SandboxShellResultReader` (the one place that splits a stored `shell` answer into status line, output, error output and background-job answer; the trace enricher reads through it, a test pins it to the tool's wording) |
| Skills | `config/app/AI/Skills/Agent/Sandbox/Shell.md` (`Agent.Sandbox.Shell`, sub-skills Documents, Pptx, Excel; the "Logos" part: SVG to PNG with CairoSVG, trim / transparent background / scale with Pillow, lxml, results to `out/<task>/` with `sources.json`, originals and test renders in the conversation folder `work/conversation-<id>/`; `out/` holds only what the owner gets, since every file there lands on the turn-end card, working copies and source pictures stay in the conversation folder; the "Paths" bullet: the file tools take paths relative to /workspace, not to the shell's start folder, a helper script goes to `work/conversation-<id>/`, never directly into `work/`, a script names files outside that folder absolutely; no skill text says a bare `work/` for scratch, and the commands of `Documents`, `Pdf`, `Pptx` hold from the start folder (`soffice --outdir`, `pdftoppm`, `typst compile --root /workspace report.typ /workspace/out/…`, absolute `prs.save()`); the folder name follows the package's conversation keys (`SandboxAgentWorkspaceKeysService::buildConversationKey()`), so a host with other keys overrides these skill files too; the agent may `rm` its own intermediate files of the conversation unasked once nothing depends on them, says so in one line, and removes no other file unless asked; 3.4.3: a figure from data — a sum, a count, a mean, which rows a rule keeps or drops — comes from a script that prints every row with its verdict and reason (past about 50 rows the dropped or changed ones) and the totals, never from reading the rows, also for a dozen rows; a host with its own `Shell.md` copies that bullet), `Documents.md` (sub-skills Pptx, Pdf, Excel; points to the Logos part), `Pptx.md`, `Pdf.md`, `Excel.md` |
| Storage facts | beside ddd-agents ≥ 0.45.0 (port `AgentStorageFactsProvider`, tag `ai.agent_storage_facts_provider`; namespace `Agents\Storage\` gated by `AgentSandboxModule::STORAGE_FACTS_PROVIDER_CLASS`, neither a service nor loaded before): `Agents\Storage\SandboxStorageFactsProviderService` states the zones for `describeStorage` — in a drive workspace (live store, the call has an agent space or own workspace key) each zone points at its drive folder (`lifetimeFromDrivePath`), so ddd-clouddrive's provider states the lifetime; in a manifest workspace the `SandboxWorkspaceZones` days; `/tmp` and the unsaved path segments live with the session; nothing while `AI.Sandbox.runner.enabled` is off |
| Installation check | beside ddd-agents ≥ 0.5.0: `Services\Installation\SandboxFeatureTableConditionProviderService` — `SandboxActionLogEntries` is required by `app:agent:check-installation` only while the sandbox is on |

## Rules

- Transport: the setting `AI.Sandbox.runner.transport` = `direct` (default) or `service`
  (`service.url` / `AI_SANDBOX_SERVICE_URL`, `service.apiKey` / `…_API_KEY`, `pool`, `extraHeaders` (JSON in env
  `AI_SANDBOX_SERVICE_EXTRA_HEADERS`),
  `waitSeconds` (8 behind a 10-s gateway), `tokenTtlSeconds`). A session keeps the transport of its claim until it
  ends; switching back is the rollback. `TOKEN_EXPIRED` and `TOKEN_INVALID` refresh the token once (a second refusal
  is thrown); `429 RATE_LIMITED` is waited for (at most 60 s per call). "Not sent" is only the own connection that
  never opened and the edge's `503 UNAVAILABLE`; `502 UPSTREAM_UNCLEAR` and a gateway's 502/503/504 may have run.
  Redirects are never followed.
- Service mode 0.7: exactly one broker replica (`Recreate`); `render-deploy` needs `brokerDigest` and
  `transferClusterIP` and prints the order broker → runner overlay → drive ingress example (README "Service mode").
  An upgrade rolls out runner → broker → PHP (to 2.0 the PHP goes first: `docs/operations.md`).
  Several applications on one broker (a runner pool per tenant until the multi-tenant release), adding a tenant
  without a gap, and moving an application from direct mode to service mode: `docs/operations.md` "Several
  applications on one service".
- Service operation 0.8: a tenant-file change needs no rollout: every broker role (`api`, `edge`, `transfer`, also its
  drive credential files) reloads it every `BROKER_TENANTS_RELOAD_INTERVAL` (`3s`; `0`/`off`: only on `SIGHUP`); only a
  valid file replaces the one in force (an invalid file or another `issuer` keeps it: log `tenant file not reloaded`,
  `sandbox_broker_tenant_reloads_total{result="error"}`, `sandbox_broker_tenant_file_invalid`); a revoked key answers
  401 at once, minted tokens run until they expire, a removed tenant's sandboxes end by idle timeout or lifetime. The
  tenant file is mounted as a directory (never `subPath`); the base keeps the ConfigMap's name fixed
  (`disableNameSuffixHash`): the first apply after the update renames it and rolls broker and transfer once.
  `BROKER_INGRESS_LISTEN` (optional) is a second api+edge port for the ingress, the only one where `X-Forwarded-For` /
  `-Proto` count: add the port to the container and the Service, point the Ingress at it and admit only the ingress
  controller by a NetworkPolicy (`broker/README.md` "Ingress listener"). Both images are rebuilt: runner first, then
  broker.
- ddd-agents and ddd-clouddrive range: works beside ddd-agents 1.x, 2.x or 3.x and ddd-clouddrive 1.x or 2.x (Composer
  `conflict` `<1.0.0 || >=4.0.0` for ddd-agents, `<1.0.0 || >=3.0.0` for ddd-clouddrive; 0.8.38 took ddd-agents
  0.46.x to 0.49.x): update them in one step; a new major of either needs a sandbox release that widens the range. A
  drive outage is `DriveServiceUnavailableException`,
  a 500 (`InternalErrorException`) in ddd-clouddrive 1.x and a 503 (Core `ServiceUnavailableException`) from 2.0: a
  catch of the outage names both (the admin's list of stored workspaces answers empty, not cached, logged through
  the overridable `SandboxAdministrationService::logStoredKeysListingFailure()`).
- Long commands 0.8: background jobs of ddd-agents. Host duties: the transports, workers and
  reaper cron of ddd-agents' background jobs (`ai_background_jobs` ends a sandbox job with a save: allow about 90 s per
  message); for hours-long commands raise `AI.backgroundJobs.maxRunSeconds`, `AI.Sandbox.runner.maxJobTimeoutSeconds`
  and the runner's `limits.maxExecSeconds` together; a host override of the skill file `Agent.Sandbox.Shell` copies
  the package's new wording (a stale copy makes the model poll and set wake-ups). Setting
  `AI.Sandbox.shell.backgroundStartWindowSeconds` (`config/app/AI/Sandbox/shell.php`).

- Workspace keys are plain (`[A-Za-z0-9][A-Za-z0-9._-]{0,127}`); `system.` is reserved (`system.preload`).
- The cache group (`AI.Sandbox.runner.cacheGroup`) must be shared by every process (sessions, unsaved marks, locks):
  Redis in production. APCu only for a single host.
- After a call the change is in the runner session and marked; a detached `app:agent-sandbox:sessions --flush=<key>`
  uploads it. A session lost in that window loses the call's change (logged as an error). The sweep saves overdue marks.
- One session per pod; all busy → idle sessions released once → `ConflictException` "Every sandbox slot is in use".
- A release stops admission and every new process of the session first, kills the uid, waits (bounded) for the calls
  admitted before, wipes `/workspace`, HOME, the wipe directories (`/tmp`, `/dev/shm`, `/var/tmp`, `/run/lock`,
  `/dev/mqueue`, also below runner-owned folders) and the session's SysV IPC objects, verifies, kills again. Any
  failure leaves the runner `broken` (out of service). The runner runs with `readOnlyRootFilesystem: true`; its
  writable paths are the `/workspace` and `/tmp` volumes (`runner/README.md` "Release and wipe").
- Session namespaces 2.0 (`RUNNER_SESSION_NAMESPACES`, default on): each session has its own user, mount, PID, IPC,
  UTS and network namespace (no cgroup namespace on gVisor), a read-only root of image binds, its own tmpfs for `/tmp`,
  `/var/tmp`, `/dev/shm`, `/run/lock` (`RUNNER_SESSION_TMPFS_BYTES`, pod memory), loopback only. Mounts, descriptors
  and namespaces are checked against an allowlist at claim and release, the release waits until no process holds the
  namespaces and probes a fresh set (`RUNNER_PROBE_UID`); a finding leaves the runner `broken`. The runner refuses to
  start where user namespaces are refused (runc's default seccomp): `0` only for development (compose and
  `integration.sh` set it); `runner/test/gvisor-namespaces.sh` runs the Go tests under runsc (`GVISOR_RELEASE` picks
  the pinned release; `runner/README.md` "Session namespaces"). Minimum runsc release-20261102.0 (tested: 20261102.0,
  20261207.3; default `--network=sandbox`): the session init brings `lo` up by netlink and fails unless it is the only
  link and up (`runner/README.md` › "gVisor releases", `docs/operations.md` "gVisor releases"). The signed status carries `measurement` (binary hash, namespaces, allowlist digest).
- Service hardening 2.0 (`broker/README.md`, `docs/operations.md`): signing keys per audience (data, internal,
  receipt, transfer, status; `broker keygen -audiences`, Secret `sandbox-signing-keys`), runner identity (key, boot
  id, signed status over a nonce), tokens bound to the runner (`RUNNER_REQUIRE_BOUND_TOKENS`), versioned receipts;
  the binding ledger is required for the api role (`BROKER_LEDGER` `configmap` in namespace `sandbox-broker-state` or
  `file`; shards of at most 64 KiB, `limits.ledgerWriteBytesPerMinute` 4 MiB → `429 LEDGER_BUDGET`); the transfer role
  reads the api's bindings feed (`BROKER_API_URL`; stale above 5 s → `503 ROUTING_STALE`) and admits per tenant
  (`limits.transferStreams` default 4 × `quota.liveSandboxes`, `transferBytesPerMinute` 2 GiB (over it a stream is
  throttled), `transferMaxSeconds`, minimum rate 16 KiB/s → `429 TRANSFER_STREAMS` / `TRANSFER_BUDGET`, which the
  runner waits out per `Retry-After`, or a cut). Tombstones live 10 minutes. Upgrade order (PHP → keys → runners with
  the 1.0 key file and `RUNNER_REQUIRE_BOUND_TOKENS=0` → ledger state → broker → `1`), the outage of each step and the
  rollback in `docs/operations.md`; one tenant per broker until that upgrade is complete (never several tenants on a
  1.0 broker, no second tenant before `1` on every pool: a tenant still upgrading gets its own broker or waits); its "Limits of 2.0" names what is not built (privilege separation of the drive
  socket and FUSE parsing, reaper and recycling, measurement comparison, a feed audience, cluster runs).
- Call class of transfers: the transfer role sends `X-Drive-Call-Class: background` on a transfer that names no class
  (a class the runner sends is kept), so saves and restores use the drive's background slots and request budget, not
  the interactive ones (broker README › Transfer; the separate budget from ddd-clouddrive-server 3.7.0, the slots from
  3.3.0). Takes effect with a rollout of the broker image on the transfer deployment.
- Drive credential of the transfer role (broker README › "Drive credential"): each tenant's `drive.credentialFile` is
  its own — on a multi-tenant drive (clouddrive-server 3.0) a credential of kind `TRANSFER` of that tenant (accepted
  only on `/drive-content/workingCopies/*`), on a single-tenant drive the host's credential. A tenant file in which two
  tenants share a credential file or a credential is refused (start and reload; the file in force stays); optional
  `BROKER_TENANT_SECRETS_ROOT`: the file must lie in `<root>/<tenant id>/` beside a `tenant-id` file naming the tenant
  (both read through one handle of that directory; a refused file's credential and marker files count for the reload).
  Without the root, uniqueness does not prove ownership (swapped paths of two tenants pass): set it for several tenants.
  Operator step before a 3.0 broker: `docs/operations.md` "Upgrade to 3.0".
- Cache keys and lock names built from tenant data carry the active database scope
  (`EntityManagerFactory::getActiveScopeCacheKeyPrefix()`, empty without a scope): a worker serving several tenant
  databases separates them by key, never by clearing a cache.
- `/workspace/.preload`, `node_modules`, `.cache`, `.runner` and other `EXCLUDED_PATH_SEGMENTS` are never saved.
- Lifetimes of a MANIFEST workspace (`SandboxWorkspaceZones::SCRATCH_DAYS`, `RESULT_DAYS`, `HANDED_OUT_DAYS`, removed by
  `--expire`): `work/<conversation>/` and the root after the last activity, `out/` and `inbox/` after the last change,
  `lib/` and `NOTES.md` never. A DRIVE workspace is skipped by `expireWorkspaces()`: its zones live as the own drive
  keeps those folders (the drive's `systemFolders`, trash). No skill text names a number: the agent asks
  `describeStorage` (row "Storage facts").
- Network is off by default. `allowList` needs the egress proxy component and the hosts in
  `AI.Sandbox.runner.network.allowedHosts`; `check-runner --isolation` probes it from an empty throwaway session that
  never touches the workspace store (`SandboxWorkspacesService::claimThrowawaySession()`,
  `SandboxWorkspacesService::runCommandInThrowawaySession()`, `SandboxWorkspacesService::releaseThrowawaySession()`):
  a drive-backed host needs no manifest store for it.
- Project software only through `image.yaml` + `app:agent-sandbox:build-image`; `check-runner` compares
  `imageConfigHash`.
- The MCP package requires an admin with access to all resources; a host narrows with a skill gate or widens with a
  same-path subclass of the package.
- Drive store: `space-<id>` keys (and keys a call of the space bound) of agent spaces with an own drive, and keys
  with an eval scratch drive, are drive workspaces; everything else stays in the manifest store. Pull at the first
  call of a turn (once per turn of the parent and of each sub-agent, `SandboxDriveSessionState::hasPulledTurn()`) and
  on ddd-clouddrive's pull mark (`requestPull()`), commit at the turn end / release / `drive
  commit`; a conflict stays uncommitted and becomes a note of the next call. The runner needs the transfer proxy.
- Deliverables at the turn end: `SandboxSettledTurnFlushListener` commits through
  `SandboxWorkspacesService::commitAtTurnEndReportingResultFiles()` (on the drive store
  `SandboxDriveWorkspaceStoreService::commitAtTurnEndReportingResultFiles()`; `SandboxTurnEndCommit`: summary line,
  `resultFileReferences` = the committed, not removed files of `out/` as `drive/<node id>`,
  `SandboxDriveWorkspaceStoreService::findResultFileReferencesOfCommit()`; `work/`, `lib/`, `NOTES.md`, `inbox/` are no
  deliverables) and hands them to ddd-agents' `AgentTurnDeliverablesService::showFilesCommittedAtTurnEnd()` (store
  `clouddrive`): every file no `DriveFiles` card of the turn showed gets one card, after a normal end and a budget
  close alike. Needs ddd-agents 2.9+; an older ddd-agents has no such service and gets nothing
  (`SandboxSettledTurnFlushListener::showResultFilesCommittedAtTurnEnd()` checks the class and the method named by
  `SandboxSettledTurnFlushListener::SHOW_FILES_COMMITTED_AT_TURN_END_METHOD`, never fails the turn). A sub-agent conversation gets no card (its parent shows what it delivers); a host's own live
  store answers its summary line only (no card). A file the agent saved in `work/` or the workspace root gets no card:
  results go to `out/`.
- **Lazy files of a large own drive (3.2.0).** A claim copies the own drive whole only inside the eager window
  (`AI.Sandbox.drive.eagerMaxFiles` 200 files, `eagerMaxBytes` 64 MB, counting files up to `thresholdBytes`); beyond
  it only text files up to `eagerTextFileMaxBytes` (256 KiB, `SandboxDriveWorkspaceStoreService::EAGER_TEXT_EXTENSIONS`)
  are local, the shallowest first, and every other file goes to the runner as `lazy`: no FUSE for the own drive, so
  `ls` does not show it; `.drive-index` lists it, `drive status` counts it, `drive get <path|folder>` fetches it,
  `drive pin <folder>` keeps it local (on a streamed mount it also makes real copies below `.drive-pinned/` that the
  mount paths link to: programs that map files, such as fonts, sqlite or numpy memmap, fail on a FUSE file under
  gVisor; `drive pin` and `drive get` print the real copies, or the streamed files that cannot be mapped). The model reads it in the state note
  (`SandboxDriveWorkspaceStoreService::NOT_LOCAL_FILES_LINE`) and in `Agent.Sandbox.Shell` (the not-local rule). Grants
  of a claim, pull and `drive get` come in one I14B call (`prefetchRestoreUrls()`, `prefetchRequestedItems()`), a
  preparation runs under `AI.Sandbox.drive.maxDriveRequestsPerPreparation` (200) drive calls. Needs the runner image of
  3.2.0 for `lazy` (an older runner copies those files; the store gives it no content for them) and ddd-clouddrive 2.3+
  for one grant call (else one per file). A host that wants the whole drive copied raises the eager window.
- Mounted spaces (`drivespaces/<mount>/`) are read-only. `drive get <path>` fetches one file (a path below
  `/workspace`, `drivespaces/<mount>/<path>` or a reference `drive/<id>`; any other argument answers with these forms,
  an unknown reference with `drive pull`: a file a tool saved just now comes with the next pull), `drive pin <folder>`
  keeps a folder local; the pin request names the folder's `spaceId` once and each item takes it
  (`completeRequestedItem()`), so a pin into a mount works (before 0.4.0 it read space 0 and was refused as not
  mounted).
- **Pinned files of a streamed mount are real files (3.3.0 runner).** Under gVisor a placeholder-FUSE file cannot be
  memory-mapped (`mmap` answers `ENOSYS`); tools that map their input (typst's `--font-path`, font and image loaders)
  skipped it while `cat` and `cp` read it. The runner keeps a root-owned 0444 copy of every local file below a pinned
  mount folder in `.drive-pinned/<mount>/<path>` at the workspace root (never synced, not in the manifest, written at
  the pin and every pull, removed at the unpin) and the FUSE shows the mount file as a relative symlink to it.
  Unpinned mount files stay FUSE files (`drive get` makes them local, not mappable: errno 38 or a silent fallback in
  fonts, sqlite, numpy memmap). `drive pin` and `drive get` print both lists (`real copies (…)`: mount path ->
  `.drive-pinned/…`; `streamed (readable, but not memory-mappable …)`), ten lines each, the rest counted, control and
  text-direction characters of a path escaped as `\u{XXXX}`. A copy counts in the mirror budget beside its cache blob
  (the copies are synced before the budget is checked). A copy deleted from the tree is served as a plain FUSE file
  (never a dangling link) and written again at the next sync. Runner change only: the runner image of 3.3.0 MUST be rolled out
  (`runner/README.md` › "Placeholder FUSE (mounts)").
- The shell starts in `work/<conversation>/`, workspace paths are relative to `/workspace`: a failed command whose
  stderr names missing relative paths gets their `/workspace` form as a hint
  (`SandboxWorkspaceZones::buildCwdRelativePathHintLines()`), e.g. `cat drivespaces/library/a.md` from the cwd.
  The answers of `writeWorkspaceFile` / `editWorkspaceFile` name the file absolutely (`wrote /workspace/work/a.py`,
  `SandboxShellMCPPackage::buildAbsoluteWorkspacePath()`); a file written below `work/` but outside the shell's folder
  gets the line `the shell starts in /workspace/work/<conversation>/, not here: …`
  (`SandboxShellMCPPackage::buildShellFolderHint()`; none when the shell starts in `/workspace`, a call without a
  conversation). The state note names the start folder and how the file tools name a file in it (`Your shell starts
  in work/<conversation>/ (…); paths below and the paths of the file tools are relative to /workspace (a file of this
  folder: work/<conversation>/<name>)`); for a key no work folder is made for (`prepareWorkDirectory()` accepts
  `[A-Za-z0-9._-]` only, `SandboxWorkspacesService::hasWorkDirectoryOfConversation()`) it says `Your shell starts in
  /workspace`. Before that note reaches the model (its first workspace call), `readWorkspaceFile`,
  `writeWorkspaceFile` and `editWorkspaceFile` take the alias `work/conversation/<name>`
  (`SandboxShellMCPPackage::CONVERSATION_FOLDER_ALIAS`), resolved to the conversation's folder
  (`SandboxShellMCPPackage::resolveConversationFolderAlias()`; /workspace for a shell that starts there): the model
  needs no id and never guesses one from a location or space id of its context. The alias alone (no file name) is
  refused, the resolved path is checked like any path (a connected-drive path behind it is refused), a real folder
  `work/conversation/` is reached through the shell only. `viewWorkspaceImages`, `searchWorkspaceFiles` and the shell
  do not take the alias (`/workspace/work/conversation/x` does not exist there): skills and tool help name the real
  folder for them.
- Connected drives (`external/<id>`, ddd-clouddrive's external mounts) are never mirrored. The file tools refuse such
  a path and a failed command that misses one gets the route into the own drive (`copyFiles {"paths":
  ["external/<id>"], "to": "inbox/<task>"}`, the copy then below `/workspace/inbox/<task>/`;
  `SandboxWorkspaceZones::buildConnectedDriveRouteText()`, `SandboxWorkspaceZones::findConnectedDriveReference()`,
  `SandboxWorkspaceZones::CONNECTED_DRIVE_REFERENCE_PATTERN`); the state note names the call's connected drives with
  it (`SandboxDriveWorkspaceStoreService::buildExternalDrivesStateLine()`). No import on demand.
- A host overrides behaviour by a same-path subclass under `App\` (rules, keys, activity names) or registers its own
  store / activity by the tags.

## Commands

| Command | Use |
|---|---|
| `app:agent-sandbox:check-runner [--isolation] [--format=json]` | deploy check; exit 1 on a problem. "does not fit this package or project" = a contract, API, image or capability problem of a pod; `isolation: a session reached …` = the network is open (exit 1); `isolation: UNAVAILABLE …` = the probe could not run (no free slot, no answer), not verified, no exit 1 (JSON `isolationUnavailableReason`) |
| `app:agent-sandbox:sessions` | list; `--sweep` (every minute), `--expire [--dryRun]` (daily), `--offload` (before a rollout), `--release=<key>`, `--release-idle`, `--flush=<key>`, `--bench=N` |
| `app:agent-sandbox:seed [--dryRun]` | preload folder → store, with the drive store also → library space (every deploy) |
| `app:agent-sandbox:migrate-to-drive [--workspaceKey] [--dryRun]` | manifest-store workspaces of agent spaces → their own drives (idempotent; a failing workspace is reported as `failed: …` and the run goes on, exit 1) |
| `app:agent-sandbox:render-deploy [--output] [--image] [--stdout]` | Kustomize overlay of the runner pool; with `deploy.service` (mode `both` / `service`) also the broker overlay and `drive-ingress-from-transfer.example.yaml`, and the apply order |
| `app:agent-sandbox:build-image [--image] [--build] [--push] [--printTag]` | the project's runner image from image.yaml |

## Troubleshooting

| Symptom | Check |
|---|---|
| `no runner host is configured` | `AI_SANDBOX_RUNNER_HOST` / `AI.Sandbox.runner.host` |
| `the sandbox service is not configured` | transport `service` without `AI_SANDBOX_SERVICE_URL` / `AI_SANDBOX_SERVICE_API_KEY` |
| `check-runner` (service): `API … does not serve this package` | the service or a pool's runner reports another major than `SandboxServiceContract::API_VERSION` |
| a command answers `NO_ANSWER` "the sandbox ended while the command … ran" | the sandbox went away during the command (410 while following): not repeated; the next call creates and restores |
| every call `UNAUTHENTICATED` / `TOKEN_INVALID` (service) | the API key is wrong, or `TOKEN_INVALID` stays after the one refresh (the sandbox's token generation was revoked): release the session |
| `409 NOT_RESTORED` "the restore of the sandbox … did not end within 60 s" | another process restores the shared sandbox (`restoreState` `running`) and takes long, or it hangs: nothing is released; check the runner's restore (drive transfer) |
| create answers `503 UNAVAILABLE` right after a broker start | the broker waits until it polled every runner once (at most 15 s); the client repeats with `Retry-After` |
| a call ends `NO_ANSWER` after `502 UPSTREAM_UNCLEAR` | the call reached the runner and its outcome stayed open past the outage window: a start or `continue` is not repeated further (it may have run) |
| restores or uploads refused by the drive after the move to the service | the drive's ingress NetworkPolicy must let the `sandbox-transfer` pods in (`drive-ingress-from-transfer.example.yaml`) |
| `contract … does not serve this package` | deploy the runner image of the package version (2.x accepts 0.8.x, 1.x and 2.x runners; a 1.0.x package's `check-runner` reports a 2.0 runner here although its calls work: move the PHP to 2.x first; 1.x accepts 0.8.x and 1.x runners and refuses other 0.x minors, a dev build without `CONTRACT_VERSION` reports `0.7.0-dev` and is refused too; from 1.0 any runner of the same major from `MINIMUM_CONTRACT_VERSION` on serves; 0.7 refuses every 0.6.x runner and a 0.6.x package every 0.7 runner): while 0.x the runner needs the minor of `CONTRACT_VERSION` and at least `MINIMUM_CONTRACT_VERSION` (a runner of an older patch of the same minor still serves, e.g. runner 0.7.0 beside package 0.7.3, a dev runner `0.7.0-dev` beside 0.7.0; before 0.5.1 every runner from 0.3 on was wrongly reported here) |
| a host's own call of `SandboxRunnerClientService` fails with a TypeError after 0.7 | pass a `SandboxRunnerHandle` (from `SandboxSession::getRunnerHandle()`) instead of `(runnerAddress, sessionId)`; an own `SandboxLiveWorkspaceStore` adds `attachLiveSession()` |
| a revoked key still answers or a new key is refused after a tenant-file change | the broker is older than 0.8 (restart needed), the file is mounted by `subPath`, or the new file is invalid (log `tenant file not reloaded; the previous configuration stays in force`, `sandbox_broker_tenant_file_invalid 1`): fix the file, the next interval or `SIGHUP` takes it |
| a pod passes a key's `sourceRanges` with a forged `X-Forwarded-For` | set `BROKER_INGRESS_LISTEN`, point the Ingress at that port and admit only the ingress controller to it; on the main listener the header then never counts |
| the agent polls a running background command or sets wake-ups for it | the host overrides `Agent.Sandbox.Shell` with a stale copy: copy the package's new wording |
| an own `SandboxLiveWorkspaceStore` fails to load after 0.8 (signature mismatch) | add the optional `?callable $continueExec` to `answerPausedCommand()` and continue through it when given |
| `/healthz` `503` `state: broken` after a release, log `session release failed` with `error` | a kill, wipe, IPC listing or verification failed, or a call admitted before the release outlived the 15-s bound: the pod leaves service by design; the liveness probe restarts it (`runner/README.md` "Release and wipe") |
| the runner exits with code 2, log `session namespaces unavailable` | the runtime refuses user namespaces (runc with Docker's default seccomp) or `nsenter` / `setpriv` are missing: run under gVisor; `RUNNER_SESSION_NAMESPACES=0` only for development |
| the runner exits with code 2, `start check: … session init: loopback: inappropriate ioctl for device` | runner 2.0.0 on runsc release-20261102.0 (its `SIOCSIFFLAGS` answers `ENOTTY` in a nested network namespace): deploy runner 2.0.1 (netlink), no runsc upgrade; a 2.0.1 error naming `session network namespaces need gVisor runsc …` means an older runsc or `--network=host` |
| a runner pod restarts in a loop, log names a probe finding in `/workspace` or `/tmp` | the start wipes before its start check; a finding left after it means the wipe failed (log `startup wipe failed`, state `broken`): check the volume's permissions and the wipe error; `RUNNER_SESSION_NAMESPACES=0` is no fix |
| `/healthz` `503` `broken` after a release, error names a mount, descriptor, namespace or probe finding | a session left something past its namespaces (extra mount, survivor, residue): by design out of service; the pod restarts |
| the broker refuses to start naming `BROKER_<AUDIENCE>_SIGNING_KEY_FILE` or `BROKER_LEDGER` | 2.0 reads keys per audience and needs a ledger for the api role: `docs/operations.md` "Upgrade to 2.0" |
| `503 LEDGER_UNAVAILABLE` / `429 LEDGER_BUDGET` / `503 CAPACITY_EXHAUSTED` `LEDGER_SHARD_FULL` | the ledger store is unreachable (RBAC `sandbox-ledger-writer`, NetworkPolicy to the API server), the tenant's ledger write budget is spent (Retry-After), or its shard is full of live bindings or of tombstones younger than 10 minutes (fewer live sandboxes, a higher limit, or wait; a create prunes expired tombstones first) |
| during the upgrade every call of the old broker answers `401 TOKEN_INVALID` from the 2.0 runners | the runners lack `RUNNER_AUTH_PUBLIC_KEYS_FILE` (the 1.0 key) or run with `RUNNER_REQUIRE_BOUND_TOKENS=1`: set both for the window (renderer: `legacyPublicKeysFile`); a runner that exits naming a `kid` that names two keys needs another key id for the new audience keys |
| `sandbox_runner_accepts_unbound_tokens{pool}` above 0, runner log `RUNNER_REQUIRE_BOUND_TOKENS=0` | the upgrade's step 5 was not done: set `RUNNER_REQUIRE_BOUND_TOKENS=1`, drop `RUNNER_AUTH_PUBLIC_KEYS_FILE` (renderer: remove `legacyPublicKeysFile`) |
| `tenant file not reloaded` naming `the same drive credential`, `drive.credentialFile is the one of tenant …`, `is not in the secret directory of the tenant`, `is not readable inside the secret directory of the tenant` or `tenant-id` | two tenants share a drive credential (file or content), or with `BROKER_TENANT_SECRETS_ROOT` a credential file lies outside `<root>/<tenant id>/` or the directory's `tenant-id` file is missing or names another tenant: give each tenant its own (`TRANSFER`) credential in its own directory; the file in force stays meanwhile |
| restores or uploads answer `403` of the drive after the move to a multi-tenant drive | the transfer role sends a credential of another kind or tenant: `drive.credentialFile` needs the tenant's `TRANSFER` credential, listed under its host in the drive's tenant file (`503 TENANT_UNAVAILABLE`: the drive has the tenant out for a while) |
| transfers answer `503 ROUTING_STALE` | the transfer role cannot read the api's bindings feed (`BROKER_API_URL`, NetworkPolicy transfer → broker, the status key) |
| transfers answer `429 TRANSFER_STREAMS` / `TRANSFER_BUDGET` or are cut | the tenant's transfer budget (`limits.transfer*`) or the replica's `BROKER_TRANSFER_STREAMS_PER_REPLICA`; `sandbox_transfer_*` metrics |
| `image configuration drift` | rebuild and deploy the project image (`build-image`) |
| `The object store "sandbox-workspaces" … is not configured` | `PLATFORM_STORAGE_SANDBOX_WORKSPACES_*`; on a drive-backed host from `check-runner --isolation` with "does not fit": a package before 3.6.3 (its probe went through the workspace store), update the package, no store needed |
| tools answer "sandbox is not enabled" | `AI.Sandbox.runner.enabled` true (a stage file) |
| admin screen "No sandbox runner is configured" | the runner host of the PHP process serving the admin API |
| a `shell` start in a large own drive takes thousands of drive calls or minutes, the tenant's request budget runs out ("request budget for this minute is used up"), pictures are missing in /workspace | up to 3.1 a claim read the blob and a restore grant per file (about 2.2 calls per file) and copied every file. Now (ddd-clouddrive 2.3+ with ddd-clouddrive-server 3.4+ for I14B, runner with `lazy`) the grants come in one call (`SandboxDriveWorkspaceStoreService::prefetchRestoreUrls()`) and a large space copies only small text files (`SandboxDriveWorkspaceStoreService::selectLazyOwnPaths()`, `AI.Sandbox.drive.eagerMaxFiles` / `eagerMaxBytes` / `eagerTextFileMaxBytes`); the rest is in `.drive-index`, `drive get <path\|folder>` fetches it. A preparation over `AI.Sandbox.drive.maxDriveRequestsPerPreparation` drive calls stops with the routes it used |
| `shell` or a `drive <verb>` meets "The drive is busy right now (no free slot …)" | the drive service's slots are used up (a picture wave of the agent's tool runs, the person's tile reads): ddd-clouddrive 2.2+ waits for it inside the call (`service.transientRefusalWaitSeconds`) and then refuses with a retry hint; the drive store logs it as a warning (`SandboxDriveWorkspaceStoreService::findTransientDriveRefusal()`), a `drive <verb>` answers "busy, nothing was changed, run it again in N s" (`SandboxDriveWorkspaceStoreService::buildBusyDriveRequestMessage()`), ddd-agents answers the tool call as a temporary refusal with that hint. Raise the drive's slots or lower the parallelism (ddd-clouddrive `agentFileSink.maxConcurrentWrites`) |
| a drive workspace stays in the manifest store | the agent space has no own drive (link table, host resolver), or the key was made from files |
| `the runner has no transfer proxy` in the log | `RUNNER_TRANSFER_PROXY_URL` on the runner pods (drive store only) |
| restores fail with 403 (`failed` paths after a claim or pull) right after the PHP moved to 0.6.0 | the runner is older than 0.6.0 and sends restore reads without `X-Drive-Token`: deploy the runner image 0.6.0 (always runner first, or together with the PHP) |
| restores or uploads `UPSTREAM_REFUSED` 401/403 with a 0.6.0 runner | the transfer proxy must forward to the drive service's `/drive-content/workingCopies/*` (no bucket host any more) and set the host's service credential (`Authorization: Bearer`) |
| a save ends with an error naming some paths, e.g. `[FOLDER_TRASHED]`, `[NODE_LOCKED_BY_TRANSFER]`, `HTTP 409 [UPLOAD_COMPLETED]` | only those paths stay unsaved (the next flush retries them; a commit takes the other files and names these as `not saved`); the code is the drive service's refusal: restore or move the target folder, wait for the transfer |
| `app:agent-sandbox:migrate-to-drive` exits 1 | some workspace reports `failed: <reason>`; the others were moved, rerun for that `--workspaceKey` (idempotent) |
| a drive workspace stays in the manifest store after the move to ddd-clouddrive 0.11 | the drive service is unreachable or the own drive's space key `agentSpace:<id>` is missing (logged `no own drive`) |
| a file the server stored is not in the session | the writer must call `DriveWorkingCopiesService::requestPull()` and write WITHOUT the working copy's key (the feed leaves out the working copy's own writes); the next call pulls |
| files written into the own drive after the session's first pull never arrive (a web download, a `copyFiles` copy; files from before the claim do): `drive get` `no drive file at this path`, `drive pull` `already up to date`, until a new claim | the drive service up to 1.0.1 answered a change event id as the working copy feed's cursor; once acknowledged, the cursor ran ahead of the space's `spaceSeq` and the feed left out every later change. Fixed in ddd-clouddrive-server after 1.0.1 (stored cursors are repaired on read, nothing to do in the sandbox) |
| a file saved in this turn: `drive get` `no drive file at this path`, `drive pull` `already up to date` | before the fix of the pull the released content went out without its sha256 (the feed's facts before the release) and the cursor passed it; now the facts are read again from the version (`SandboxDriveWorkspaceStoreService::applyReleasedFactsOfVersion()`) and a change without a hash holds the cursor. A copy of `copyFiles` also needs ddd-clouddrive's copy without the working copy key |
| a fresh download is not there yet for `drive get`, `drive pull` sends the same changes again | its content is still uploaded or scanned (`SandboxDriveWorkspaceStoreService::BLOB_STATES_CONTENT_STILL_COMING`): the pull waits up to 30 s, then holds the own drive's cursor and sends the change again at the next pull until the content is released; blocked, failed or purged content lets the cursor pass (README › "Drive store", the bullet "Pull") |
| tools not offered | the account lacks `useSandbox` (`AI.accountRights`) |
| `drive pin drivespaces/<mount>/…` refused as not mounted | runner and package before 0.4.0: update both (the image tag is the package version) |
| `No such file or directory` for `external/<id>` | a connected drive's file is never in the workspace: `copyFiles` it into the own drive, then use `/workspace/inbox/<task>/…` |
| `No such file or directory` for `drivespaces/…` in a shell call | the cwd is `work/<conversation>/`: `cd /workspace` or the `/workspace/…` path the hint names |
| a relative command fails once (`exit 1`), the same command passes on the next call | it ended its shell: the runner then answers the dead shell's start directory. `SandboxWorkspacesService::takeOverCwdOfAnswer()` answers and keeps the cwd the command ran in (`work/<conversation>/`) |
| the runner image of a release is missing on the registry | 0.4.0 built none (expired snapshot release files); 0.4.1 is the same code with an image |
| file changes of a shell call missing in the trace | `AI.fileChanges` `enabled`, the limits (texts only, size per side, files and time per call): past a limit the change keeps path, sizes and sha256 without texts |
| a long command answers `TIMED OUT` instead of going on in the background | transport `direct`, a sub-agent, a scheduled run that started its maximum of jobs (`AI.backgroundJobs.scheduledRun.maxJobsPerRun`), rules without background jobs, core admission refused, or two commands of the conversation already in the background: the foreground limits apply; when the conversations of the workspace hold both background places, at most `WORKSPACE_LIMIT_FOREGROUND_TIMEOUT_SECONDS` (30 s), and the timeout does not advise `background: true` |
| `background: true` answers a refusal and "Nothing was run." | a limit of the conversation in the core (`AgentBackgroundJobAdmission::isRefusedByALimit()`: `OWNER_TURN_JOBS`, `TOO_MANY_JOBS`, `SCHEDULE_RUN`), two commands of the conversation in the background, or both places of the workspace taken: an explicit background start runs nothing (both transports); without `background` the command runs in the foreground. `TOO_MANY_JOBS`, the two-job limit, the workspace limit and "Every shell of this workspace is busy" throw ddd-agents' `AgentToolCallRefusedTemporarilyException` (refused for now: no failure prefix, marked on the call); `OWNER_TURN_JOBS` and `SCHEDULE_RUN` stay a plain `BadRequestException` (`SandboxShellMCPPackage::buildAdmissionLimitRefusal()`) |
| a `sandbox.exec` job ends LOST | the session in the cache is gone or another one (released, sandbox 410): files written after the last save are lost |
| a `drive commit` inside a long command failed with "Not available in a command that runs in the background" | by design after detaching: run `drive commit` as its own command after the job's notification |
| `drive commit -m … <path>` answers "nothing to commit" for a file `drive status` lists as added | runner before 3.0.2 resolved a relative path only from the shell's folder (`work/<conversation>/`), while `drive status` lists paths from `/workspace`: update the runner, or give the path absolute (`/workspace/…`). From 3.0.2 a relative path that names no change from the cwd is taken from `/workspace`; a path takes added, modified, deleted files and renames (new or old path) at or below it, a folder all below it; a path without changes is named (`no changes under <path>`, with the count of the other uncommitted changes when nothing is committed). Rules: `runner/README.md` › "Drive mode", "The `drive` CLI" |
| typst (or another font or image loader) ignores a pinned font of a mount ("unknown font family") while `cat` reads it | a runner before 3.3.0 serves a pinned mount file from the placeholder FUSE, which gVisor cannot `mmap`: deploy the runner image of 3.3.0 (the file then shows as a symlink into `.drive-pinned/`); a file not pinned is fetched with `drive get` but stays a FUSE file — pin its folder (`drive pin <folder>`) |
| `drive commit` answers `locked: <path> vN: 66.6 MB is above the scan limit of 25 MB: …`; the owner never sees the file | the version is above the drive's malware-scan limit and stays locked (the line comes from ddd-clouddrive's commit result when it carries locked lines; older versions say nothing): make the file smaller — pictures downscaled to their printed size (skill `Agent.Sandbox.Documents`) — and commit again |

# mgamadeus/ddd-agent-sandbox

The agent sandbox for [mgamadeus/ddd](https://github.com/ddd-framework/ddd): isolated runner sessions in which an
agent (or any PHP caller) works on a persistent workspace as it would on a computer — a shell, Python with the office
libraries, file tools — without network and without access to anything but its workspace.

- **Runner** (`runner/`, Go): one session per pod, gVisor on the node, every session process under its own uid with
  rlimits, seccomp and a memory cgroup, a disk quota, persistent shells and background jobs. Image
  `ghcr.io/ddd-framework/ddd-agent-sandbox-runner:<version>` (toolkit base) and `:<version>-full` (LibreOffice,
  Chromium headless shell, Node, Typst, fonts), released with the same tag as the Composer package. `GET /healthz`
  reports `contractVersion` (= the package version), `toolkit`, `imageConfigHash`, `capabilities` and `limits`.
- **PHP core** (`DDD\Domain\AI\…\Sandboxes`): `SandboxRunnerClientService` (the one entry to the runners, two
  transports behind the port `SandboxRunnerTransport`: `direct` = the runner pods, `service` = the sandbox service API
  v1), `SandboxWorkspacesService`
  (workspaces by explicit key: claim and restore, write-behind save, idle release, capacity, expiry, preload),
  the port `SandboxWorkspaceStore` with the built-in manifest store (manifest and contents by sha256 in an object
  store), `SandboxSessionRulesService` (pool, timeouts, background jobs, network per workspace), the image and deploy
  renderers, and the administration with its audit table and endpoints.
- **Agent part** (only beside `mgamadeus/ddd-agents` 1.x, 2.x or 3.x; Composer `conflict` outside that range): the MCP package `agent.sandbox.shell`
  (`shell`, `readWorkspaceFile`, `writeWorkspaceFile`, `editWorkspaceFile`, `searchWorkspaceFiles`, `viewWorkspaceImages`), the skill
  `Agent.Sandbox.Shell` and the document skills `Agent.Sandbox.Documents` → `.Pptx`, `.Pdf`, `.Excel`, the workspace of
  a call (`space-<agentSpaceId>`, `account-<accountId>`, an eval run's key), the flush at a settled turn, the state
  note, the eval participant and the workspace activity of the admin screen. Gated by the account right `useSandbox`
  (`SandboxAccountRights::USE_SANDBOX`). Beside a ddd-agents that has the workspace picture reader port (the release after
  2.13.0 on; `AgentSandboxModule::WORKSPACE_PICTURE_READER_CLASS`), `SandboxWorkspacePictureReaderService` lets
  `consultAdvisor` read check renders of the live workspace (`work/…`, `/workspace/…`, `drive/work/…`) as
  `viewWorkspaceImages` reads them: without a shell (the size from the folder's listing, the bytes from the direct
  read), so a `shell` call of the same step never makes them fail.
- **Drive store** (only beside ddd-agents 1.x, 2.x or 3.x and `mgamadeus/ddd-clouddrive` 1.x or 2.x;
  `AI.Sandbox.workspaces.store` = `drive`): the workspace of an agent space IS the working copy of its own drive (see
  "Drive store" below).
- **Frontend** (`web/`, npm `@mgamadeus/ddd-agent-sandbox`): the RTK Query client of the admin routes and the admin
  screens (`./screen`) on the blocks of `@mgamadeus/ddd-admin-ui`.

## Installation

1. `composer require mgamadeus/ddd-agent-sandbox`; for the admin screen `pnpm add @mgamadeus/ddd-agent-sandbox`.
2. The runner pool: render the overlay of `deploy/k8s/base` (namespace, image, replicas, limits, callers) with
   `php bin/console app:agent-sandbox:render-deploy --output=deploy/sandbox/<stage>` and apply it
   (`kubectl apply -k deploy/sandbox/<stage>`). The nodes need gVisor (RuntimeClass `gvisor`) and a StorageClass
   `sandbox-workspace` with a hard size limit per volume; the pods pull with the `ghcr-pull` secret.
3. Configuration (each file replaces the module's file as a whole, keep every key):
   - `config/app/AI/Sandbox/runner.php`: `enabled` (a setting), `host` / `AI_SANDBOX_RUNNER_HOST`
     (the headless Service, e.g. `sandbox-runner.sandbox.svc.cluster.local`), `port` / `AI_SANDBOX_RUNNER_PORT`,
     `pools`, `cacheGroup` (shared across hosts, Redis), `timezone`, timeout caps, `network`, `toolkitNote`, `deploy`;
     `transport` (`direct` or `service`) and `service.{url, apiKey, pool, extraHeaders, waitSeconds,
     tokenTtlSeconds}` (env `AI_SANDBOX_SERVICE_URL`, `…_API_KEY`, `…_EXTRA_HEADERS` as a JSON object; the env names
     apply also when a host's file lacks the keys). `enabled`, `transport`, `service.pool`, `service.waitSeconds` and
     `service.tokenTtlSeconds` are settings: config only (a value per stage in a stage file), never env. See
     "Transports" below.
   - `config/app/AI/Sandbox/workspaces.php`: `store` (`manifest` or `drive`), `objectStore` (`sandbox-workspaces`), `keyPrefix`,
     `idleReleaseSeconds`, `maxSyncedFileBytes`, `uploadInBackground`, `storedWorkspaceQuotaBytes`, the state note,
     the content cache, `preloadDirectory`.
   - An object store `sandbox-workspaces` (`config/app/Common/ObjectStorage.php`, `PLATFORM_STORAGE_SANDBOX_WORKSPACES_*`).
4. In the deploy: `app:agent-sandbox:check-runner` (exit 1 on a problem) and `app:agent-sandbox:seed` (the preload).
   The seed writes the drive library space whatever the sandbox's state; it skips the preload workspace with a note and
   exits 0 while the sandbox is disabled or the workspaces' object store is not configured (it names what to set), so
   it can stay in the deploy of a host without the sandbox. An error of a configured store still exits 1.
5. The table `SandboxActionLogEntries` through the schema diff (`app:entity:show-sql SandboxActionLogEntry`). Only
   needed while the sandbox is on: ddd-agents' (≥ 0.5.0) `app:agent:check-installation` does not require it while
   `AI.Sandbox.runner.enabled` is off.
6. Two worker loops: `app:agent-sandbox:sessions --sweep` every minute and `app:agent-sandbox:sessions --expire` once
   a day. Before a runner rollout: `app:agent-sandbox:sessions --offload`.
7. Admin: one controller with `use SandboxesControllerTrait;` (operators only; the access hook
   `throwForbiddenUnlessSandboxesAccessAllowed()`), and the screens from `@mgamadeus/ddd-agent-sandbox/screen` with
   `createSandboxesApi({ baseApi, apiPrefix })`.
8. With ddd-agents: bind the skill in `config/app/AI/skillPackages.php`
   (`'Agent.Sandbox.Shell' => [SandboxShellMCPPackage::class]`, the document skills to `[]`) and gate it in
   `skillRequirements.php`. The package requires the account right `useSandbox` (ddd-agents maps it to roles in
   `AI.accountRights`, by default the superadmins) and an admin with access to all resources
   (`MCPRequiresAdminWithAccessToAllResources`).
9. With ddd-clouddrive: `store` = `drive`, the transfer proxy beside the runner pool (`RUNNER_TRANSFER_PROXY_URL`; it
   forwards only to the drive service's `/drive-content/workingCopies/*` and sets the host's service credential), and
   once `app:agent-sandbox:migrate-to-drive` (see "Drive store").

## A project's sandbox

- **Installed software: `config/app/AI/Sandbox/image.yaml`** — `base` (base or full), `apt`, `python` (exact pins
  `name==1.2.3`), `npm` (exact pins, full only; installed below
  `/opt/npm-packages`, their programs linked into `/usr/local/bin`, their libraries on `NODE_PATH`), `nodeProjects` (full only: `{source, target, pnpm}`,
  a project folder whose `package.json` and lockfile are installed exactly as locked into `target`, a folder `/opt/<name>`;
  `pnpm` = the exact pnpm version for a `pnpm-lock.yaml`, without it `package-lock.json`; install scripts do not run, a
  `.npmrc` is never copied; a session links its sources' `node_modules` to `<target>/node_modules`), `fonts` (paths or globs), `files` (project path → absolute image
  path), `env`. `app:agent-sandbox:build-image --image=<registry path> --build --push` writes the Dockerfile
  (`FROM` the module image of the installed version) and builds it; the tag is `<module version>-<first 12 characters of the config hash>`.
  The hash is written into the image and reported by `/healthz`; `check-runner` fails on drift.
- **Preloaded content: a folder, default `resources/Sandbox/preload/`** — templates, kits, sample files.
  `app:agent-sandbox:seed` makes the store equal to the folder; every claim restores it read-only below
  `$SANDBOX_PRELOAD` (`/workspace/.preload`), never saved; a `start.sh` at its top runs once per session.
- **Runtime rules** — `SandboxSessionRulesService` answers per workspace: pool, timeout caps, background jobs,
  session environment. Override it (same-path subclass) for rules per agent space or role.
- **Network** — `AI.Sandbox.runner.network.mode`: `off` (default; the NetworkPolicy lets nothing out) or `allowList`
  (the sessions get `HTTP(S)_PROXY` of the egress proxy component `deploy/k8s/egress-proxy`, which lets only
  `allowedHosts` through). `check-runner --isolation` probes from inside a throwaway session: empty, without the
  workspace store (`SandboxWorkspacesService::claimThrowawaySession()`), so it works on a drive-backed host without a
  manifest store. Exit 1 when a session reaches what it must not; a probe that cannot run (no free slot, no answer) is
  reported as `isolation: UNAVAILABLE` with its reason and no exit 1 (JSON `isolationUnavailableReason`). "does not
  fit this package or project" means a contract, API, image or capability problem of a pod only.
- **Capacity** — one session per pod; when every pod is busy the idle sessions are released once, then the call is
  refused clearly (no queue).

## Drive store

Beside ddd-agents 1.x, 2.x or 3.x and ddd-clouddrive 1.x or 2.x (the client of the drive service
ddd-clouddrive-server; Composer `conflict` outside that range), `AI.Sandbox.workspaces.store` = `drive` selects
`SandboxDriveWorkspaceStoreService`, a `SandboxLiveWorkspaceStore`: the workspace service hands every step of a key it
serves to it, every other key stays in the manifest store.

**Rollout order:** the runner image of the package version first (or together with the PHP), then the PHP. From 0.6.0
the PHP hands the runner restore URLs whose working-copy token sits in the URL fragment; a runner below 0.6.0 sends
them without the token and every restore answers 403 (`check-runner` reports such a runner as not serving). A patch release that does not change the protocol (0.6.1)
keeps runners of the same minor serving: no runner rollout is needed for it. 0.7.0 raises the minimum again (contract
0.7, the service mode): deploy the runner image 0.7 first, then the PHP; with the service, runner → broker → PHP
("Service mode"). 0.8.0 rebuilds runner and broker (tenant-file reload, ingress listener, `apiMode`): the runner image
first, then the broker, then the PHP.

- **Which keys:** `space-<agentSpaceId>` and a key a call of the space bound (an eval run's), when the agent space has
  an own drive (ddd-clouddrive's `DriveSpaceMountResolverService::findOrCreateOwnDriveSpace()`); a key with an eval
  scratch drive. `account-<id>`, keys made from files (`createWorkspaceFromFiles()`) and `system.*` stay in the
  manifest store; an agent space without an own drive (link table missing, host gives none) too.
- **Rights:** every drive call of a session runs as the conversation's operator (`runAsOperator()`: a USER call context
  built by the host's `DriveCallContextProvider`), also from a worker or a console; only the store's own lookups (own
  drive by the space key `agentSpace:<id>`, scratch drive `evalScratch:<key>`, a space by id) run SYSTEM as
  `sandbox`, the library seed as `sandbox-library-seed`, the migration as `sandbox-migration`.
- **Claim:** the runner gets the own drive's base map (latest versions plus the saved, uncommitted entries) with
  restore URLs (the drive service's working-copy reads, the working-copy token in the URL's fragment
  `#driveToken=<token>`) through the transfer proxy, and every further space of the mount resolver read-only below
  `drivespaces/<name>/` (the library as `drivespaces/library/`, `$SANDBOX_PRELOAD` points there, its `start.sh` runs
  once per session).
- **After a call:** the runner's status names the call's changes; the flush stages them in the working copy (in chunks
  of at most `DriveWorkingCopiesService::MAX_STAGED_CHANGES`, the outcome a `SandboxDriveStagingResult`), the runner
  uploads the snapshots to the drive service's staged-blob routes (whole or in parts, the working-copy token in
  `X-Drive-Token`) and PHP completes each blob (`DriveWorkingCopiesService::completeStagedBlob()`). Nothing is visible
  in the drive yet.
- **Failed paths:** one refused path never costs the others. A path the service refuses on staging or completion
  (`FOLDER_TRASHED`, `BLOB_PURGED`, `NODE_LOCKED_BY_TRANSFER`, a 400 or 404) or whose upload fails stays unsaved and
  is saved again by the next flush; the save ends with one error that names each failed path with its reason code
  (`describeDriveRefusal()`, `describeUploadFailure()`; a runner from 0.6.0 passes the service's `reasonCode` of a
  refused PUT on).
- **Commit:** at the end of a turn (settled-turn listener: the conversation's changes), at release (every change),
  on `drive commit` in the shell; the runner's base moves in the drive's after-commit hook
  (`SandboxDriveWorkingCopyListener`). A conflict stays uncommitted and comes back as one note of the next call.
- **Pull:** at the first call of every turn, and at the next call when the working copy carries ddd-clouddrive's pull
  mark (`DriveWorkingCopiesService::requestPull()`, set by the browser file sink); both consume the mark. A
  delegation tree shares its root's conversation key while every sub-agent has a turn key of its own: the session
  state remembers the last `SandboxDriveSessionState::MAX_PULLED_TURN_MARKS` pulled turns
  (`SandboxDriveSessionState::$pulledTurnMarks`, each `SandboxDriveSessionState::buildPulledTurnMark()`, written by
  `SandboxDriveSessionState::notePulledTurn()`, read by `SandboxDriveSessionState::hasPulledTurn()`), so calls of the
  parent and its sub-agents that take turns pull once per turn, not at every switch. They share one workspace, so a
  sub-agent's files and commits are already there; another writer's change in the middle of a turn comes in with the
  pull mark or `drive pull` in the shell, not with a switch. A version still uploaded or in the malware scan is waited
  for (30 s), else held back with the cursor; so is every change sent without content that can still come in
  (`SandboxDriveWorkspaceStoreService::BLOB_STATES_CONTENT_STILL_COMING`; only blocked, failed or purged content lets
  the cursor pass), so a fresh download is never lost to `drive get`. The feed
  gives a new file its sha256 only at the release: content released during the pull goes out with the hash read again
  from the version (`SandboxDriveWorkspaceStoreService::applyReleasedFactsOfVersion()`), and a change still without a
  hash is not sent and holds the cursor (`SandboxDriveWorkspaceStoreService::isContentHash()`). Writers other than the
  runner (browser file sink, imports, `copyFiles`) write without the working copy's key: the feed leaves out what the
  working copy wrote itself, and the runner holds only what it committed.
- **`drive` CLI** in the shell (status, diff, commit, pull, get, pin): its requests are answered by PHP under the
  rights of the conversation's owner.
- **Config** `config/app/AI/Sandbox/drive.php` (`AI.Sandbox.drive.*`): `thresholdBytes` (own-drive files above stay
  not local), `eagerMaxFiles` / `eagerMaxBytes` / `eagerTextFileMaxBytes` (the eager window of a large space),
  `maxDriveRequestsPerPreparation`, `mirrorBudgetBytes`, `mountTextMaxBytes`, `ignore`, `maxRequestRounds`,
  `libraryTitle`.
- **Large spaces are not copied whole.** A claim reads the base map and grants the restores of every file it copies in
  ONE call (`SandboxDriveWorkspaceStoreService::prefetchRestoreUrls()`, I14B of ddd-clouddrive 2.3+ /
  ddd-clouddrive-server 3.4+; the blob states come with the base map): a first call costs about 11 drive calls plus 5
  per mount whatever the number of files. While the own files up to the threshold exceed the eager window (200 files,
  64 MB), only text files up to 256 KiB are copied, the shallowest first
  (`SandboxDriveWorkspaceStoreService::selectLazyOwnPaths()`, `SandboxDriveWorkspaceStoreService::isEagerTextPath()`);
  every other file goes to the runner as `lazy`: listed in `.drive-index` and `drive status`, fetched by `drive get
  <path|folder>` (versions, working copy and grants read once per space:
  `SandboxDriveWorkspaceStoreService::prefetchRequestedItems()`) or kept local by `drive pin <folder>`. Pulls follow
  the same window. The runner holds no FUSE for the writable own drive, so nothing is fetched on open; the state note
  says so (`SandboxDriveWorkspaceStoreService::NOT_LOCAL_FILES_LINE`). Every preparation runs under a ceiling of drive
  calls (`SandboxDriveWorkspaceStoreService::runWithDriveRequestCeiling()`, ddd-clouddrive 2.3+). Older clients and
  runners keep working: without I14B each file is granted alone, an older runner ignores `lazy` and the store never
  materialises a lazy path for it.
  Defaults: `SandboxDriveWorkspaceStoreService::DEFAULT_EAGER_MAX_FILES`, `SandboxDriveWorkspaceStoreService::DEFAULT_EAGER_MAX_BYTES`,
  `SandboxDriveWorkspaceStoreService::DEFAULT_EAGER_TEXT_FILE_MAX_BYTES` (text: `SandboxDriveWorkspaceStoreService::EAGER_TEXT_EXTENSIONS`),
  `SandboxDriveWorkspaceStoreService::DEFAULT_MAX_DRIVE_REQUESTS_PER_PREPARATION`; what may go into the sandbox:
  `SandboxDriveWorkspaceStoreService::isBlobStateRestorable()`; the pull of the targets:
  `SandboxDriveWorkspaceStoreService::buildPullPlanOfTargets()`.
- **Preload:** `app:agent-sandbox:seed` also writes the preload folder into the library space (found by its kind;
  created on first seed with the space key and scope key `library`, a host overrides the scope keys in
  `SandboxDriveLibrarySeedService::buildLibraryScopeKeys()`; new or changed files only).
- **Moving existing workspaces:** `app:agent-sandbox:migrate-to-drive [--workspaceKey=space-<id>] [--dryRun]` copies
  the manifest-store workspaces of agent spaces into their own drives (working copy `migration-<key>`, origin
  MIGRATED; idempotent; the manifest store is left as it is, so switching back to `manifest` finds it unchanged). A
  failing workspace is reported as `failed: <reason>`, the run goes on and the command exits with failure.

## Transports

| | `direct` (default) | `service` |
|---|---|---|
| Reaches | the runner pods of `host` / `pools` (headless Service), the pod address pinned per session | the sandbox service: control plane `service.url` with `X-API-Key`, data plane per sandbox (`url` + `Authorization: Bearer <token>` from the create answer) |
| Claim | `POST /v1/sessions` pod by pod; all busy → own idle sessions released once → refused | one `POST /v1/sandboxes`, then `POST {url}/restore` (inline files or the drive block); a live sandbox of the key (`created: false`, another conversation or process of the agent space works in it) or a restore answered `ALREADY_RESTORED` is never released for an own failure; its `restoreState` decides: `done` → attached, `running` → waited for (every 1 s, at most 60 s), `none` → restored here; `CAPACITY_EXHAUSTED` / `TENANT_QUOTA_EXCEEDED` → own idle sessions released once → refused |
| Command | one blocking call | `POST {url}/execs` with `waitSeconds` and a random `clientExecId`, then the events with a cursor until `exit`; a `request` event (the `drive` CLI) is answered by the drive store, `continue` resumes; cut connections, heartbeats and `gap` are followed through |
| Retries | the caller's (`runOnSession`: session gone → claim again; unreachable → once) | the same, plus: token refreshed before it expires and once on `TOKEN_EXPIRED` or `TOKEN_INVALID` (a second refusal is thrown); `429 RATE_LIMITED` waited for (at most 60 s per call); `SANDBOX_GONE` / `SANDBOX_NOT_FOUND` = session gone; a control call that never connected once more; the restore of a fresh pod with growing pauses; create, exec start (same `clientExecId`) and `continue` over the outage window (see "Service mode") |
| Check | `check-runner`: each pod's `/healthz`, contract minor | `check-runner`: the service's `/healthz` (`apiVersion` v1), `/v1/me`, each pool of `/v1/pools` (`runner.apiVersion`, image configuration, capabilities) |

Both transports extend `SandboxHttpTransportService`, the shared HTTP layer: time limits per call, an error answer of
the runner or the service turned into `SandboxRunnerException`, no redirects, and UNREACHABLE (never connected, safe to
repeat) kept apart from NO_ANSWER (connected, then no answer: the other side may have acted).

The session handle (`SandboxRunnerHandle`: transport, url, sandbox id, token and its expiry, pool) is kept with the
session in the shared cache. A session keeps the transport it was claimed over until it ends: switching the setting
(also back to `direct`) never breaks a live session. `waitSeconds` bounds every call that waits on the service (8
behind a gateway that cuts after 10 s); `extraHeaders` are sent with every call (e.g. `X-Gateway-Token`). The agent's
tools are the same on both transports (foreground default 180 s), except for long commands (next section).

## Long commands as background jobs

Beside ddd-agents (1.x, 2.x or 3.x, the Composer range of this package) with background jobs (`AgentBackgroundJobProviderInterface`), the `shell` tool lets a long command go
on in the background instead of holding the turn (settings in `config/app/AI/Sandbox/shell.php`, `AI.Sandbox.shell`):

| Where | What happens |
|---|---|
| transport `service`, a root conversation the core admits (`AgentBackgroundJobsService::decideAdmission()`), rules allow background jobs, fewer than "shells minus one" (2) commands of the conversation in the background | the command starts as a foreground exec with the job limits (default 600 s, at most 1800 s; an explicit `timeoutSeconds` stays the limit) and is followed for `AI.backgroundJobs.detachWindowSeconds` (30). Ended within it: the answer of today. Still running: a background job of kind `sandbox.exec` (reference `<sandboxId>:<execId>`, `workspaceKey`) is registered, the answer says `Still running in the background as job #N` with the output so far (its last 2,000 characters); nothing is saved yet. A refused job or a stopped turn kills the command |
| same, `background: true` | the same, followed only `AI.Sandbox.shell.backgroundStartWindowSeconds` (5) |
| transport `direct`, `background: true` | the runner's background job; after 5 s it is read once: ended → its result; still running and admitted → registered as `sandbox.exec` (`<sessionId>:<jobId>`) |
| a sub-agent, an eval or console call (the core admits no job there: a sub-agent, a synchronous drive, no stored conversation) | as before: foreground limits (default 60 s, at most 180 s), `background: true` starts the runner's background job and answers a jobId to ask with |
| a limit of the conversation in the core (`AgentBackgroundJobAdmission::isRefusedByALimit()`: jobs since the owner's newest message `OWNER_TURN_JOBS`, unreported jobs `TOO_MANY_JOBS`, a scheduled run that started its maximum `SCHEDULE_RUN`, `AI.backgroundJobs.scheduledRun.maxJobsPerRun`, 20) | without `background` the command runs with the foreground limits; `background: true` starts nothing, on both transports, and answers the core's refusal followed by `Nothing was run.` |
| two commands of the conversation already in the background | foreground limits; `background: true` is refused, nothing runs |
| the conversations that share the workspace hold both background places (`WORKSPACE_BACKGROUND_LIMIT`) | the command runs in the foreground for at most `WORKSPACE_LIMIT_FOREGROUND_TIMEOUT_SECONDS` (30 s), so the last shell stays free for commands that end quickly; `background: true` is refused with "… or run it in the foreground only if it ends within 30 s.", nothing runs; a command that times out there is not advised to use `background: true` (the answer says it could not run in the background either). The places are counted and reserved under the lock of the marks before the start, also for a workspace without a session yet (`SandboxWorkspacesService::reserveDetachedExecPlace()` claims the session first) |

A scheduled run (beside ddd-agents with scheduled runs that wait for their jobs) detaches like a chat: the run waits
for the notification of its background commands before it reports and books itself as done.

`shell {jobId}` takes the job number the answers print (`12` or `#12`) or the exec id of a command that runs as a
background job of the conversation: it answers where the job stands without asking the runner; with `killJob` it stops
the job as the agent (`stopJobByAgent()`, no notification). A job of another conversation that shares the workspace is
refused ("… only that conversation can read or stop it. Nothing was done.") and never stopped.

**Host duties:** run the transports, workers and the reaper cron of ddd-agents' background jobs (the transport
`ai_background_jobs` carries the checks and the end of a sandbox job, which saves the workspace: allow up to about 90 s
per message). For hours-long commands raise `AI.backgroundJobs.maxRunSeconds`, `AI.Sandbox.runner.maxJobTimeoutSeconds`
and the runner's per-tenant `limits.maxExecSeconds` together. A host that overrides the skill file
`Agent.Sandbox.Shell` copies the new wording of the package's file: a stale copy teaches the model to poll a running
command and to set wake-ups for it. The detaching needs no new runner or broker of its own; without ddd-agents nothing
is registered and the tool behaves as before.

`SandboxExecBackgroundJobProviderService` (namespace registered only beside the port) reads the command through the
session the cache holds (`SandboxWorkspacesService::readDetachedExec()`: no claim, no restore; a missing or other
session or a gone sandbox ends the job `LOST`), refuses a `drive` verb the command calls after it was detached
(`continue` with `ok: false`; the job waits for the host once), and after the end collects exit code, duration, the
start and end of the output as a marked passage, the spill file, and saves the workspace in its own process under the
workspace's save lock (`saveAfterDetachedExec()`, the job's owner as operator). `cancel()` kills the command,
`describeLive()` reads only the mark (`shell default · running 95 s`).

The marks of detached commands (`SandboxDetachedExec`) live beside the session in the shared cache
(`sandboxWorkspace.detachedExecs.<workspaceKey>`, bound to the session id): the idle release leaves a session with a
mark alone until the mark's deadline (start + limit + 60 s); the conversation's next commands move to another shell
(`Ran in shell2: shell default is busy with background job #12 …`). Transport port: `SandboxDetachableExecTransport`
(window, read the exec view, kill), served by the service transport.

The port answers with two value objects; hosts read them, only the transport builds them:

- `SandboxExecWindowResult` — what a foreground command did within its window (`executeWithinWindow()`,
  `continueExecWithinWindow()`), built by the transport through `ended()`, `paused()` or `stillRunning()`. `hasEnded`
  with `execAnswer` = the exec result; `isPaused()`: `execAnswer` is the `DRIVE_REQUESTS` answer of the in-session
  `drive` CLI, and `secondsLeftInWindow` is what the drive loop may still spend before the command counts as still
  running; `isStillRunning()`: no answer, the exec is left untouched and may be detached. `outputSoFar` is the end of
  what the command printed in the window (at most `OUTPUT_SO_FAR_MAX_CHARACTERS`, 2,000; `cutToOutputSoFar()`), the
  text the `Still running in the background` answer shows. `toLoopAnswer()` gives the live store's loop
  (`SandboxLiveWorkspaceStore::answerPausedCommand()`) the result, the next pause or the mark
  `{status: STILL_RUNNING, execId}` (`STATUS_STILL_RUNNING`), which ends that loop. A command still running or still
  paused after the window is detached by `SandboxWorkspacesService` (mark `SandboxDetachedExec`), and the shell tool
  registers its job. The window never kills a command and never reports `NO_ANSWER`.
- `SandboxExecView` — one read of a detached command without following it: `readExec()` on the service transport
  (`fromServiceExecView()` over `GET …/execs/{execId}`), on the direct transport the runner's background job mapped onto
  the same form (`fromDirectJobView()`, job state → result status by `RESULT_STATUSES_BY_JOB_STATE`); both are what
  `readDetachedExec()` returns. `state` is `running`, `paused` (with the `driveRequests` it waits on, a
  `SandboxExecDriveRequests` set of `SandboxExecDriveRequest`: request id, verb, the runner's payload; the provider
  refuses them by `refuseDriveRequestsOfDetachedExec()`) or `finished` (with `result`: `status`, `exitCode`, `timedOut`, `durationMs`, `cwd`, the head and tail
  of `stdout`/`stderr`, `spillPath`); `shellName` and `startedAt` feed the live mark. The provider maps a finished
  view to the job's end (`SandboxExecBackgroundJobProviderService::mapEndState()`: OK with exit 0 SUCCEEDED,
  TIMED_OUT TIMED_OUT, KILLED CANCELLED, everything else FAILED), its note (`buildEndNote()`) and outcome text
  (`buildOutcomeText()`).

Smaller pieces: `SandboxDetachedExecReference` (workspace key, sandbox id, exec id) is what
`SandboxDetachedExec::parseReference()` and `SandboxExecBackgroundJobProviderService::parseJobReference()` read from
`<sandboxId>:<execId>` (and the job's `workspaceKey`); `SandboxDetachingDecision` is the answer of
`SandboxShellMCPPackage::decideDetaching()` (the `DETACHING_REFUSAL_*` refusal or null, the conversation's job numbers,
the reserved place, the core's refused admission). Inside the window `SandboxExecWindowContinuation` is the `continue`
the live store calls for each drive round (it keeps the last window result) and `SandboxExecOutputCollector` keeps the
output so far while the service transport follows a command; neither is a service.

**Breaking (port, 0.8):** `SandboxLiveWorkspaceStore::answerPausedCommand()` takes an optional `?callable $continueExec`
(the window's continue: exec reference and responses → the next answer); an own implementation of the port adds the
parameter and, when it is given, continues the command through it instead of the runner client's `continueExec()`.

**PHP API of the client (breaking in 0.7):** every per-session method of `SandboxRunnerClientService` (`execute()`,
`continueExec()`, `readJob()`, the file, manifest, drive, release and admin reads) takes a `SandboxRunnerHandle` instead
of `(runnerAddress, sessionId)`; `continueExec()` takes the exec reference (`seq` on `direct`, `execId` on `service`).
`SandboxSession` and `SandboxRunnerClaim` carry the handle (`getRunnerHandle()`, `setRunnerHandle()`); a session cached
by 0.6 reads as a `direct` handle (`SandboxRunnerHandle::forDirectSession()`). Hosts that call only
`SandboxWorkspacesService` and the stores change nothing; an own implementation of `SandboxLiveWorkspaceStore` adds
`attachLiveSession()` (the claim attached to a live sandbox of the key, nothing restored).

## Service mode

The service is the broker (`broker/`, roles `api,edge` and `transfer`) in front of a runner pool in `RUNNER_API_MODE`
`service` or `both` (`runner/README.md` "Service mode"). Contract of the API: `broker/README.md`.

**2.0 (single-tenant hardening):** sessions run in namespaces of their own (`runner/README.md` "Session
namespaces"); the service signs per audience, binds tokens to the runner, records every binding in a ledger
(`BROKER_LEDGER`) and limits transfers per tenant (`broker/README.md`). The upgrade has required steps, in order:
`docs/operations.md` "Upgrade to 2.0".

**Prerequisite of 0.7: exactly one `api,edge` replica, strategy `Recreate`** (`deploy/k8s/broker/deployment-broker.yaml`;
the renderer refuses `brokerReplicas` other than 1). Two replicas could bind one workspace key twice; the list of known
limits is in `broker/README.md` "Not in version 1". `transfer` holds no state and may run with more replicas.

**Images:** the broker is released with the runner, same tag as the Composer package:
`ghcr.io/ddd-framework/ddd-agent-sandbox-broker:<version>` (one binary, roles by `BROKER_ROLES`; `broker version`
prints the release). Hosts pin it by digest (`brokerDigest`).

**Rendering** (`app:agent-sandbox:render-deploy`, `AI.Sandbox.runner.deploy.service`, mode `both` or `service`):
required besides `tenantsFile` and `publicKeysDirectory` (since 2.0: the folder with `<audience>-public-keys.json` for
data, internal, receipt, transfer and status (`SandboxDeployRenderService::KEY_AUDIENCES`; the runner's ConfigMap gets
`SandboxDeployRenderService::RUNNER_KEY_AUDIENCES`), from `broker keygen -audiences`; the single `publicKeysFile` of
1.0 is refused) are `brokerDigest` (`sha256:<64 hex>`: the broker image is rendered with tag and digest) and
`transferClusterIP` (the fixed ClusterIP of `sandbox-transfer`: the runners have no DNS and reach the transfer only by
that address), plus `driveUpstreams`. Optional: `ledgerNamespace` (default `SandboxDeployRenderService::DEFAULT_LEDGER_NAMESPACE`, `sandbox-broker-state`),
`kubernetesApiCidrs` (the API server's addresses the broker may reach for the ledger; default `0.0.0.0/0` on 443/6443),
and for the upgrade from 1.0 only `legacyPublicKeysFile` (the running broker's single key: the runners then also accept
it and do not yet require bound tokens; remove it once the 2.0 broker runs, `docs/operations.md`). The command prints
the apply steps; the order is:

1. `kubectl apply -k <overlay>/broker-state` (the binding ledger's namespace and RBAC);
2. `kubectl apply -k <overlay>/broker` (broker with one replica, transfer; the Secret `sandbox-signing-keys` exists);
3. `kubectl apply -k <overlay>` (the runner pool in mode `both` or `service`);
4. let the transfer pods into the drive service: `<overlay>/drive-ingress-from-transfer.example.yaml` is a
   NetworkPolicy per `driveUpstreams` entry in the drive's namespace (pods from `podLabels`, e.g.
   `app: clouddrive-server, role: web`; ingress from `sandbox-transfer` in the broker namespace). It is an example in no
   overlay: apply it only where an ingress policy already isolates the drive pods (policies add up), otherwise merge the
   rule into the drive's own policy. Without it the drive refuses every transfer.

An upgrade of an installation that runs the service already goes runner first, then the broker (Recreate: a short gap
the client waits through), then the PHP: the broker reads `restoreState` from the runner (and falls back to the older
`restored`), the PHP needs `restoreState` from the broker.

**Operation:** a change of the tenant file (a new or revoked key, quotas, pools, drives) needs no rollout: every broker
role reloads it within `BROKER_TENANTS_RELOAD_INTERVAL` (default `3s`) or at once on `SIGHUP`; an invalid file is
refused and the previous one stays (`broker/README.md` "Reload"; the base keeps the ConfigMap's name fixed for this).
Behind an ingress, `BROKER_INGRESS_LISTEN` gives the ingress a port of its own, the only one whose `X-Forwarded-For`
counts (`broker/README.md` "Ingress listener"): the port goes into the broker container and the Service, the Ingress
backend points at it, and a NetworkPolicy admits only the ingress controller to it. The runner's `/healthz` names its
`apiMode` (`direct` | `service` | `both`).

**Update to 0.8:** the runner image first, then the broker. The base `deploy/k8s/broker` keeps the tenant ConfigMap's
name fixed (`disableNameSuffixHash`); the first apply after the update renames it from its hashed name and rolls the
broker and transfer Deployments once (with `Recreate` a short 503 window), later tenant changes update it in place. An
overlay with `behavior: replace` keeps the option. Mount the tenant file as a directory, never by `subPath` (a
`subPath` mount is never updated).

**What the client relies on (API v1, 0.7):**

| Item | Meaning |
|---|---|
| `restoreState` | `none` \| `running` \| `done` in the answer of `POST /v1/sandboxes` (always `none` with `created: true`) and of `GET /v1/sandboxes/{id}`; `done` only after a restore ended successfully. An answer without it is `INVALID_ANSWER` |
| `409 NOT_RESTORED` | exec start and drive routes before `restoreState` `done`; file routes stay open (large files are PUT after the restore) |
| `clientExecId` | optional on `POST {url}/execs` (1–64 of `[A-Za-z0-9_-]`): the runner starts the command once; a repeat answers `200` with the first start's view (same fields as `201`). The client sends a random one per start and repeats an unclear start with it |
| `continue` | repeatable: requests answered already → `202` without effect; `400 UNKNOWN_REQUEST` only for ids that never waited |
| `503 UNAVAILABLE` | the edge sent nothing to a runner (dial error, no runner; also create until the broker polled every runner once after its start, with `Retry-After`): safe to repeat |
| `502 UPSTREAM_UNCLEAR` | the call was on its way and its outcome is open: repeated only where the runner applies it once (`clientExecId`, `continue`, an idempotent create by workspace key); a restore reads `restoreState` instead |

The outage window of the client: a start, a `continue`, a create and the events of a running command are asked again
until more than 5 calls in a row failed AND the first of them is at least 60 s ago (a broker restart is waited for).
Past it a start never sent is `UNAVAILABLE` (nothing ran), any other is `NO_ANSWER` (never run again). The client follows
no redirects; `Idempotency-Key` headers are stripped by the edge.

## Runner contract

`runner/README.md`. `SandboxRunnerContract::CONTRACT_VERSION` equals the package version; compatible is the same major
as `CONTRACT_VERSION` and at least `MINIMUM_CONTRACT_VERSION` (from 1.0 on a minor only adds; a 1.x package also accepts
the runners of the 0.x minor of `MINIMUM_CONTRACT_VERSION`, 0.8.x, whose protocol it speaks); while the major was 0, also the same minor as `CONTRACT_VERSION`. With a store other than the manifest
store `check-runner` requires the capability `drive`. A minor that changes the runner protocol (0.6.0: the
working-copy token of the drive store; 0.7.0: the service mode and `restoreState`) is rolled out runner first, then
PHP: `check-runner` refuses a 0.6.x runner beside 0.7 and a 0.7 runner beside 0.6.x (a dev runner reports `0.7.0-dev`). Over the `service` transport the check
is the service API version instead (`SandboxServiceContract::API_VERSION`, same major): applications on one service
fleet do not upgrade together.

## Development

```bash
composer install && vendor/bin/phpunit        # also runs inside a host's vendor/mgamadeus/ddd-agent-sandbox (host autoloader)
# database suite, a run of its own on ddd-agents' throwaway databases (vendor/mgamadeus/ddd-agents/tests/Integration/docker-compose.yml), both engines:
DDD_AGENTS_TEST_DRIVER=pdo_mysql vendor/bin/phpunit --testsuite integration
DDD_AGENTS_TEST_DRIVER=pdo_pgsql vendor/bin/phpunit --testsuite integration
docker run --rm -v "$PWD/runner:/src" -w /src golang:1.27.4-trixie sh -c 'go vet ./... && go test ./...'
docker run --rm --init -v "$PWD/broker:/src" -w /src golang:1.27.4-trixie sh -c 'go vet ./... && go test -race ./...'
docker run --rm --init -v "$PWD/deploy/compose/testkit:/src" -w /src golang:1.27.4-trixie go test -race ./...
cd web && pnpm install && pnpm typecheck && pnpm test && pnpm build
```

Compose test of the service (`deploy/compose/`, Docker with compose v2 and python3): `deploy/compose/up.sh` builds the
images, generates throwaway keys outside the repository and starts broker (`api,edge`), transfer, two runners (one
`service`, one `both`), a fake drive and a toolbox (test kit `deploy/compose/testkit`: `fakedrive`, `sbxtool`);
`runner/test/service-e2e.sh` runs the end-to-end and negative checks against it (starts and stops the stack itself),
including the broker's ingress listener (`BROKER_INGRESS_LISTEN`: a key with `sourceRanges` and the create answer's
`url` behind `X-Forwarded-*`, believed only on that port) and the reload of the tenant file (a removed key, a removed
tenant and a refused file reach api+edge and transfer within `BROKER_TENANTS_RELOAD_INTERVAL`, 2 s in the stack, and at
once on SIGHUP; data tokens minted before stay valid);
`deploy/compose/down.sh` removes containers, networks and the keys. CI runs the PHP, runner, broker, test kit and web
jobs.

Untrusted input: no byte from a workspace is interpreted by the server (pictures decoded by `RasterImageDecoder`,
documents parsed inside the sandbox, files served as untrusted content); raw sinks are listed with their reason in
`config/untrusted-sinks-allowlist.php` and checked by `tests/UntrustedSinkScanTest.php`.

## Server messages (text export)

`i18n/server-messages.json` lists the messages this package's endpoints answer with (user-facing exceptions, message
constants, refusal reasons), each with a hint for translators. A host merges it into its text export with
`vendor/bin/ddd-server-messages collect` (mgamadeus/ddd >= 3.42) and never prunes a key a package lists. After changing
a message: `php vendor/bin/ddd-server-messages build`, write the hint of a new key (at least 40 characters); CI runs
`build --check`. A host stores each message as an app translation key, so a message holds at most 255 characters and
no markup (`PATH` or a `%s` value instead of `<path>`): `build --check` of mgamadeus/ddd 4.7.2 or later refuses both,
and `tests/Config/ServerMessagesStorableAsTranslationKeysTest.php` checks every message of the manifest.

## License

MIT

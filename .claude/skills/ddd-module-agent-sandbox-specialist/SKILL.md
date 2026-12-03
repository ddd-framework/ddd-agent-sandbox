---
name: ddd-module-agent-sandbox-specialist
description: "Installs, configures and extends mgamadeus/ddd-agent-sandbox: the runner (gVisor, contract in /healthz, images base and -full), store ports SandboxWorkspaceStore and SandboxLiveWorkspaceStore, the drive store on ddd-clouddrive 0.11 (workspace = the agent space's drive working copy, operator call context, X-Drive-Token, mounted spaces, drive get / pin, pull mark, migrate-to-drive, library seed), file changes of a shell call (AI.fileChanges), session rules, image.yaml and build-image, seed, render-deploy, admin SandboxesControllerTrait, beside ddd-agents agent.sandbox.shell (right useSandbox), Agent.Sandbox skills, turn-end flush. Use when adding the sandbox, check-runner fails, choosing the runner image tag or rollout order, restores answer 403, a save names failed paths (FOLDER_TRASHED, UPLOAD_COMPLETED), migrate-to-drive fails, sessions are busy, a workspace change is lost, drive pin is refused, no file under drivespaces/, network or pools, building the image, or a drive change never reaches the sandbox."
metadata:
  author: mgamadeus
  version: "0.6.1"
  framework: mgamadeus/ddd-agent-sandbox >= 0.4.0
---

# Agent sandbox

> Base patterns: See core skills in vendor/mgamadeus/ddd. Agent tools: ddd-module-agents-tools-specialist.

## Pieces

| Piece | Class / file |
|---|---|
| Runner contract | `runner/README.md`; `SandboxRunnerContract` (`CONTRACT_VERSION` = package version; same major, ≥ `MINIMUM_CONTRACT_VERSION`, while 0.x the same minor as `CONTRACT_VERSION`) |
| HTTP client | `SandboxRunnerClientService` (`resolveRunnerAddresses($pool)`, `readHealth()`, sessions, exec, jobs, files, manifest, admin reads) |
| Workspaces | `SandboxWorkspacesService`: `runShellCommand()`, `readBackgroundJob()`, `readWorkspaceFileBytes()`, `writeWorkspaceFileBytes()`, `buildStateNoteOnce()`, `releaseSession()`, `offloadAllSessions()`, `sweepWorkspaces()`, `expireWorkspaces()`, `createWorkspaceFromFiles()`, `deleteWorkspace()`, `seedPreloadContent()` |
| Store | port `SandboxWorkspaceStore` (tag `ai.sandbox_workspace_store`, chosen by `AI.Sandbox.workspaces.store`); built in: `SandboxManifestWorkspaceStoreService` (`manifest`) |
| Live store | port `SandboxLiveWorkspaceStore` (extends the store port): claim, record, save, CLI pause, release commit, turn-end commit, pull, state note, reset of the keys it serves live (`isLiveWorkspace()`); call context `SandboxWorkspacesService::setCallContext()` (`SandboxCallContext`) |
| Drive store | beside ddd-agents 0.15 and ddd-clouddrive 0.11 (client of the drive service): `SandboxDriveWorkspaceStoreService` (`drive`, `Services\Sandboxes\Agents\Drive\`), `SandboxDriveWorkingCopyListener`, `SandboxDriveLibrarySeedService` (overridable `buildLibraryScopeKeys()`), `SandboxDriveMigrationService`; config `AI.Sandbox.drive.*` |
| Drive calls | `runAsOperator()`: the operator's USER call context (host's `DriveCallContextProvider`), also from workers and consoles; own lookups (`agentSpace:<id>`, `evalScratch:<key>`, space by id) SYSTEM `sandbox`, seed SYSTEM `sandbox-library-seed`, migration SYSTEM `sandbox-migration` |
| Drive save | `stageChanges()` in chunks of `DriveWorkingCopiesService::MAX_STAGED_CHANGES` → `SandboxDriveStagingResult` (staged uploads, failure line per refused path) → runner PUTs to the service's staged-blob routes with `X-Drive-Token` (whole or parts) → PHP `DriveWorkingCopiesService::completeStagedBlob()` (parts from `buildPartEtagList()`); a refusal fails only its path (`describeDriveRefusal()`, `describeUploadFailure()` with the runner's `reasonCode`) |
| Drive restore | restore URLs carry the working-copy token in the fragment `#driveToken=<token>`; the runner (≥ 0.6.0) moves it into `X-Drive-Token`; stream mode reads through `readRestoreBlob()` |
| Rights | `SandboxAccountRights::USE_SANDBOX` (`useSandbox`) on `agent.sandbox.shell` and in `Agent.Sandbox.Shell` |
| Rules per workspace | `SandboxSessionRulesService::findRulesOfWorkspace()` → `SandboxSessionRules` (pool, timeout caps, background jobs, environment) |
| Admin | `SandboxesControllerTrait` → `SandboxesAdminService` (guard, audit, file delivery) → `SandboxAdministrationService` (runner, store); port `SandboxWorkspaceActivity` (tag `ai.sandbox_workspace_activity`) |
| Agent part | `SandboxShellMCPPackage` (`agent.sandbox.shell`), `SandboxAgentWorkspaceKeysService`, `SandboxSettledTurnFlushListener`, `SandboxAgentEvalWorkspaceParticipantService`, `SandboxAgentWorkspaceActivityService` |
| Images | `ghcr.io/ddd-framework/ddd-agent-sandbox-runner:<version>` (toolkit `base`) and `:<version>-full` (LibreOffice, Chromium headless shell, Node, Typst, fonts, the full Python list), same tag as the Composer package; every Debian package from a pinned snapshot date (`DEBIAN_SNAPSHOT`, read without the Valid-Until check, so an old snapshot still builds); a project image (`image.yaml` `base: base` / `full`) builds `FROM` the matching tag (`SandboxImageConfigService::renderDockerfile()`: `SandboxRunnerContract::CONTRACT_VERSION`, which the release sets to the package version, plus `-full`) and is tagged `<version>-<short hash>` (`buildImageTag()`) |
| File changes of a call | `SandboxCallChangesService` (limits from `AI.fileChanges`: `textMaxBytesPerSide`, `maxDiffedFilesPerCall`, `diffTimeBudgetMilliseconds`, `enabled`; binary endings never read) → `SandboxDriveChanges` (created folders included); `SandboxShellMCPPackage` hands them to ddd-agents as `AIConversationFileChangeDrafts`; `Agents\Trace\SandboxTraceStepEnricherService` (ddd-agents' `AgentTraceStepEnricher`) adds the terminal block of a `shell` step (read through `SandboxShellResultReader`) and marks `writeWorkspaceFile` / `editWorkspaceFile` steps (and stored steps of the old names writeFile, editFile) as file edits; the changed files themselves the trace of ddd-agents attaches from the recorded file changes |
| Building blocks of the file changes | `SandboxCallChangeBudget` (what one call may spend on reading changed texts: files, size per text, time; past it a change is recorded without texts); `SandboxKnownFileTexts` (texts the call holds itself for a file it writes: read before, written; used instead of reading the runner again); the "was the folder there before the call" check `SandboxFolderKnownCheck` for `SandboxCallChangesService::buildCreatedDirectoryChanges()`, as `SandboxDriveFolderKnownCheck` (drive workspace: below a path that was there, or the drive holds it; bounded drive lookups, found folders cached in the session) and `SandboxManifestFolderKnownCheck` (manifest workspace: the base manifest holds a file below it); drive-store state as value objects: `SandboxDriveSeenEntry` / `SandboxDriveSeenEntries` (per path the change signature and the facts of what was there before: kind, sha256, size, moved-from path, base version, node; kept in the session cache), `SandboxDriveVersionFact` / `SandboxDriveVersionFacts` (sha256 and size of a drive version), `SandboxDriveCommittedFile` / `SandboxDriveCommittedFiles` (files committed during a recording call, in commit order, with the state seen before); `SandboxShellResultReader` (the one place that splits a stored `shell` answer into status line, output, error output and background-job answer; the trace enricher reads through it, a test pins it to the tool's wording) |
| Skills | `config/app/AI/Skills/Agent/Sandbox/Shell.md` (`Agent.Sandbox.Shell`, sub-skills Documents, Pptx, Excel; the "Logos" part: SVG to PNG with CairoSVG, trim / transparent background / scale with Pillow, lxml, results to `out/<task>/` with `sources.json`), `Documents.md` (sub-skills Pptx, Pdf, Excel; points to the Logos part), `Pptx.md`, `Pdf.md`, `Excel.md` |
| Installation check | beside ddd-agents ≥ 0.5.0: `Services\Installation\SandboxFeatureTableConditionProviderService` — `SandboxActionLogEntries` is required by `app:agent:check-installation` only while the sandbox is on |

## Rules

- Workspace keys are plain (`[A-Za-z0-9][A-Za-z0-9._-]{0,127}`); `system.` is reserved (`system.preload`).
- The cache group (`AI.Sandbox.runner.cacheGroup`) must be shared by every process (sessions, unsaved marks, locks):
  Redis in production. APCu only for a single host.
- After a call the change is in the runner session and marked; a detached `app:agent-sandbox:sessions --flush=<key>`
  uploads it. A session lost in that window loses the call's change (logged as an error). The sweep saves overdue marks.
- One session per pod; all busy → idle sessions released once → `ConflictException` "Every sandbox slot is in use".
- `/workspace/.preload`, `node_modules`, `.cache`, `.runner` and other `EXCLUDED_PATH_SEGMENTS` are never saved.
- Lifetimes (`SandboxWorkspaceZones`): `work/<conversation>/` and the root 7 days after the last activity, `out/` and
  `inbox/` 30 days, `lib/` and `NOTES.md` never.
- Network is off by default. `allowList` needs the egress proxy component and the hosts in
  `AI.Sandbox.runner.network.allowedHosts`; `check-runner --isolation` probes it.
- Project software only through `image.yaml` + `app:agent-sandbox:build-image`; `check-runner` compares
  `imageConfigHash`.
- The MCP package requires an admin with access to all resources; a host narrows with a skill gate or widens with a
  same-path subclass of the package.
- Drive store: `space-<id>` keys (and keys a call of the space bound) of agent spaces with an own drive, and keys
  with an eval scratch drive, are drive workspaces; everything else stays in the manifest store. Pull at the first
  call of a turn and on ddd-clouddrive's pull mark (`requestPull()`), commit at the turn end / release / `drive
  commit`; a conflict stays uncommitted and becomes a note of the next call. The runner needs the transfer proxy.
- Mounted spaces (`drivespaces/<mount>/`) are read-only. `drive get <path>` fetches one file, `drive pin <folder>`
  keeps a folder local; the pin request names the folder's `spaceId` once and each item takes it
  (`completeRequestedItem()`), so a pin into a mount works (before 0.4.0 it read space 0 and was refused as not
  mounted).
- The shell starts in `work/<conversation>/`, workspace paths are relative to `/workspace`: a failed command whose
  stderr names missing relative paths gets their `/workspace` form as a hint
  (`SandboxWorkspaceZones::buildCwdRelativePathHintLines()`), e.g. `cat drivespaces/library/a.md` from the cwd.
- A host overrides behaviour by a same-path subclass under `App\` (rules, keys, activity names) or registers its own
  store / activity by the tags.

## Commands

| Command | Use |
|---|---|
| `app:agent-sandbox:check-runner [--isolation] [--format=json]` | deploy check; exit 1 on a problem |
| `app:agent-sandbox:sessions` | list; `--sweep` (every minute), `--expire [--dryRun]` (daily), `--offload` (before a rollout), `--release=<key>`, `--release-idle`, `--flush=<key>`, `--bench=N` |
| `app:agent-sandbox:seed [--dryRun]` | preload folder → store, with the drive store also → library space (every deploy) |
| `app:agent-sandbox:migrate-to-drive [--workspaceKey] [--dryRun]` | manifest-store workspaces of agent spaces → their own drives (idempotent; a failing workspace is reported as `failed: …` and the run goes on, exit 1) |
| `app:agent-sandbox:render-deploy [--output] [--image] [--stdout]` | Kustomize overlay of the runner pool |
| `app:agent-sandbox:build-image [--image] [--build] [--push] [--printTag]` | the project's runner image from image.yaml |

## Troubleshooting

| Symptom | Check |
|---|---|
| `no runner host is configured` | `AGENT_SANDBOX_RUNNER_HOST` / `AI.Sandbox.runner.host` |
| `contract … does not serve this package` | deploy the runner image of the package version: while 0.x the runner needs the minor of `CONTRACT_VERSION` and at least `MINIMUM_CONTRACT_VERSION` (a runner of an older patch of the same minor still serves, e.g. runner 0.6.0 beside package 0.6.1; before 0.5.1 every runner from 0.3 on was wrongly reported here) |
| `image configuration drift` | rebuild and deploy the project image (`build-image`) |
| `The object store "sandbox-workspaces" … is not configured` | `OBJECT_STORAGE_SANDBOX_WORKSPACES_*` |
| tools answer "sandbox is not enabled" | `AGENT_SANDBOX_ENABLED=true` |
| admin screen "No sandbox runner is configured" | the runner host of the PHP process serving the admin API |
| a drive workspace stays in the manifest store | the agent space has no own drive (link table, host resolver), or the key was made from files |
| `the runner has no transfer proxy` in the log | `RUNNER_TRANSFER_PROXY_URL` on the runner pods (drive store only) |
| restores fail with 403 (`failed` paths after a claim or pull) right after the PHP moved to 0.6.0 | the runner is older than 0.6.0 and sends restore reads without `X-Drive-Token`: deploy the runner image 0.6.0 (always runner first, or together with the PHP) |
| restores or uploads `UPSTREAM_REFUSED` 401/403 with a 0.6.0 runner | the transfer proxy must forward to the drive service's `/drive-content/workingCopies/*` (no bucket host any more) and set the host's service credential (`Authorization: Bearer`) |
| a save ends with an error naming some paths, e.g. `[FOLDER_TRASHED]`, `[NODE_LOCKED_BY_TRANSFER]`, `HTTP 409 [UPLOAD_COMPLETED]` | only those paths stay unsaved (the next flush retries them); the code is the drive service's refusal: restore or move the target folder, wait for the transfer |
| `app:agent-sandbox:migrate-to-drive` exits 1 | some workspace reports `failed: <reason>`; the others were moved, rerun for that `--workspaceKey` (idempotent) |
| a drive workspace stays in the manifest store after the move to ddd-clouddrive 0.11 | the drive service is unreachable or the own drive's space key `agentSpace:<id>` is missing (logged `no own drive`) |
| a file the server stored is not in the session | the writer must call `DriveWorkingCopiesService::requestPull()`; the next call pulls |
| tools not offered | the account lacks `useSandbox` (`AI.accountRights`) |
| `drive pin drivespaces/<mount>/…` refused as not mounted | runner and package before 0.4.0: update both (the image tag is the package version) |
| `No such file or directory` for `drivespaces/…` in a shell call | the cwd is `work/<conversation>/`: `cd /workspace` or the `/workspace/…` path the hint names |
| the runner image of a release is missing on the registry | 0.4.0 built none (expired snapshot release files); 0.4.1 is the same code with an image |
| file changes of a shell call missing in the trace | `AI.fileChanges` `enabled`, the limits (texts only, size per side, files and time per call): past a limit the change keeps path, sizes and sha256 without texts |

# Changelog

## Unreleased

- **Contract 0.7 (breaking for mixed versions):** `SandboxRunnerContract::CONTRACT_VERSION` and
  `MINIMUM_CONTRACT_VERSION` are 0.7.0; the runner built without the release flag reports `0.7.0-dev` (`runner/version.go`,
  `runner/Dockerfile`). `check-runner` refuses a 0.6.x runner beside this package and a 0.7 runner beside 0.6.x: deploy
  the runner of 0.7 first, then the PHP release.
- **Transport `service` (PHP client):** the runners can be reached through the sandbox service API v1 beside the pods
  directly. Port `SandboxRunnerTransport` with `SandboxDirectRunnerTransportService` (the transport of 0.6, unchanged in
  behaviour) and `SandboxServiceRunnerTransportService` (API key for the control plane, `url` + token per sandbox for
  the data plane, `extraHeaders`, `waitSeconds`); setting `AI.Sandbox.runner.transport` (`direct` default) and
  `AI.Sandbox.runner.service.*` with env overrides. Commands are started and their events followed with a cursor
  (heartbeats, `gap`, cut connections, drive `request` → the drive store's answers → `continue`), optional output
  listener. Retries: token refresh once on `TOKEN_EXPIRED` or `TOKEN_INVALID`, `429 RATE_LIMITED` waited for (at most
  60 s per call), `SANDBOX_GONE` / `SANDBOX_NOT_FOUND` → create and restore, `CAPACITY_EXHAUSTED` /
  `TENANT_QUOTA_EXCEEDED` → own idle sandboxes released once, unreachable → once, the restore of a fresh pod with
  pauses; create, the exec start (random `clientExecId` per start) and `continue` over the outage window (more than 5
  failures in a row AND at least 60 s). "Not sent" is only the own connection that never opened and the edge's
  `503 UNAVAILABLE`; `502 UPSTREAM_UNCLEAR` may have run. Redirects are never followed. A live sandbox of the key
  (`created: false`) or a restore answered `ALREADY_RESTORED` is never released for an own failure
  (`SandboxRunnerClaim::$isSelfCreated` false): its `restoreState` decides (`done` → attached,
  `SandboxRunnerClaim::$isAttached`; `running` → waited for 1 s / at most 60 s, then `409 NOT_RESTORED`; `none` →
  restored here); an unclear restore reads `restoreState` instead of releasing. New port method
  `SandboxLiveWorkspaceStore::attachLiveSession()` (a live store implementation adds it). `check-runner`, `sessions` and the administration use the control plane in `service` mode;
  the contract check there is the API version (`SandboxServiceContract`), not the runner's package minor.
- **Sandbox service (runner and broker):** the runner serves `RUNNER_API_MODE` `direct` (default, the 0.6 contract),
  `service` (token-checked sandbox routes, internal routes on 8081) or `both`; the broker (`broker/`, roles `api,edge`
  and `transfer`) is the service API v1 in front of it. Contract of 0.7 after the review: `restoreState`
  (`none`|`running`|`done`) in create and `GET /v1/sandboxes/{id}`; exec start and drive routes `409 NOT_RESTORED`
  before `done`; `clientExecId` on `POST …/execs` (a repeat answers `200` with the first start); a repeated `continue`
  answers `202` without effect; `503 UNAVAILABLE` only when nothing was sent, `502 UPSTREAM_UNCLEAR` when the outcome is
  open (the edge strips `Idempotency-Key` and repeats no call with a body); create `503 UNAVAILABLE` + `Retry-After`
  until the broker polled every runner once after its start. In mode `both` the direct routes never see a service
  sandbox, and a sandbox without `transfer` in its bind has none. Details: `runner/README.md` "Service mode",
  `broker/README.md`.
- **Deploy of the service (0.7 prerequisite): exactly one broker replica, strategy `Recreate`**
  (`deploy/k8s/broker`). `render-deploy` refuses `brokerReplicas` other than 1, requires `brokerDigest`
  (`sha256:<64 hex>`) and `transferClusterIP` in mode `both`/`service`, renders an empty caller list as `ingress: []`,
  writes `drive-ingress-from-transfer.example.yaml` (in no overlay) and prints the order: broker, runner overlay, drive
  ingress. Upgrade of a running service: runner → broker → PHP.
- **Broker image and service tests:** the release also publishes `ghcr.io/ddd-framework/ddd-agent-sandbox-broker:X.Y.Z`
  (`broker version` prints the release; hosts pin it by digest). Compose test of the service in `deploy/compose/`
  (`up.sh`, `down.sh`, test kit `fakedrive` / `sbxtool`) with the end-to-end run `runner/test/service-e2e.sh`; CI runs
  the broker and the test kit (`go vet`, `go test -race`) beside PHP, runner and web.
- **Breaking (PHP API):** every per-session method of `SandboxRunnerClientService` takes a `SandboxRunnerHandle`
  instead of `(runnerAddress, sessionId)`; `SandboxSession` / `SandboxRunnerClaim` carry it (`getRunnerHandle()`,
  `setRunnerHandle()`); a cached session of 0.6 reads as a `direct` handle. `continueExec()` takes the exec reference
  (`seq` or `execId`). Hosts that call only `SandboxWorkspacesService` and the stores are unaffected.

## 0.6.1

- **Runs beside ddd-agents 0.15 and ddd-clouddrive 0.11** (Composer: dev `^0.15.0` / `^0.11.0`, conflict outside
  `>=0.15.0 <0.16.0` and `>=0.11.0 <0.12.0`). No change of the runner protocol: runners 0.6.0 keep serving
  (`MINIMUM_CONTRACT_VERSION` stays 0.6.0; `CONTRACT_VERSION` is 0.6.1). A host moves the sandbox together with
  ddd-agents 0.15 and ddd-clouddrive 0.11 (their own upgrade steps: the agents DDL, the drive service 0.2.0).

## 0.6.0

- **Breaking: the drive store runs on ddd-clouddrive 0.10** (the client of the drive service
  mgamadeus/ddd-clouddrive-server; Composer `^0.10.0`, conflict outside it). What a host with the drive store does,
  in this order:
  1. **Deploy the runner image 0.6.0 before (or with) the PHP.** The runner contract minimum
     (`SandboxRunnerContract::MINIMUM_CONTRACT_VERSION`) is 0.6.0: an older runner sends restore reads without the
     working-copy token and gets 403 on every restore, and `app:agent-sandbox:check-runner` reports it as not serving.
  2. Point the transfer proxy at the drive service (below, "Transfer proxy") instead of the bucket host.
  3. Move to ddd-clouddrive 0.10 (its own upgrade steps: the drive service, the host's `DriveCallContextProvider`).

  What changes:
  - Every drive call inside `runAsOperator()` goes out as the operator's USER call context (built by the host's
    `DriveCallContextProvider`), also from a worker or console that switched the entity rights off; the store's own
    lookups (own drive by the space key `agentSpace:<id>`, scratch drive `evalScratch:<key>` by `findSpaceByKey()`, a
    space by id) run `runAsSystem('sandbox')`. The library seed runs SYSTEM `sandbox-library-seed` (the library by kind
    with `findSpacesByKind()`, a new one by `findOrCreateSpaceByKey()` with key and scope key `library`, the scope keys
    overridable in `buildLibraryScopeKeys()`), the migration SYSTEM `sandbox-migration`.
  - Saving: `stageChanges()` answers a `DriveStagedBlobUpload` per path; the runner PUTs the bytes to the service's
    staged-blob routes (whole, or parts with offset and length) with the working-copy token in `X-Drive-Token`, then
    PHP completes each blob with `DriveWorkingCopiesService::completeStagedBlob()` (with the part ETags when the runner
    reported all of them).
  - Restore URLs are the service's working-copy reads and carry the working-copy token in their fragment
    (`#driveToken=<token>`); stream mode reads a blob through the same grant (`readRestoreBlob()`), the migration sends
    bytes with `putStagedBlob()` (no object store in the package any more).
  - A pull waits for a version in its scan by its state (`findVersionStates()`), not by reading the blob;
    `isBlobScanStuck()` takes the blob's creation time.
  - Version text for call changes is read by ids (`readVersionContent()`).
- **A save never loses other paths to one failure:** staging runs in chunks of at most
  `DriveWorkingCopiesService::MAX_STAGED_CHANGES` (each chunk's answer carries its own tokens); a 409 of the service
  (target folder trashed or held by a transfer) fails only its path (a refused chunk is staged again path by path); a
  failed upload or completion fails only its blob. Staged blobs are tracked by blob id, so two paths with the same
  content both complete (the runner's outcomes are matched by position). The failed paths stay unsaved (not in the
  saved signatures) and the save still ends with one error that names them.
- **Refusals with their code:** a path the service refuses on staging or completion (409 `FOLDER_TRASHED`,
  `BLOB_PURGED`, `NODE_LOCKED_BY_TRANSFER`, a 400 or 404) is reported per path with the reason code
  (`describeDriveRefusal()`). Every runner upload carries the token of its own staged blob from the current staging
  answer, every restore URL the token of its own grant (the service binds a working-copy token to one blob).
- Staging returns a `SandboxDriveStagingResult` (staged uploads and the failure line of each refused path) instead of
  filling an out-parameter; `buildPartEtagList()` returns `ObjectStorageUploadedParts` for
  `DriveWorkingCopiesService::completeStagedBlob()` (typed parts instead of `partNumber`/`etag` arrays).
- **Runner (additive field):** a refused PUT reports the drive service's `reasonCode` (e.g. 409 `UPLOAD_COMPLETED` on a
  single PUT to a blob that is no longer uploading); PHP names it in the path's failure line (`describeUploadFailure()`).
- **Scratch lookup:** only `DriveServiceNotFoundException` means "no scratch drive"; any other failure is thrown.
- **Migration:** a failing workspace gets the state `failed: <reason>` and the run goes on;
  `app:agent-sandbox:migrate-to-drive` exits with failure when any workspace failed.
- `logError()` no longer falls back to `error_log()`.
- **Runner (protocol, deploy the runner image first):** the transfer client moves a `#driveToken=` fragment into
  `X-Drive-Token` (never sent as part of the URL) and reads a part's `etag` from the service's JSON answer when no
  `ETag` header comes back. Older runners send restore reads without the token (403).
- **Transfer proxy (operations):** forwards only to the drive service's `/drive-content/workingCopies/*` (no bucket
  host) and sets the host's service credential (`Authorization: Bearer`) in place of the stripped
  `X-Transfer-Token`.
- Tests: the suite runs inside a host's `vendor/` (host autoloader plus the test namespace, the host's `App\`
  overrides hidden), like ddd-clouddrive's. The bootstrap defines `APP_PREFIX` and `APP_ROOT_DIR` (as a front
  controller does) and drops the host's `CACHE_*` settings, so a run with a filled `$_ENV` no longer fails on
  `%APP_PREFIX%` (`tests/Config/TestBootstrapIsolationTest.php`).

## 0.5.1

- **Fix:** the runner contract check (`SandboxRunnerContract::isCompatibleContractVersion()`, `app:agent-sandbox:check-runner`)
  compared the runner's minor with `MINIMUM_CONTRACT_VERSION` (0.2.0) instead of `CONTRACT_VERSION`, so every runner
  from 0.3 on was reported as not serving the package (the runner itself worked). It now checks the major and, while
  0.x, the minor of `CONTRACT_VERSION`; `MINIMUM_CONTRACT_VERSION` is 0.5.0 (a test keeps it on the contract's minor).
  A runner below 0.5.0 (a 0.2.x runner was accepted before) is now reported as not serving: deploy the runner image
  of the package version.

## 0.5.0

- Works with mgamadeus/ddd-agents 0.14 and mgamadeus/ddd-clouddrive 0.9 (conflicts `<0.14.0 || >=0.15.0`, `<0.9.0 ||
  >=0.10.0`): a host on ddd-agents 0.13 stays on 0.4.x. No code change; runner contract 0.5.0.
- docs: runner images and tags, `drive pin` into mounted spaces, the path hint of a failed command, the file changes
  of a shell call and their building blocks, logo preparation; runner README names `SandboxAdministrationService`;
  `knowledge-check.json`, gate `check --since v0.2.13` green.

## 0.4.1

- Release of 0.4.0 as runner image as well: the tag v0.4.0 built no image (the release files of the pinned Debian
  snapshot had expired). `apt-get` reads the pinned snapshot without the Valid-Until check. Same code as 0.4.0.

## 0.4.0

Breaking: needs `mgamadeus/ddd-agents` 0.13 and `mgamadeus/ddd-clouddrive` 0.8.

- **Fix:** `drive pin <folder>` into a mounted space takes the folder's `spaceId` for every item (it read space 0 and
  was refused as not mounted).
- **A failed shell command names the /workspace form** of the relative paths it did not find below its cwd
  (`SandboxWorkspaceZones::buildCwdRelativePathHintLines()`).
- Skills: logo preparation in `Agent.Sandbox.Shell` (CairoSVG, Pillow, lxml), a pointer in `Agent.Sandbox.Documents`.

## 0.3.0

Breaking: needs `mgamadeus/ddd-agents` 0.12 and `mgamadeus/ddd-clouddrive` 0.7.

- **File changes of a shell call.** `SandboxCallChangesService` derives the drive changes of a call (created folders
  included, `SandboxDriveChanges`); `SandboxShellMCPPackage` hands them to ddd-agents as
  `AIConversationFileChangeDrafts`. `SandboxTraceStepEnricherService` adds them to the trace steps of the admin views
  and keeps the old tool names (readFile, writeFile, editFile) readable in stored traces.
- **Value objects in the drive store.** Known file texts, seen entries, version facts and committed files are value
  objects and sets (`SandboxKnownFileTexts`, `SandboxDriveSeenEntries`, `SandboxDriveVersionFacts`,
  `SandboxDriveCommittedFiles`); folder checks are small objects (`SandboxFolderKnownCheck`), not closures.
- **Skills.** `Agent.Sandbox.Shell` has the sub-skills Documents, Pptx and Excel.

### What an application changes

- `mgamadeus/ddd-agents` ^0.12.0 and `mgamadeus/ddd-clouddrive` ^0.7.0 (the 0.11 / 0.6 lines conflict).
- Tool renames from ddd-agents 0.12.0 (readFile → readWorkspaceFile, writeFile → writeWorkspaceFile, editFile →
  editWorkspaceFile, searchFiles → searchWorkspaceFiles) in eval fixtures and host texts.

## 0.2.14

- Beside `mgamadeus/ddd-agents` 0.11 and `mgamadeus/ddd-clouddrive` 0.6: constraints add `^0.11.0` / `^0.6.0`
  (conflicts from 0.12.0 / 0.7.0). The suite passes against both; contract 0.2.14.
- The workspace status lines leave out the mounts of external drives (ddd-clouddrive with AgentConnections of
  ddd-agents): the drive tools reach them, the workspace mirrors none of them (`isExternalDriveMount()`). The drive claim
  mounts only library spaces, so it sends no external mount.

## 0.2.13

- Beside `mgamadeus/ddd-agents` 0.10: constraint adds `^0.10.0` (conflict below 0.3.2 and from 0.11.0). The suite
  passes against ddd-agents 0.10.0. Nothing else changes; contract 0.2.13.

## 0.2.12

- Beside `mgamadeus/ddd-agents` 0.9: constraint `^0.3.2 || ^0.4.0 || ^0.5.0 || ^0.6.0 || ^0.7.0 || ^0.8.0 || ^0.9.0`
  (conflict below 0.3.2 and from 0.10.0). The suite passes against ddd-agents 0.9.0. Nothing else changes; contract
  0.2.12.

## 0.2.11

- Beside `mgamadeus/ddd-agents` 0.8: constraint `^0.3.2 || ^0.4.0 || ^0.5.0 || ^0.6.0 || ^0.7.0 || ^0.8.0` (conflict
  below 0.3.2 and from 0.9.0). The suite passes against ddd-agents 0.8.0 and ddd-clouddrive 0.5.4. Nothing else
  changes; contract 0.2.11.

## 0.2.10

- Beside `mgamadeus/ddd-agents` 0.7 and `mgamadeus/ddd-clouddrive` 0.5: constraints `^0.3.2 || ^0.4.0 || ^0.5.0 || ^0.6.0 || ^0.7.0`
  (conflict below 0.3.2 and from 0.8.0) and `^0.3.1 || ^0.4.0 || ^0.5.0` (conflict below 0.3.1 and from 0.6.0). The
  suite passes against ddd-agents 0.7.3 and ddd-clouddrive 0.5.0. Nothing else changes; contract 0.2.10.

## 0.2.9

- Beside `mgamadeus/ddd-agents` 0.6: constraints `^0.3.2 || ^0.4.0 || ^0.5.0 || ^0.6.0` (conflict below 0.3.2 and from
  0.7.0). The suite passes against ddd-agents 0.6.0. Nothing else changes; contract 0.2.9.

## 0.2.8

- Beside `mgamadeus/ddd-agents` 0.5: constraints `^0.3.2 || ^0.4.0 || ^0.5.0` (conflict below 0.3.2 and from 0.6.0).
  The suite passes against ddd-agents 0.5.0.
- With ddd-agents 0.5.0 or later, `app:agent:check-installation` requires the table `SandboxActionLogEntries` only
  while the sandbox is switched on (`AI.Sandbox.runner.enabled`, or AGENT_SANDBOX_ENABLED):
  `SandboxFeatureTableConditionProviderService` (namespace `Services\Sandboxes\Installation`, registered only beside
  ddd-agents' `AgentFeatureTableConditionProvider`). Before, a host with the sandbox off got it as a BLOCKING missing
  table. ddd-agents 0.5.0 has its own host steps (its CHANGELOG).
- Contract 0.2.8, runner unchanged (0.2.0 compatible); web unchanged apart from the version.

## 0.2.7

- Beside `mgamadeus/ddd-agents` 0.4: constraints `^0.3.2 || ^0.4.0` (conflict below 0.3.2 and from 0.5.0). The suite
  passes against ddd-agents 0.4.0. Nothing changes for a host; ddd-agents 0.4.0 has its own host steps (its CHANGELOG).
- PHP, web and runner unchanged. Contract 0.2.7, runner unchanged (0.2.0 compatible).

## 0.2.6

- Web (`@mgamadeus/ddd-agent-sandbox`): the files tab draws source files and Markdown like the file blocks of
  `@mgamadeus/ddd-admin-ui` do. `SandboxDetailScreen` and `SandboxFilePreview` take the two further loaders of the
  host beside `loadPdfJs` and pass them to the preview: `loadCodeHighlighter` (a source file in colour, its tokens as
  text nodes) and `renderMarkdown` (a Markdown file as markup, with the switch to its source). Both are optional:
  without the highlighter a source file shows plain, without the renderer a Markdown file shows its source. The
  server still sends every text as `text/plain`; the file's name decides the view (`sandboxTextViewOf`, exported:
  `.md` / `.markdown` → Markdown, an extension the blocks know a language for → source, everything else plain text
  as before). No new text key: the blocks' own keys (`Preview`, `Source`, "View of the Markdown file") come with the
  admin-ui manifest.
- **A workspace file is untrusted text.** The package still renders no file content as HTML; a host that passes
  `renderMarkdown` passes the untrusted pipeline (`source => <MarkdownPreview source={source} untrusted />` of
  `@mgamadeus/ddd-admin-ui/markdown`: raw HTML stays text, no picture is loaded, web and mail links only).
- **Peer:** `@mgamadeus/ddd-admin-ui` ≥ 0.8.0 (was ≥ 0.6.0): `CodePreview`, `MarkdownFilePreview` and the loader types
  exist from 0.8.0. A host below 0.8.0 stays on 0.2.5.
- PHP and runner unchanged. Contract 0.2.6, runner unchanged (0.2.0 compatible). The web package is built and tested
  against `@mgamadeus/ddd-admin-ui` 0.8.1 (lockfile); the peer floor stays 0.8.0.

## 0.2.5

- Beside ddd-clouddrive 0.4: the Composer constraints admit `^0.3.1 || ^0.4.0` (conflict below 0.3.1 and from 0.5.0).
  The drive store uses no API that changed in clouddrive 0.4 (its suite passes against 0.4.0). Note for hosts on the
  drive store: in clouddrive 0.4 the agent's direct `saveDriveFile` refuses a copy made from an older version of the
  target instead of overwriting it (clouddrive's CHANGELOG). Contract 0.2.5,
  runner unchanged (0.2.0 compatible).

## 0.2.4

- `app:agent-sandbox:seed` on a host without the sandbox: the drive library space is seeded independently of the
  workspace store; while the sandbox is disabled or the workspaces' object store is not configured, the preload
  workspace is skipped with a note (what is skipped, why, what to set) and the command exits 0
  (`SandboxWorkspacesService::findPreloadWorkspaceSeedSkipNote()`, `SandboxManifestWorkspaceStoreService::isObjectStorageConfigured()`).
  An error of a configured store still exits 1. Contract 0.2.4, runner unchanged (0.2.0 compatible); still beside
  ddd-clouddrive ^0.3.1.

## 0.2.3

- Beside ddd-clouddrive 0.3 (every byte between a browser and the store goes through the backend): requires
  ddd-clouddrive ^0.3.1 (conflict below 0.3.1). The drive store's presigned requests are server side (runner →
  store: `stageChanges()` reservations, `createWorkspaceRestoreGrant()`) and unchanged in clouddrive 0.3; the runner
  protocol is unchanged (contract 0.2.3, runner 0.2.0 compatible; the release builds the runner image 0.2.3 from the
  same runner code, a host that pins 0.2.2 keeps working).

## 0.2.2

- Server messages for a host's text export: `i18n/server-messages.json` lists the 22 messages the sandbox endpoints
  answer with, with hints (built and checked by `ddd-server-messages` of mgamadeus/ddd 3.42; CI runs `build --check`).
  A host merges it with `ddd-server-messages collect` and must not prune these keys. Requires mgamadeus/ddd ^3.42.0;
  contract 0.2.2, runner 0.2.0 compatible.

## 0.2.1

- `Agent.Sandbox.Documents` declares `turnMinimumSteps: 30` (ddd-agents 0.3.2): while it is loaded, a turn has at
  least 30 steps (under the planned-turn ceiling and its default cost cap), so building a deck or report, rendering,
  checking and handing it over fits one reply instead of stopping before the hand-over.
- `Agent.Sandbox.Documents`: show the files early. When a tool that shows files to the user is loaded, the agent shows
  them right after the first build, before the check; a fix rebuilds the same paths.
- Requires ddd-agents 0.3.2 beside this package (`conflict` `<0.3.2`): older versions do not know the skill key and
  their skill-file lint reports it.
- Contract 0.2.1; the runner is unchanged and runner 0.2.0 stays compatible (same minor). New images `0.2.1` are built
  with the tag; deploying them is optional.

## 0.2.0

- **Drive store** (beside `mgamadeus/ddd-agents` 0.3.x and `mgamadeus/ddd-clouddrive` 0.2.x;
  `AI.Sandbox.workspaces.store` = `drive`): `SandboxDriveWorkspaceStoreService`. The workspace of an agent space is the
  working copy of its own drive: claim with the base map and the mounts (library below `drivespaces/library/`,
  `$SANDBOX_PRELOAD` there, its `start.sh` once per session), save after a call through the runner's presigned
  uploads, commit at the turn end, at release and on `drive commit`, pull at the first call of a turn and on
  ddd-clouddrive's pull mark, the in-session `drive` CLI answered by PHP. Every other key stays in the manifest store.
  Config `config/app/AI/Sandbox/drive.php`; working-copy listener `SandboxDriveWorkingCopyListener`.
- **Port** `SandboxLiveWorkspaceStore` (extends `SandboxWorkspaceStore`): a store that works with the live session;
  `SandboxWorkspacesService` hands claim, record, save, the CLI pause, release commit, reset, state note, current
  manifest and turn-end commit of its keys to it. `SandboxWorkspacesService::setCallContext()` (`SandboxCallContext`:
  turn, agent space, operator), `takePendingNotes()`, `buildCommandHintLines()`, `commitAtTurnEnd()`,
  `seedPreloadForLiveWorkspaces()`; `SandboxRunnerClientService::claimDriveSession()`, `callDrive()`, `continueExec()`.
- **Commands:** `app:agent-sandbox:migrate-to-drive` (manifest-store workspaces of agent spaces into their drives,
  idempotent, `--dryRun`); `app:agent-sandbox:seed` also seeds the library space with the drive store.
- **Admin:** the drive status of a workspace (`findDriveStatus`) and the offload's committed count come from the drive
  store.
- **Rights:** `SandboxAccountRights::USE_SANDBOX` (`useSandbox`) on the package `agent.sandbox.shell`
  (`#[MCPRequiresAccountRights]`) and in the skill `Agent.Sandbox.Shell` (`requiredAccountRights`).
- **Requires ddd-agents 0.3.x** (`conflict` `<0.3.0 || >=0.4.0`); the conversations of a workspace come from
  `AIConversationsService::findNewestRootConversationsOfAgentSpaceId()`.
- Runner unchanged; contract and images `0.2.0` (a 0.x minor needs the same runner minor: deploy the 0.2.0 images).

What a host does: update ddd-agents to 0.3.x with this release; grant `useSandbox` (`AI.accountRights`, by default
the superadmins); deploy the runner images 0.2.0. For the drive store: ddd-clouddrive 0.2.x, the transfer proxy,
`store` = `drive`, `app:agent-sandbox:migrate-to-drive --dryRun`, then without `--dryRun`, then `app:agent-sandbox:seed`.

## 0.1.0

First release.

- **Runner** (`runner/`): one sandbox session per pod (gVisor; session uid, rlimits, seccomp, memory cgroup, disk
  quota; persistent shells, background jobs, file and manifest routes, administration reads, drive protocol).
  `GET /healthz` adds `contractVersion` (the package version, compiled in), `toolkit`, `imageConfigHash`,
  `capabilities` (`drive`, `fuse`, `transferProxy`) and `limits`. Images `ghcr.io/ddd-framework/ddd-agent-sandbox-runner:0.1.0`
  (base) and `:0.1.0-full`; no project font or name in the image.
- **PHP core**: `SandboxRunnerClientService` (pools, health), `SandboxWorkspacesService` with explicit workspace keys
  (claim and restore, write-behind save with a detached flush, restart after a lost session, idle release, capacity:
  release idle once, then refuse; expiry of scratch, preload restored read-only below `$SANDBOX_PRELOAD` with
  `start.sh`), the port `SandboxWorkspaceStore` with the manifest store (`sandbox-workspaces`), `SandboxSessionRulesService`
  (pool, timeout caps, background jobs, network: off or an allow-list through the egress proxy), image configuration
  (`image.yaml`, exact pins, hash), Kustomize overlay rendering.
- **Commands**: `app:agent-sandbox:check-runner` (`--isolation`), `:sessions` (`--sweep`, `--expire`, `--offload`,
  `--flush`, `--bench`), `:seed`, `:render-deploy`, `:build-image`.
- **Administration**: `SandboxesControllerTrait` (list, details, files with safe previews, processes, commands,
  events, conversations, audit, actions start / offload / kill job / end / reset), audit table
  `SandboxActionLogEntries`, port `SandboxWorkspaceActivity`; npm `@mgamadeus/ddd-agent-sandbox` with `./screen`.
- **Agent part** (beside ddd-agents ≥ 0.1.44): MCP package `agent.sandbox.shell` (shell, readFile, writeFile, editFile,
  searchFiles, viewWorkspaceImages), skills `Agent.Sandbox.Shell`, `Agent.Sandbox.Documents`, `.Pptx`, `.Pdf`,
  `.Excel`, workspace keys of a call, settled-turn flush, state note, eval participant, workspace activity.

What a host does: README › Installation.

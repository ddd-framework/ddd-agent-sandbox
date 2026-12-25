# Changelog

## 3.8.0 (2026-12-25)

- **feat: `nodeProjects` in `image.yaml`.** A project folder's locked dependencies (`package.json` with `pnpm-lock.yaml`
  or `package-lock.json`) are installed into a folder `/opt/<name>` of the project's image
  (`SandboxImageNodeProject`, `SandboxImageNodeProjects`, `SandboxImageConfig::$nodeProjects`), so a session without network can type-check and test
  the project's own sources. The lockfile counts for the image's hash; install scripts do not run; a `.npmrc` is never copied.
- **fix: `npm` in `image.yaml` no longer calls npm in the runner image**, which has the node binary only. Node packages are
  installed in a stage of their own (`SandboxImageConfigService::NODE_BUILD_IMAGE`) below
  `SandboxImageConfigService::NPM_PACKAGES_DIRECTORY` and copied; their programs are linked into `/usr/local/bin`, their
  libraries are found by `require()` (`NODE_PATH`). Install scripts of these packages no longer run.

## 3.7.0 (2026-12-21)

- **feat: the file tools name the conversation folder without its id.** The real folder (`work/conversation-<id>/`)
  reached the model only with the workspace state, after its first workspace call; a model that wrote first guessed
  the id from another id of its context and made a stray folder. `readWorkspaceFile`, `writeWorkspaceFile` and
  `editWorkspaceFile` now take `work/conversation/<name>` (`SandboxShellMCPPackage::CONVERSATION_FOLDER_ALIAS`) and
  resolve it to the conversation's folder (`SandboxShellMCPPackage::resolveConversationFolderAlias()`; for a shell
  that starts in /workspace, to /workspace); the answer names the real path. `Agent.Sandbox.Shell` teaches the alias.
  One rule decides whether a conversation has its own folder: `SandboxWorkspacesService::hasWorkDirectoryOfConversation()`.
  The alias alone (no file name) is refused; the resolved path is checked like any other path. `viewWorkspaceImages`,
  `searchWorkspaceFiles` and the shell do not take the alias: the tool help of the file tools, the `path` documentation
  of their request DTOs and `Agent.Sandbox.Documents`, `Agent.Sandbox.Pdf`, `Agent.Sandbox.Pptx` say which name goes
  where. A real folder named `work/conversation/` in a workspace is reached through the shell only. A host that
  overrides one of these skills compares its copy. Host: nothing else to change.

## 3.6.4 (2026-12-21)

- **fix: the workspace skills name the conversation folder, not a bare `work/`.** `Agent.Sandbox.Shell` said
  "your `work/<conversation>/`" and elsewhere "stay in `work/`"; a model wrote `work/a.py` and looked for it in the
  shell's start folder. The skill now has a "Paths" rule after "Write": the file tools take paths relative to
  /workspace (or `/workspace/<path>`), not to the shell's start folder, with the example
  `work/conversation-<id>/build.py`, and a script names files outside that folder absolutely; every bare `work/` in
  `Agent.Sandbox.Shell`, `Agent.Sandbox.Documents`, `Agent.Sandbox.Pdf` and `Agent.Sandbox.Pptx` now names the
  conversation folder, and the commands that depended on the start folder hold from it: the check of `Documents`
  writes a pptx's PDF twin next to it in `out/` and an xlsx's check PDF into the conversation folder (was
  `--outdir work`), `Pdf` compiles from the conversation folder (`typst compile --root /workspace report.typ
  /workspace/out/reports/<name>.pdf`, no `cd /workspace` that would stay for the next calls) and says how a `.typ`
  names a kit file (`/.preload/…` from the root), `Pptx` saves to `/workspace/out/…` (was `prs.save("out/…")`). The
  workspace state names the folder for the file tools too ("a file of this folder: work/conversation-<id>/<name>"),
  and for a conversation key no work folder is made for it says "Your shell starts in /workspace" (it named a
  `work/<key>/` folder the shell never used). A host that overrides one of these skills compares its copy. Host:
  nothing else to change.
- **fix: the write and edit tools name the file by its absolute path.** `writeWorkspaceFile` answered `wrote
  work/a.py` while the shell starts in `work/<conversation>/`; a model read the path against that folder and ran
  `python3 /workspace/work/<conversation>/a.py`, which failed. The answers now read `wrote /workspace/work/a.py` and
  `edited /workspace/…` (`SandboxShellMCPPackage::buildAbsoluteWorkspacePath()`), and a file written below `work/` but
  outside the shell's folder gets the line `the shell starts in /workspace/work/<conversation>/, not here: name this
  file in the shell as /workspace/work/a.py` (`SandboxShellMCPPackage::buildShellFolderHint()`; not for a shell that starts in
  `/workspace`, a call without a conversation). Host: nothing to change.

## 3.6.3 (2026-12-17)

- **fix: `check-runner --isolation` works on a host without a manifest store.** The probe claimed its throwaway
  session through the workspace store; on a host whose workspaces live in the drive, the probe key is no drive
  workspace, so the claim fell through to the manifest store and failed with "The object store "sandbox-workspaces" of
  the sandbox workspaces is not configured", and the check then printed "does not fit this package or project" with
  exit 1 although service and pool were fine. The probe now claims an empty session without the workspace store
  (`SandboxWorkspacesService::claimThrowawaySession()`, `runCommandInThrowawaySession()`,
  `releaseThrowawaySession()`): no restore, no preload, no save, the session is released afterwards. "does not fit"
  is printed only for a contract, API, image or capability problem of a pod; a session that reaches the network says
  so ("the network isolation does not hold as configured", exit 1); a probe that cannot run (no free slot, no answer)
  is `isolation: UNAVAILABLE, the probe session could not run: <reason>` without exit 1 (JSON
  `isolationUnavailableReason`). Host: nothing to change.

## 3.6.2 (2026-12-16)

- **fix: the "drive commit … did not confirm it" server message fits a translation key.** It was 266 characters long
  and held `<path>`, so a host could not store it as an app translation key (the key column holds 255; markup is
  stripped on import). It now reads "… It may still list the changes as uncommitted and the CLI may say nothing
  changed; check `drive status` and `drive diff PATH` before you commit them again." (244 characters, same meaning).
  A host that translated the old key translates the new one. A test keeps every server message of the module at 255
  characters or less and free of markup; `ddd-server-messages build --check` of mgamadeus/ddd 4.7.2 refuses the old
  text as well, so the module's CI stays green on that Core version only with this fix.

## 3.6.1 (2026-12-16)

- **fix: works beside ddd-agents 3.x.** The Composer `conflict` on `mgamadeus/ddd-agents` is now `<1.0.0 || >=4.0.0`
  (was `>=3.0.0`); `require-dev` and `suggest` name `^3.0` too. ddd-agents 3.0.0 removes the optimisation goals; the
  sandbox used none of what it removes, its suite passes against it. Host: nothing to change; update ddd-agents and
  the sandbox in one step.
- **docs: the PDF skill asks the advisor only when unsure.** `Agent.Sandbox.Pdf` no longer sends the final look of a
  run on a cheap model to `consultAdvisor` by routine: the model checks the result itself and asks the advisor (rendered
  pages in `files`) when it is unsure the result is right, as the skill Agent.Advisor of ddd-agents 3.0.0 says. A host
  override of the skill copies the new sentence.
- **docs: "file widget" instead of "file card" in the skill `Agent.Sandbox.Documents`.** The tool that shows files to
  the user is named a file widget, as in the agents package's tools and skills; the rule (show early, never show the
  check renders) is unchanged.

## 3.6.0

- **fix: a workspace call that times out keeps its claim facts.** `sandbox.claimedSession`, `sandbox.restartedSession`
  and `sandbox.claimMs` are now reported right after a claim and right after a restart on a new session, not only at
  the call's end: the workspace service tells the call's listener (`SandboxCallSessionFactsListener`, set per call
  with `SandboxWorkspacesService::setCallSessionFactsListener()`; `SandboxShellMCPPackage` is it for its calls). Every
  report carries the facts of the whole call and replaces the one before, so a claim reported at once and again at
  the end counts once.
- **fix: the early session report never reaches a finished call, and a picture view counts only its own claim.**
  Every workspace tool now starts its session metrics with empty facts and ends them in a `finally`
  (`SandboxShellMCPPackage::endSessionMetricsOfCall()`): a tool that throws lets go of its call, so a later claim of
  another claimer in the process (the settled-turn flush, a picture reader, a job provider, the eval participant) no
  longer reports onto the finished call; `viewWorkspaceImages` no longer adds the previous call's claim milliseconds to
  its own (the turn sum counted that claim twice) and stores its facts like the other tools.

### Host / operator

- **Keeping the facts of a call that throws or times out needs a ddd-agents release after 2.22.0** (the one whose
  execution stores a call's reported metrics in its clean-up, `ToolCall::applyReportedMetrics()`). With ddd-agents
  2.22.0 the facts are stored as in 3.5.0, for a call that finishes; with an older ddd-agents nothing is stored. No
  range change: the package still allows `^1.0 || ^2.0`.
- Nothing else to do: PHP only, no runner, broker or image change, no setting, no schema step. No public or protected
  signature changed (new: the interface `SandboxCallSessionFactsListener`, the public
  `SandboxWorkspacesService::setCallSessionFactsListener()` and `SandboxShellMCPPackage::noteSessionFactsOfCall()`, the
  protected `SandboxWorkspacesService::announceSessionFactsOfCall()`, `SandboxWorkspacesService::$callSessionFactsListener`
  and `SandboxShellMCPPackage::beginSessionMetricsOfCall()` / `SandboxShellMCPPackage::endSessionMetricsOfCall()`). A host subclass of `SandboxShellMCPPackage` that declares
  its own `noteSessionFactsOfCall()` with another signature no longer compiles.

## 3.5.0

- **feat: every workspace call stores whether it claimed or restarted a sandbox session and how long the claim took.**
  Beside a ddd-agents with call metrics (`AgentToolCallProvenance::reportMetric()`), shell and the file tools store
  `sandbox.claimedSession` and `sandbox.restartedSession` (0 / 1) and `sandbox.claimMs` on the tool row
  (`SandboxShellMCPPackage::reportSessionMetricsOfCall()`); the `turnEnd` event sums them per turn and
  `app:agent:inspect <id> --tool-metrics` prints them, so a finished run answers how often its turns claimed or
  restarted a session and what it cost, without the INFO timing lines. With an older ddd-agents nothing changes.
- **fix: a shell that claimed its session answers `claimedSession: true`.** A shell reserves its place (which claims
  the session), then runs on it; the second lookup cleared the claim flag, so the answer said `false` and `claimMs` 0.
  The answer now reads the facts of the whole call (`SandboxWorkspacesService::$callClaimedSession`,
  `SandboxWorkspacesService::$callClaimMilliseconds`, reset by `startCallTimings()`).

### Host / operator

- **The metrics are stored only beside ddd-agents ≥ 2.22.0** (the first version with
  `AgentToolCallProvenance::reportMetric()` and the tool row's metrics); with an older ddd-agents the sandbox checks
  for the method and reports nothing, the calls work as before. No range change: the package still allows
  `^1.0 || ^2.0`.
- Nothing else to do: PHP only, no runner, broker or image change, no setting, no schema step in this package. No
  public or protected signature changed (new: the public constants `SandboxShellMCPPackage::METRIC_*`, the public
  static `SandboxShellMCPPackage::reportSessionMetricsOfCall()`, the public properties
  `SandboxWorkspacesService::$callClaimedSession` / `$callClaimMilliseconds`, the protected
  `SandboxWorkspacesService::noteClaimOfCall()` and `SandboxShellMCPPackage::$metricsProvenanceOfCall`). The answer
  fields `claimedSession` / `claimMs` keep their names; a shell that claimed now says `true` and the claim's time.

## 3.4.4

- **fix: a sub-agent's shell calls no longer pull the drive at every switch.** The parent and its sub-agents share the
  root's conversation key, each with its own turn key, and the session state remembered only the last pulled turn per
  conversation key: when the parent's and a sub-agent's calls took turns at the workspace (an inline turn runs its
  sub-agents in the same process), every switch pulled again (one working-copy read and one change feed read per
  drive and mount). The state now remembers the last `SandboxDriveSessionState::MAX_PULLED_TURN_MARKS` (32) pulled
  turns (`pulledTurnMarks`, `hasPulledTurn()`, `notePulledTurn()`); a state written by an older process keeps its
  last turn. The pull-mark consume of every call no longer reads the working copy first (one drive call less per
  call). Count test: `SandboxDriveSubAgentTurnPullCountTest`.

### Host / operator

- Nothing to do: PHP only, no runner, broker or image change, no setting, no schema step; no public or protected
  signature changed (new public members on `SandboxDriveSessionState`, new protected
  `SandboxDriveWorkspaceStoreService::buildWorkingCopyReference()`).

## 3.4.3

- **feat(skills): figures from data come from a script.** The skill `Agent.Sandbox.Shell` gains a rule above the CSV
  line: a sum, a count, a mean, and which rows a rule keeps or drops (a limit, a time window, a cap, a merge of two
  rows) come from a script, also for a dozen rows; the script prints every row with its verdict and reason and the
  totals, and the answer reports what it printed. On a rules-over-rows evaluation a model that added the rows up by
  reading got the totals wrong; with the rule every model computed by script and almost every run passed, at about one
  extra model call per run (`config/app/AI/Skills/Agent/Sandbox/Shell.md`).

### Host / operator

- **Host override of the skill:** a host that overrides the skill file `Agent.Sandbox.Shell` (its own
  `config/app/AI/Skills/Agent/Sandbox/Shell.md` replaces the package's file) does not get the rule automatically: copy
  the new bullet into the host's file. No setting, no schema step, no image.
- **No public or protected signature changed** since 3.4.2: only the skill text; the PHP package, the runner and the
  broker images are unchanged.

## 3.4.2

- **fix: drive transfers are background calls.** The broker's transfer role forwarded a runner's drive transfers
  (saves and restores of a sandbox's files) without `X-Drive-Call-Class`, so the drive service took them as
  interactive: they used the interactive slots and request budget a person's calls need. The broker now sets
  `X-Drive-Call-Class: background` on every transfer that names no class, and keeps a class the caller sends
  (`broker/transfer.go`).

### Host / operator

- **Broker image:** the change is in the broker (`broker/transfer.go`); roll out the broker image of this release on
  the transfer deployment (`deploy/k8s/broker`, `deployment-transfer.yaml`). The runner image and the PHP package
  need nothing; no setting, no schema step.
- **Takes effect with ddd-clouddrive-server 3.7.0:** a drive server 3.7.0 counts transfers against the tenant's
  `limits.backgroundRequestsPerMinute` (unset: a counter of its own of `requestsPerMinute`) instead of the interactive
  `requestsPerMinute`. A server from 3.3.0 up to 3.6.0 already puts them on its background slots but still counts them
  against `requestsPerMinute`; older servers ignore the header. Either rollout order works.
- **A class the runner names is kept:** the broker sets `background` only when the transfer carries no class (or an
  empty one). A transfer path lies below `/drive-content/workingCopies/`, where the drive treats `preview` as
  interactive, so no class reaches the drive's preview lane or budget; the credential, path and host checks of the
  transfer role are unchanged.

## 3.4.1

- **fix: workspace pictures are read without the shared files shell.** `viewWorkspaceImages` and the workspace picture
  reader of `consultAdvisor` (`SandboxWorkspacePictureReaderService`) checked a picture's size with a `stat` in the
  file tools' shell; a `shell` or picture call of the same step holding that shell made the runner answer
  `SHELL_BUSY` (409), which ended as an internal error. The size now comes from the folder's listing
  (`SandboxWorkspacesService::findListedWorkspaceFileSize()`, the runner's `GET …/files?path=`, no shell), the bytes from
  the direct read; the 10 MB cap still refuses a picture before its bytes are read. A file the listing cannot tell
  about (a folder of more than 2,000 entries, a runner without the listing route) is measured by a `stat` in the files
  shell first, with the busy retry below (`SandboxWorkspacesService::findWorkspaceFileSizeBeforeRead()`): no file is
  read without its size known.
- **fix: a file tool waits for its busy shell.** `readWorkspaceFile` and `searchWorkspaceFiles` still need the files
  shell: on `SHELL_BUSY` the command is tried again (`SandboxWorkspacesService::FILES_SHELL_BUSY_ATTEMPTS`, 0.5 s
  apart); still busy, the call is refused temporarily (`SandboxWorkspacesService::FILES_SHELL_BUSY_REFUSAL`: "call
  the tool again"), never an internal error.

### Host / operator

- Nothing to do: no setting, no schema step, no runner image rebuild (the listing route exists in the runner already).

## 3.4.0

### Host / operator

- **No breaking change; no new setting, right, console option, env variable, schema step, route or floor.**
  `SandboxRunnerContract::MINIMUM_CONTRACT_VERSION` is unchanged.
- **The runner image needs no rebuild.** Only PHP and the agent skill texts (`config/app/AI/Skills/Agent/Sandbox/*.md`,
  read on the PHP side) changed; nothing below `runner/`, `broker/` or `deploy/` did. `composer update
  mgamadeus/ddd-agent-sandbox` is the whole rollout; the image of 3.3.0 stays.
- **The workspace picture reader works only beside mgamadeus/ddd-agents 2.14.0 or later** (the release that adds
  `AgentWorkspacePictureReader`). With an older ddd-agents the reader is no service and its file is never loaded, and
  `consultAdvisor` reads drive files as before; nothing to configure either way. The reader reads the live workspace
  through the runner: with the sandbox off it answers nothing, and ddd-agents answers "not found" for a path the drive
  does not hold.
- A host that overrides the agent skill texts (`config/app/AI/Skills/Agent/Sandbox/*.md` of its own) takes over the
  changed paragraphs of Documents and Shell itself.

- feat(agents): **`consultAdvisor` of ddd-agents reads check renders of the workspace**
  (`SandboxWorkspacePictureReaderService`, the reader of ddd-agents' `AgentWorkspacePictureReader`, ddd-agents 2.14.0 on; registered only
  beside a ddd-agents that has the contract, `AgentSandboxModule::WORKSPACE_PICTURE_READER_CLASS`): `work/…`,
  `/workspace/…` and `drive/work/…` paths are read like `viewWorkspaceImages` reads them.
- docs(documents): **pictures the order asks for are generated** (`generateImageSet`, skill Agent.ImageGeneration),
  never shapes drawn in the script; the check counts drawn shapes instead of them as not done. Check renders stay in
  `work/` and are looked at, never shown as file cards, and a shown file is never deleted afterwards. The build script
  downscales the pictures itself (no step of its own).
- docs(shell): `drive get` runs in the same shell call as the program that reads the files
  (`drive get <folder> && <build>`), not as a step of its own.

## 3.3.0

### Host / operator

- **No breaking change; no new setting, right, console option, env variable, schema step or floor.**
  `SandboxRunnerContract::MINIMUM_CONTRACT_VERSION` stays 0.8.0: a runner of 3.2.x keeps working with the PHP side of
  this release and the other way round.
- **The runner image MUST be rebuilt and rolled out with this release** (`deploy/k8s/base` `newTag`, and every
  project image rebuilt with `build-image` FROM the new tag). Without it a pinned file of a streamed mount stays a FUSE
  file that gVisor cannot `mmap`: pinned mount fonts stay unusable for `typst --font-path` (and sqlite, numpy memmap),
  `drive pin` / `drive get` print no list of real copies, while the new Agent.Sandbox.Shell / .Pdf texts already tell
  the agent to pin such a folder.
- **Rollout order:** (1) the PHP side (`composer update mgamadeus/ddd-agent-sandbox`) — the agent skill texts and the
  `locked:` line take effect at once; (2) right after it, the runner image of this release. No contract change either
  way. The copies below `.drive-pinned/` count in the mirror budget beside their cache blob: a pinned mount folder
  takes its size twice (setting `AI.Sandbox.drive.mirrorBudgetBytes`, 1.5 GiB: raise it only if pinned mount folders are large).
- **`locked:` lines of `drive commit`** need the ddd-clouddrive release after 2.3.0 (its commit result carries
  `lockedLines`) and a drive service with the scan limit (ddd-clouddrive-server 3.5+); with an older one the save line
  is unchanged.
- **`consultAdvisor` needs mgamadeus/ddd-agents 2.12+** (skill Agent.Advisor, offered when an advisor model is
  configured: `AI.advisor.modelName` or the STRONG tier of `AI.delegation.modelTiers`). `Agent.Sandbox.Pdf` names it
  for the final look "when it is offered"; without it (older ddd-agents, no advisor model) the skill falls back to
  the check it always had: looking at every rendered page before saying done.
- A host that overrides the agent skill texts (`config/app/AI/Skills/Agent/Sandbox/*.md` of its own) takes over the
  new paragraphs of Documents, Pdf and Shell itself.

- fix(runner): **a pinned file of a streamed mount is a real, memory-mappable file.** Under gVisor a FUSE file cannot
  be `mmap`ed (`ENOSYS`), so typst (`--font-path drivespaces/library/…/fonts`) skipped pinned fonts as "unknown font
  family" while `cat` and `cp` read them. The runner now keeps a runner-owned 0444 copy of each local file below a
  pinned mount folder in `.drive-pinned/<mount>/<path>` (never synced, not in the manifest, removed at the unpin)
  and the placeholder FUSE shows that file as a symlink to its copy. Unpinned mount files are unchanged.
- feat(runner): **`drive pin` and `drive get` say where a mappable copy is.** On a streamed mount they list the real
  copies (`real copies (…): drivespaces/<mount>/<path> -> .drive-pinned/<mount>/<path>`) and the fetched files that
  stay FUSE files, which programs that map files (fonts, sqlite, numpy memmap) cannot use (`streamed (readable, but
  not memory-mappable …)`). The copies count in the mirror budget. Test: a pinned font folder of a streamed mount,
  fetched through the host's restore URLs, is `mmap`ed on its mount path (with a real FUSE mount when `/dev/fuse` is
  there).
- fix(runner): **the mirror budget sees the pinned copies of the same sync.** The copies are brought up to date
  before the budget is checked (before, a copy made in a sync counted only from the next one, so the tree could stay
  above the budget until then). Pinned files are never evicted, so no copy goes stale by it.
- fix(runner): **a deleted pinned copy never leaves a dangling link.** The placeholder file system serves a pinned
  file whose copy is gone from the tree as a plain FUSE file on access, and the next sync writes the copy again (a
  copy that cannot be written is dropped from the record).
- fix(runner): **the lists of `drive pin` / `drive get` escape control and text-direction characters** of mount
  paths (C0 / C1 controls, DEL, U+202A–U+202E, U+2066–U+2069 as `\u{XXXX}`; invalid UTF-8 as U+FFFD), also the
  `pinned` / `unpinned` line: a name like `Invoice<U+202E>fdp.ttf` can no longer reverse or forge the text a person or
  the model reads. Tests also cover the root `.drive-pinned` folder (outside the sync scan and the manifest; a deeper
  folder of that name is ordinary) and the `locked:` line of `drive commit`.
- docs(shell, pdf): `Agent.Sandbox.Shell` and `Agent.Sandbox.Pdf`: programs that map files need a pinned folder or a
  copy in `work/`; never a `--font-path` on a mount folder that is not pinned.
- feat(drive): **`drive commit` names a version above the drive's scan limit at once** (`locked: <path> vN: 66.6 MB is
  above the scan limit of 25 MB: …`), from ddd-clouddrive's `DriveCommitResult::$lockedLines` when installed (older
  versions: unchanged). The turn-end save line carries it through `buildSummaryLine()`.
- docs(documents): `Agent.Sandbox.Documents`: a picture goes into the document downscaled to its printed size; a PDF of
  a few pages above about 10 MB shows full-size pictures went in.
- docs(documents): **a missing input ends a build with an error, never a placeholder.** `Agent.Sandbox.Documents`
  no longer tells the build script to skip a missing picture of a set with a placeholder (a cheap run drew grey
  placeholders on all 24 cards and called the PDF done after viewing the pages): the script stops and names every
  missing picture, a failed picture is made again or named to the user; the check before handing over counts a
  placeholder or grey box, and fewer items than asked for, as not done. `Agent.Sandbox.Pdf` says the same for every
  input (picture, font, data file) and points to `consultAdvisor` (ddd-agents, skill Agent.Advisor) for the final look.

- docs(shell): `Agent.Sandbox.Shell`: fonts of a mount for `--font-path` are pinned (`drive pin <folder>`), not only
  fetched: a fetched mount file is readable, only a pinned one is a real file a font loader can map.
- docs(shell): `Agent.Sandbox.Shell` says that a file of a mount or a lazy file is fetched with `drive get <path>`
  before a program reads it (fonts, typst, LaTeX may fall back silently), and where a picture set's `folder` lands.

## 3.2.0

- fix(drive): **a shell start no longer copies a large drive whole or calls the drive per file.** A claim of a space
  with 896 files cost 2,055 drive calls (a blob read and a restore grant per file) and 864 downloads. Now the restore
  grants of a claim, a pull and a `drive get` come in one call per working copy
  (`SandboxDriveWorkspaceStoreService::prefetchRestoreUrls()`, `SandboxDriveWorkspaceStoreService::prefetchRequestedItems()`;
  the blob states come with the base map), so a first call costs about 11 drive calls plus 5 per mount whatever the
  number of files, a repeat without a change 2, a pull of one changed file 7. While the own files exceed the eager
  window (`AI.Sandbox.drive.eagerMaxFiles` 200, `eagerMaxBytes` 64 MB), only text files up to
  `eagerTextFileMaxBytes` (256 KiB) are copied (`SandboxDriveWorkspaceStoreService::selectLazyOwnPaths()`,
  `SandboxDriveWorkspaceStoreService::isEagerTextPath()`, `SandboxDriveWorkspaceStoreService::EAGER_TEXT_EXTENSIONS`);
  the rest goes to the runner as `lazy` (new claim and pull field: not local whatever its size, listed in
  `.drive-index`, fetched by `drive get <path|folder>`), and the state note says so
  (`SandboxDriveWorkspaceStoreService::NOT_LOCAL_FILES_LINE`). A preparation runs under a ceiling of drive calls
  (`AI.Sandbox.drive.maxDriveRequestsPerPreparation` 200, `SandboxDriveWorkspaceStoreService::runWithDriveRequestCeiling()`),
  the own drive of an agent space is remembered in the process as well. Also `SandboxDriveWorkspaceStoreService::isBlobStateRestorable()`,
  `SandboxDriveWorkspaceStoreService::buildPullPlanOfTargets()`. Needs ddd-clouddrive 2.3+ (and ddd-clouddrive-server
  3.4+) for the single grant call, else one grant per file as before; the runner image of this release for `lazy`
  (an older runner copies those files as before, the store gives it no content for them). Host steps: roll out the
  runner image; a host that wants the whole drive copied raises the eager window.
- docs(skills): `Agent.Sandbox.Documents` has a part for pictures made for the document (a picture set): plan and
  picture descriptions in one first step, then the set and the build script in ONE step (no idle waiting), the file
  names known from the labels (`<date> <label>.png` in the images folder the set's result names), build in `work/`,
  only the finished PDF to `out/`, after the set only compile, look once, answer. Host steps: none.
- fix(drive): **a busy drive is a warning and a clear answer, not an error on the agent host.** A drive step that meets
  a busy or restarting drive service (a Core `ServiceUnavailableException` with a retry hint, as ddd-clouddrive 2.2+
  sends for "no free slot" after its own wait: `SandboxDriveWorkspaceStoreService::findTransientDriveRefusal()`) is
  logged as a warning instead of an error, and a `drive <verb>` of the sandbox CLI answers "drive commit: the drive is
  busy right now (a temporary refusal); nothing was changed. Run `drive commit` again in about 5 s."
  (`SandboxDriveWorkspaceStoreService::buildBusyDriveRequestMessage()`) instead of "failed on the agent host". With an
  older ddd-clouddrive (no retry hint) nothing changes. Host steps: none.

- docs(skills): `Agent.Sandbox.Shell` has a rule for files of the own drive that are not local: `ls` and the file tools
  do not see them, `.drive-index` lists them, `drive get <path|folder>` fetches what the task needs, `drive pin
  <folder>` keeps a folder local; never fetch the whole drive, never call a file missing before looking in
  `.drive-index`. Host steps: none.
- **Host / operator:**
  - **Runner image:** deploy the runner image of this release with it (`deploy/k8s/base` `newTag`); it reads the new
    `lazy` field of claims and pulls (no other contract change, `SandboxRunnerContract::MINIMUM_CONTRACT_VERSION`
    stays). An older runner ignores `lazy` and treats those files as before (due up to `thresholdBytes`), but the
    store never sends their content, so they stay missing: roll the runner out with the PHP side.
  - **Settings** in `config/app/AI/Sandbox/drive.php` (`AI.Sandbox.drive.*`; a host whose file replaces the module's
    keeps the defaults unless it sets them): `eagerMaxFiles` (200) and `eagerMaxBytes` (64 MB) — the eager window of
    the own drive; `eagerTextFileMaxBytes` (256 KiB) — the text files copied beyond it; `maxDriveRequestsPerPreparation`
    (200) — the drive calls of one preparation (claim, pull, `drive get`). A host that wants the whole drive copied
    raises the window; a lower ceiling stops a per-file loop earlier.
  - **The model now sees lazy files:** in a large own drive most files are not local; `ls` and the file tools do not
    show them. The state note says how many (`NOT_LOCAL_FILES_LINE`) and `Agent.Sandbox.Shell` tells the model to look
    in `.drive-index` and fetch with `drive get <path|folder>` (or `drive pin <folder>`). A host with its own copy of
    that skill adds the rule.
  - **Versions:** one grant call per working copy needs ddd-clouddrive 2.3+ and ddd-clouddrive-server 3.4+ (else one
    grant per file as before); the call ceiling of a preparation needs ddd-clouddrive 2.3+ as well; a server's own nginx configuration needs its 3.4.0 `rate`
    branch for the request-budget refusal.
  - **Tests:** `SandboxDriveRequestCountTest` is skipped until ddd-clouddrive 2.3.0 is installed (it needs
    `DriveRestoreGrants`); CI runs it once the client release is out.

## 3.1.1

- docs(skills): `Agent.Sandbox.Shell` says `out/` holds only what the owner gets; working copies and the pictures a
  document is built from stay in `work/`, because every file of `out/` lands on the turn-end card.
  Its Logos part follows suit: downloaded originals, test renders, the element renders and overviews stay in `work/`
  (only the results and `sources.json` go to `out/<task>/`).

## 3.1.0

- feat(agents): **a card for the results committed at the turn's end.** After the turn-end commit of a drive workspace,
  the committed files of `out/` (not removed) go to ddd-agents' `AgentTurnDeliverablesService::showFilesCommittedAtTurnEnd()`
  as `drive/<node id>` references of the store `clouddrive`: every file no `DriveFiles` card of the turn showed gets
  one card written by the platform, after a normal end and a budget close alike (a reply that ended at its step limit
  could no longer call `showFiles`). New: `SandboxTurnEndCommit`, `SandboxWorkspacesService::commitAtTurnEndReportingResultFiles()`,
  `SandboxDriveWorkspaceStoreService::commitAtTurnEndReportingResultFiles()` and `::findResultFileReferencesOfCommit()`,
  `SandboxSettledTurnFlushListener::showResultFilesCommittedAtTurnEnd()`; `commitAtTurnEnd()` is unchanged (it answers
  the summary line). Works with ddd-agents 1.x / 2.x: before ddd-agents 2.9 the service does not exist and nothing is
  shown (checked by class and method). Host steps: none; the card needs ddd-agents 2.9 or later.

## 3.0.2

- fix(runner): `drive commit -m "…" <path>` takes a new file that `drive status` lists as added. A relative path was
  resolved only from the shell's folder (`work/<conversation>/`), while `drive status` lists paths from `/workspace`:
  a path copied from the status named nothing and the commit answered "nothing to commit". A relative path that names
  no change from the shell's folder is now taken from `/workspace`. A path takes every change at or below it (added,
  modified, deleted, a rename by its new or old path; a folder all below it); a path without changes is named
  (`no changes under <path>`, with the count of the other uncommitted changes when nothing is committed).

## 3.0.1

- fix(admin): a drive outage under ddd-clouddrive 2.x (`DriveServiceUnavailableException`, now a 503 Core
  `ServiceUnavailableException` instead of a 500 `InternalErrorException`) lets the administration's list of stored
  workspaces answer empty again (logged, not cached) instead of failing the screen. Works with ddd-clouddrive 1.x and
  2.x without a dependency on the clouddrive class. The warning goes through the new protected hook
  `SandboxAdministrationService::logStoredKeysListingFailure()` (a host may override it, e.g. to log to the issues log).
- chore(deps): compatible with ddd-clouddrive 2.0: `conflict` `<1.0.0 || >=3.0.0`, require-dev and suggest
  `^1.0 || ^2.0`. Needs `mgamadeus/ddd` ^4.3.1 (`ServiceUnavailableException`).

## 3.0.0

### BREAKING: a drive credential file shared by two tenants stops the broker

A tenant file in which two tenants name the same `drive.credentialFile` was valid in 2.0.3. From this release it
stops the broker at start in **every** role (`api`, `edge`, `transfer`: `drive.credentialFile is the one of tenant …`),
and a reload to such a file is refused (the file in force stays). The `transfer` role also refuses two credential
files with the same content (`… name the same drive credential`). **Operator step before the upgrade:** give each
tenant its own credential file with its own credential: on a multi-tenant drive service (`mgamadeus/ddd-clouddrive-server`
3.0) a credential of kind `TRANSFER` of that tenant; with several tenants on one broker also set
`BROKER_TENANT_SECRETS_ROOT` (below). A tenant file with one drive tenant, or with tenants on distinct credentials,
needs no change. Steps: `docs/operations.md` › "Upgrade to 3.0".

- feat(broker): the drive credential of the `transfer` role is the tenant's own. A tenant file in which two tenants
  name the same `drive.credentialFile`, or whose credential files hold the same credential (transfer role), is
  refused at start and on reload (the file in force stays). New optional `BROKER_TENANT_SECRETS_ROOT`: each
  `drive.credentialFile` must lie in `<root>/<tenant id>/` (symbolic links resolved) beside a `tenant-id` file naming
  the tenant; a changed `tenant-id` file reloads too. Without it nothing changes for a valid file. The `tenant-id`
  file and the credential are read through one handle of the tenant directory (a link or directory swapped after the
  path check cannot lead to another tenant's secret), and the credential and `tenant-id` files of a refused tenant
  file count for the reload: correcting a new tenant's marker or credential retries the file without touching it.
  Limit: without `BROKER_TENANT_SECRETS_ROOT` uniqueness does not prove ownership (a tenant file that swaps two
  tenants' credential paths passes); with several tenants on one broker set the secrets root.
- fix(broker): at start the reload digest is taken before the drive credentials are read, as on a reload: a credential
  or `tenant-id` file rotated while the start reads it is taken at the next tick instead of being missed.
- fix(broker): a relative `BROKER_TENANT_SECRETS_ROOT` is made absolute when it is read (it refused every tenant whose
  `credentialFile` is absolute).
- docs(broker): `docs/operations.md` › "Adding a tenant": `api`/`edge` may take a tenant file that `transfer` refuses
  (the new tenant's transfers answer `403` until `transfer` takes it), and rotations freeze in `transfer` while a file
  is refused.
- docs: on a multi-tenant drive service (`mgamadeus/ddd-clouddrive-server` 3.0) `drive.credentialFile` holds a
  credential of kind `TRANSFER` of that tenant (accepted by the drive only on the working-copy routes); `drive.upstream`
  and `drive.hosts` stay per tenant. Broker README › "Drive credential", `docs/operations.md` › "Adding a tenant".
  Host step only for a deployment that moves to a multi-tenant drive: a `TRANSFER` credential per tenant.

## 2.0.3

### Compatibility

- Works beside `mgamadeus/ddd-agents` 2.0 (the conflict now blocks only `<1.0.0 || >=3.0.0`); nothing in the sandbox
  uses what 2.0 removed. No host step.

### Documentation

- `runner/README.md`: under gVisor `ipcs` lists no SysV objects even while they exist; how to check by hand. No host step.
- README, skill `ddd-module-agent-sandbox-specialist`, `docs/operations.md` and the Composer `suggest` text name the
  ddd-agents range 1.x or 2.x. No host step.

## 2.0.2

- fix(broker): a reload that lowers a tenant's `limits.transferBytesPerMinute` now holds for the transfer streams
  admitted before it. Such a stream put the limit it was admitted under back on the tenant's shared byte bucket at
  every chunk, so old and new streams ran at alternating rates and the lowering was not enforced. The bucket now always
  runs at the limit of the tenant file in force. **No host step.**
- fix(broker): a ledger shard at 80 % that keeps only expired tombstones no longer refuses the tenant's creates for
  good (`503 CAPACITY_EXHAUSTED`, reason `LEDGER_SHARD_FULL`). Tombstones were pruned only by a mutation of their own
  shard, and the create was refused before it mutated anything, so a full shard without a live binding was never
  written again. A create of a full tenant now rewrites each full shard whose expired tombstones, once dropped, bring it below
  80 %, without them (compare-and-set, size recomputed) before its capacity check. A shard that would stay full is not
  written (no write budget spent on a create that is refused anyway), concurrent creates prune a shard once, and a
  prune that fails (store, write budget) leaves the create refused. **No host step.**

### Documentation

- `docs/operations.md` › "Upgrade to 2.0": **hard rule, one tenant per broker until the upgrade is complete** (a 2.0
  broker and `RUNNER_REQUIRE_BOUND_TOKENS=1` on every pool). A 1.0 broker takes the sandboxes a runner claims in its
  status without a ledger and does not check pool membership when it reuses a workspace's sandbox, and runners in the
  window accept unbound internal tokens: never more than one tenant on a 1.0 broker, no second tenant before the
  upgrade is complete, a tenant still upgrading gets its own broker or waits. The same rule in "Several applications on
  one service", "Adding a tenant" and "Moving an application from direct mode to service mode". **Host step only for
  an installation that serves several tenants through one broker in the window:** split them onto one broker each, or
  finish the upgrade first. The 2.0 broker itself takes bindings only from its ledger (unchanged).

- `docs/operations.md` › "Several applications on one service (a pool per tenant)": what tenants share, adding a
  tenant without a gap, moving an application from direct mode to service mode. No host step.

## 2.0.1

- fix(runner): the runner starts on gVisor runsc release-20261102.0. Runner 2.0.0 exited with code 2 at every start
  there (`start check: probe as uid …: session init: loopback: inappropriate ioctl for device`): that release answers
  `SIOCSIFFLAGS` in a nested network namespace with `ENOTTY` (its `lo` is up already). The session init now reads
  the links over netlink, brings a down `lo` up by `RTM_NEWLINK` (acknowledgement awaited at most 2 s; the ioctl only as
  the fallback), reads the links back and fails unless `lo` is the namespace's only link, a loopback device and up; a
  netlink answer it cannot parse fails the init (bounds-checked parser, no panic on crafted attributes); the network
  namespace is never given up. A failure names the capability and the
  minimum release. **Minimum supported runsc: release-20261102.0**; tested: release-20261102.0, release-20261207.3
  (`runner/README.md` "Session namespaces" › "gVisor releases", `docs/operations.md` "gVisor releases").
  `runner/test/gvisor-namespaces.sh` takes `GVISOR_RELEASE`. **No host step:** deploy the 2.0.1 runner image; no
  runsc upgrade needed.

## 2.0.0

Single-tenant hardening of the runner and the sandbox service. **Breaking for operators:** the runner needs a runtime
with user namespaces (gVisor), and a service-mode installation needs keys per audience, the ledger state and a new
order of rollout. The steps, in order, with the rollback: `docs/operations.md` "Upgrade to 2.0". The PHP API and the
runner's HTTP contract are unchanged.

- feat(runner): **session namespaces** (`RUNNER_SESSION_NAMESPACES`, default on). Every session runs in its own user,
  mount, PID, IPC, UTS and network namespace: a read-only root of image binds, its own tmpfs for `/tmp`, `/var/tmp`,
  `/dev/shm`, `/run/lock` (`RUNNER_SESSION_TMPFS_BYTES` 256 MiB, `RUNNER_SESSION_TMPFS_INODES`), a minimal `/dev`, a new
  `/proc`, loopback only, host name `sandbox`. Session processes enter through `nsenter` and `setpriv` (no groups, empty
  bounding set, `no_new_privs`). At claim and release the runner checks the session init's mounts, descriptors and
  namespaces against the planned allowlist; the release waits until no process holds the namespaces (15 s) and then
  probes a fresh set as the next uid, the released uid and `RUNNER_PROBE_UID`. Any finding or error leaves the runner
  `broken`. No cgroup namespace (gVisor answers `EINVAL`; the session has no `/sys` at all). The placeholder FUSE holder
  runs per session inside its namespaces. New env: `RUNNER_SESSION_ROOT`, `RUNNER_SESSION_SOCKET_DIR`,
  `RUNNER_SETPRIV`, `RUNNER_PROBE_UID`. A runner that cannot create user namespaces exits with code 2.
- fix(runner): SysV IPC objects are counted with `SHM_INFO`, `MSG_INFO`, `SEM_INFO` where `/proc/sysvipc` is missing
  (gVisor); a count that cannot be read, or any object the runner cannot list, fails the release (before: logged once,
  nothing removed).
- feat(runner): runner identity (key pair and boot id per process), status signed over the broker's nonce with
  `measurement` (binary SHA-256, session namespaces, allowlist digest), public keys per audience
  (`RUNNER_<DATA|INTERNAL|RECEIPT|STATUS>_PUBLIC_KEYS_FILE`), tokens bound to the runner's key and boot
  (`RUNNER_REQUIRE_BOUND_TOKENS`), versioned receipts on bind and change (`RECEIPT_REQUIRED`, `RECEIPT_INVALID`,
  `RECEIPT_STALE`). In the upgrade window (`RUNNER_REQUIRE_BOUND_TOKENS=0` with `RUNNER_AUTH_PUBLIC_KEYS_FILE`) every
  audience also accepts the 1.0 broker's single key (a key id naming two keys refuses the start); `0` logs a warning at
  every start, shows as `requireBoundTokens: false` in the status and counts in the broker's
  `sandbox_runner_accepts_unbound_tokens{pool}`.
- feat(broker)!: signing keys per audience (`BROKER_<AUDIENCE>_SIGNING_KEY_FILE` / `_KEY_ID`, `broker keygen
  -audiences`); the binding ledger (`BROKER_LEDGER` `configmap` or `file`, required for the api role): shards of at
  most 64 KiB per tenant, a write budget `limits.ledgerWriteBytesPerMinute` (4 MiB, `429 LEDGER_BUDGET`), expiry-only
  changes coalesced, receipts with anti-rollback, tombstones, `503 LEDGER_UNAVAILABLE`, `CAPACITY_EXHAUSTED`
  `LEDGER_SHARD_FULL`; the transfer role reads the api's bindings feed (`BROKER_API_URL`, `GET /internal/v1/bindings`)
  and refuses a released sandbox's token (a binding the view does not know yet, or a stale view, fetches the feed once
  before deciding); a view older than 5 s answers `503 ROUTING_STALE`. A sandbox whose runner left the table answers
  `410 SANDBOX_GONE` on the control plane as on the edge. Metrics
  `sandbox_broker_ledger_*`, `sandbox_runner_suspect`, `sandbox_broker_routing_feed_age_seconds`.
- feat(broker): per-tenant transfer budgets: `limits.transferStreams` (4 × `quota.liveSandboxes`), `limits.transferBytesPerMinute` (2 GiB),
  `limits.transferMaxSeconds` (1800), a minimum rate of 16 KiB/s (960 KiB per 60-s window), `BROKER_TRANSFER_STREAMS_PER_REPLICA` (64);
  `429 TRANSFER_STREAMS` / `TRANSFER_BUDGET`, cuts; metrics `sandbox_transfer_*`.
- feat(deploy)!: `deploy/k8s/broker-state` (namespace `sandbox-broker-state`, Role and RoleBinding
  `sandbox-ledger-writer`), Secret `sandbox-signing-keys` and ConfigMap `sandbox-auth-public-keys` per audience,
  network rules for the bindings feed and the Kubernetes API; the runner base sets `RUNNER_SESSION_NAMESPACES=1`.
  `app:agent-sandbox:render-deploy` renders `publicKeysDirectory`, `broker-state/`, `ledgerNamespace`,
  `kubernetesApiCidrs` and the upgrade window `legacyPublicKeysFile`; `publicKeysFile` alone is refused.
- test: `runner/test/gvisor-namespaces.sh` runs the runner's Go tests under gVisor as in the pod (residue, uid reuse,
  probe, survivor, FUSE per session, extra mount); compose and `integration.sh` run under runc with
  `RUNNER_SESSION_NAMESPACES=0`.
- fix (review of 2.0): the runner's start wipes before the start check (a restart with leftovers no longer stops at the
  probe on every start); the release's survivor check passes over only a process that is gone (an unreadable
  namespace entry, an unlistable `/proc` and the probe's own teardown error leave the runner `broken`); the broker
  turns both addresses suspect when one runner key and boot id answer at two; a ledger write of unclear outcome reads
  its shard back; tombstones are kept 10 minutes (not until the sandbox's deadline) and a refused bind leaves none;
  the control plane's `410` for a sandbox whose runner left the table, and a create of its workspace key, end the
  binding at once (the create binds anew instead of answering `503` for up to 60 s).
- fix(transfer): a stream over `limits.transferBytesPerMinute` is throttled, not cut (`sandbox_transfer_throttled_total`);
  the runner waits for `Retry-After` on a `429` (at most 30 s per wait, 120 s in all) and sends the transfer again;
  `limits.transferStreams` defaults to 4 × `quota.liveSandboxes` (the runner's transfer workers per live sandbox, 16 by
  default) instead of 8, so an installation with the drive does not run out of streams.
- fix(contract): from 1.0 on, `SandboxRunnerContract::isCompatibleContractVersion()` accepts a runner from
  `MINIMUM_CONTRACT_VERSION` (still 0.8.0: 2.0 does not change the runner's HTTP contract) up to the package's major,
  so `check-runner` of 2.x reads 1.x runners; a later major is refused. A 1.0.x package's `check-runner` reports a 2.0
  runner as not serving (it checks the major only; the calls work): the upgrade order therefore moves the PHP package
  first.
- fix(cache): every cache key and lock name of the PHP side that holds tenant data carries the active database scope
  (`EntityManagerFactory::getActiveScopeCacheKeyPrefix()` in front): sessions, the session index
  (`sandboxWorkspace.sessionIndex.all`), unsaved marks, manifests, activity, detached commands, the claim and sync
  locks, the manifest store's content cache, the stored workspace keys of the administration and the drive store's
  keys (`sandboxDrive.*`). A worker that serves several tenant databases keeps their entries apart by key; a process
  without an active scope keeps its keys byte-identical (no host step, no cache flush). Requires `mgamadeus/ddd`
  ^4.1.0.

Limits of 2.0 (`docs/operations.md` "Limits of 2.0"; later releases):

- **Privilege separation (plan S1-a) is not done:** the drive socket server and the FUSE request parsing stay in the
  runner's core process; the plan's W-S10 is not met.
- **W-S2 and W-S3 are not built:** no reaper deletes a suspect or broken pod (a broken runner only takes no sandbox),
  and the broker does not refuse an unprivileged runner. Recycling by cause, broker-counted tenant changes,
  retirement and the epoch stamp follow with the multi-tenant release.
- **The `measurement`** of the signed status is reported, not compared with expected values.
- **No cgroup namespace** (gVisor answers `EINVAL`); **no `TRANSFER` credential kind** towards the drive; the bindings
  feed shares the status audience with the runners' status route (no audience of its own).
- **Cluster runs are open:** the namespace tests ran under gVisor `runsc` in a helper container, the broker suites with
  fake runners and a fake Kubernetes store, not with gVisor in a real cluster.

BREAKING CHANGE: the runner refuses to start without user namespaces (set `RUNNER_SESSION_NAMESPACES=0` only for
development); the broker reads signing keys per audience and needs `BROKER_LEDGER` for the api role (the single
`BROKER_SIGNING_KEY_FILE` is refused), the transfer role needs `BROKER_API_URL`; apply `deploy/k8s/broker-state`
before the broker; `render-deploy` needs `publicKeysDirectory`. Steps and rollback in `docs/operations.md` "Upgrade to
2.0".

## 1.0.2

- fix(security): the runner's release no longer lets one session's leftovers reach the next account. Takes effect with
  the next runner image; the PHP side and the wire are unchanged.
  - **Release race.** A call admitted before a release could start a helper (file read or write, drive helper) as the
    old uid after the kill, while the next account was already bound. Admission and every start of a session
    process now stop atomically with the move to `releasing`, under a per-session gate that also checks the bind's
    generation; the release kills the uid (and directly the shell and job processes that started through `nsenter`
    and had not switched to the session uid yet), cancels the session's waiting calls and transfers, waits up to 15 s
    for the calls admitted before it, kills again, wipes, and kills the uid once more before going idle. A call that
    outlives the bound takes the runner out of service.
  - **Wipe completeness, fail-closed.** The wipe covers every world-writable directory of the image: `/var/tmp`,
    `/run/lock` and `/dev/mqueue` (POSIX message queues) besides `/tmp` and `/dev/shm` (`RUNNER_WIPE_DIRS` default),
    and session entries below a runner-owned directory there (`RUNNER_WIPE_DIRS` now adds to these defaults and can no
    longer leave one out); SysV IPC objects of session uids are removed as their creator or owner (listing
    `/proc/sysvipc`; where the kernel does not list them, the log says so once and a per-session IPC namespace is the
    later fix). A failed kill, removal, listing or verification now leaves the
    runner `broken` instead of being skipped.
  - **Deploy:** roll out the runner image of this release. `deploy/k8s/base/deployment.yaml` sets
    `readOnlyRootFilesystem: true` on the runner container; its writable paths are the existing volumes `/workspace`
    (ephemeral volume) and `/tmp` (`emptyDir`, memory, 256Mi: HOME, drive state, drive CLI socket, FUSE root), plus the
    runtime's `/dev/shm` and `/dev/mqueue`. A host whose own manifest does not build on the base adds the same
    `securityContext.readOnlyRootFilesystem: true` and keeps both mounts. A host that set `RUNNER_WIPE_DIRS` changes
    nothing: the defaults are merged in. `SandboxRunnerContract::MINIMUM_CONTRACT_VERSION` is not raised: a runner
    of 1.0.x still serves (unfixed) until its image is replaced.
- docs(drive): the skill's troubleshooting names the cause of own-drive files written after the session's first pull
  never reaching `drive pull` / `drive get` (`already up to date`, `no drive file at this path`, until a new claim):
  the drive service's working copy feed answered a change event id as its cursor (fixed in ddd-clouddrive-server; no
  change in this package).

## 1.0.1

- fix(drive): a file a tool saves into the own drive during a turn (a web download, a copy) reaches `drive get` and
  `drive pull` in the same turn. The drive's change feed gives a new file its sha256 only at the release; a pull that
  waited for the scan sent the released content with an empty hash, the runner recorded no entry, and the cursor
  moved past the file (`drive get`: `no drive file at this path`, `drive pull`: `already up to date`, until a new
  claim). Content released during the pull now goes out with the sha256, size, type and blob read again from its
  version (`SandboxDriveWorkspaceStoreService::applyReleasedFactsOfVersion()`); a change still without a hash is not
  sent and holds the cursor while its content can come in (`SandboxDriveWorkspaceStoreService::isContentHash()`).
  Copies of `copyFiles` need ddd-clouddrive's fix of the same day (a copy no longer carries the working copy's key and
  marks the working copy for a pull).
- fix(runner): `drive get drive/<id>` for a reference the workspace does not hold yet names `drive pull`; any other
  argument that is no drive path names the accepted forms (a path below `/workspace`, `drivespaces/<mount>/<path>`, a
  reference `drive/<id>`). Message only; the reference form was accepted before. Takes effect with the next runner
  image; the PHP fix needs no runner redeploy.

## 1.0.0

**BREAKING: major release 1.0.0.** The env variables the package reads have new names, the settings are read from
config only, and the runner contract is 1.0 (the running 0.8 runners keep serving; runner and broker images are
unchanged). Old env names are not read beside
the new ones (no alias, no fallback). The renames ship in `renames.json` (kind `envVar`); `vendor/bin/ddd-renames`
finds and rewrites them in an application. Requires mgamadeus/ddd 4.0; beside ddd-agents 1.x and ddd-clouddrive 1.x
(Composer `conflict`: `<1.0.0 || >=2.0.0` for both).

- **Renamed env variables:**

  | Old | New |
  |---|---|
  | `AGENT_SANDBOX_SERVICE_URL` / `_API_KEY` | `AI_SANDBOX_SERVICE_URL` / `_API_KEY` |
  | `AGENT_SANDBOX_SERVICE_EXTRA_HEADERS` | `AI_SANDBOX_SERVICE_EXTRA_HEADERS` |
  | `AGENT_SANDBOX_RUNNER_HOST` / `_PORT` | `AI_SANDBOX_RUNNER_HOST` / `_PORT` |

- **Settings only, no env variable any more:** `AI.Sandbox.runner.enabled` (was `AGENT_SANDBOX_ENABLED`),
  `.transport` (`AGENT_SANDBOX_RUNNER_TRANSPORT`), `.service.pool` (`AGENT_SANDBOX_SERVICE_POOL`),
  `.service.waitSeconds` (`AGENT_SANDBOX_SERVICE_WAIT_SECONDS`), `.service.tokenTtlSeconds`
  (`AGENT_SANDBOX_SERVICE_TOKEN_TTL_SECONDS`); their `*Env` keys are gone from `config/app/AI/Sandbox/runner.php` and a
  host file that still names one is not read for it. Only the platform values and secrets keep an env variable
  (`SandboxRunnerClientService::DEFAULT_ENV_NAMES`: `host`, `port`, `service.url`, `service.apiKey`,
  `service.extraHeaders`). A value per stage goes into a stage file (`config/app/@stages/<APP_STAGE>/AI/Sandbox/runner.php`).
- **Runner contract 1.0.** `SandboxRunnerContract::CONTRACT_VERSION` is `1.0.0`. From 1.0 on a runner is compatible with
  the same MAJOR and at least the minimum (a minor only adds); while the major was 0 it had to share the minor. A 1.x
  package also accepts the runners of the 0.x minor of `MINIMUM_CONTRACT_VERSION` (`0.8.0`): the runner and broker code
  is that of 0.8, only the host's env variables were renamed, so the 1.0 images may roll out after the PHP release, in
  any order (`app:agent-sandbox:check-runner` accepts 0.8.x and 1.x).
- Messages that name an object store's variables use Core's `PLATFORM_STORAGE_<STORE>_*` (`ObjectStorageSettings::getEnvName()`).

Host steps:

1. Take Core 4.0 first (its changelog and `references/ddd-4.0-migration.md`), with ddd-agents 1.0 and
   ddd-clouddrive 1.0.
2. Rename the variables in `.env`, `.env.local`, CI and container values and the secret-manager entries after the
   table; `vendor/bin/ddd-renames` lists every hit in the repository, `--apply` writes them; the cluster and the secret
   manager are renamed by hand.
3. Move `enabled`, `transport`, `service.pool`, `service.waitSeconds`, `service.tokenTtlSeconds` from the env into
   `config/app/AI/Sandbox/runner.php` (or a stage file) and delete their env lines.
4. **These config keys are no longer read** (remove them from your override files; a kept key is silently ignored):
   `enabledEnv`, `transportEnv`, `service.poolEnv`, `service.waitSecondsEnv`, `service.tokenTtlSecondsEnv` of
   `config/app/AI/Sandbox/runner.php`.
5. The runner and broker images need no redeploy: a 1.x package accepts the running 0.8.x runners, and the images of
   the 1.0 tag (runner, `-full` runner, broker) may roll out later, in any order; their own env is unchanged.

## 0.8.40

- fix(drive): a pull never moves the own drive's cursor past a new file whose content has not come in. Before, only a
  version whose change carried the state `STAGED` or `PENDING` held the cursor; a fresh download whose blob was still
  `UPLOADING`, or whose change carried no state, went out without content and was acknowledged. The runner records a
  new path only with its content, so `drive get` answered `no drive file at this path` and `drive pull` `already up to
  date` until the file's next version. The wait covers `UPLOADING` too
  (`SandboxDriveWorkspaceStoreService::BLOB_STATES_CONTENT_STILL_COMING`), and any change sent without a URL holds the
  cursor unless its blob is blocked, failed or purged (`SandboxDriveWorkspaceStoreService::isBlobContentStillComing()`).
  An `UPLOADING` blob past its expiry (`DriveBlob::$expiresAt`, the drive's `unfinishedUploadExpiryHours`) never
  comes in either, so a crashed upload stops holding the cursor once it expires; a wait that ends at the scan budget
  or a stuck scan holds only while the content can still come. The runner is unchanged.

## 0.8.39

- Works beside ddd-agents 0.50 (eval artifact checks, own web downloads): Composer `conflict` now
  `<0.46.0 || >=0.51.0`, require-dev `^0.50.0`. Nothing else changes; the runner contract stays.

## 0.8.38

- Works beside ddd-agents 0.49 (eval drift check): Composer `conflict` now `<0.46.0 || >=0.50.0`, require-dev
  `^0.49.0`. Nothing else changes; the runner contract stays.

## 0.8.37

- Works beside ddd-agents 0.48 (round view of the analysis): Composer `conflict` now `<0.46.0 || >=0.49.0`,
  require-dev `^0.48.0`. Nothing else changes; the runner contract stays.

## 0.8.36

- Works beside ddd-agents 0.47 (permissions of the connections): Composer `conflict` now `<0.46.0 || >=0.48.0`,
  require-dev `^0.47.0`. Nothing else changes; the runner contract stays.

## 0.8.35

- fix(outcomes): an address in a shell command's outcome label keeps host and path only (no query).
- Works beside ddd-clouddrive 0.18: Composer `conflict` now `<0.11.0 || >=0.19.0`, require-dev `^0.18.0`.
- **Breaking (hosts):** works beside ddd-agents 0.46.x only (Composer `conflict` `<0.46.0 || >=0.47.0`): the workspace
  tools report their outcomes through ddd-agents 0.46. A host updates ddd-agents in the same step.
- **Feature (agent): outcomes of the workspace tools for the conversation view of the agent's work.** Needs
  ddd-agents 0.46.0 (`ToolCallOutcome`, `AgentToolCallProvenance::reportOutcome()`). `shell`, `writeWorkspaceFile` and `editWorkspaceFile` report
  through the call's provenance: `sandbox.commandRan` (target COMMAND, status by exit code, fact `sandbox.exitCode`),
  `sandbox.jobStarted` (note `sandbox.detached` with the job), `sandbox.jobChecked` / `sandbox.jobStopped`,
  `sandbox.fileWritten` / `sandbox.fileEdited`; the saved files counted (`files`) and referenced with mount name and
  drive node where known; a file too large to save is an issue `TOO_LARGE`. Read tools report none. The model's answer
  is unchanged.

## 0.8.34

- docs(skills): `Agent.Sandbox.Shell`: the agent may `rm` its own intermediate files of the conversation without
  asking once nothing depends on them, says so in one line, and never removes a file it did not make unless asked.

## 0.8.33

- Works beside ddd-agents 0.45 (storage facts): Composer `conflict` now `<0.17.0 || >=0.46.0`, require-dev `^0.45.0`.
- feat(storage): beside ddd-agents with the storage port, the sandbox states its zones for `describeStorage`
  (`SandboxStorageFactsProviderService`): in a drive workspace every zone (`work/<conversation>/`, `out/`, `inbox/`,
  `lib/`) lives as the own drive keeps that folder (the workspace expiry skips drive workspaces, so `out/` keeps no 30
  days there); in a manifest workspace the lifetimes of `SandboxWorkspaceZones`; what is never saved lives with the
  session.
- docs(skill): `Agent.Sandbox.Shell` no longer names fixed lifetimes (`kept 7 days`, `kept 30 days` were wrong for a
  drive workspace); `describeStorage` names them when offered. A host override of the skill copies the wording.

## 0.8.32

- Works beside ddd-agents 0.44 (Slack channel history and context of a new top-level chat conversation): Composer `conflict` now `<0.17.0 || >=0.45.0`, require-dev `^0.44.0`. No sandbox code change.

## 0.8.31

- Works beside ddd-agents 0.43 (mail attachments, forwarding and signatures): Composer `conflict` now `<0.17.0 || >=0.44.0`, require-dev `^0.43.0`. No sandbox code change.

## 0.8.30

- Works beside ddd-agents 0.42 (admin conversation views with the chat renderer): Composer `conflict` now `<0.17.0 || >=0.43.0`, require-dev `^0.42.0`. No sandbox code change.

## 0.8.29

- Works beside ddd-agents 0.41 (configurable limits): Composer `conflict` now `<0.17.0 || >=0.42.0`, require-dev `^0.41.0`. No sandbox code change.

## 0.8.28

- **Changed (Composer):** works beside ddd-agents 0.40 (conflict `<0.17.0 || >=0.41.0`); require-dev ddd-agents `^0.40.0`. ddd-agents 0.40.0 adds `showImages`, the `load_skills` guard, the skill frontmatter key `minReasoningEffort` and drive file state constants; the sandbox's shell tools, skills and drive store need no change.

## 0.8.27

- **Changed (Composer):** works beside ddd-agents 0.39 (conflict `<0.17.0 || >=0.40.0`); require-dev ddd-agents `^0.39.0`. ddd-agents 0.39.0 changes how a team share of a connected-drive place stores its level (it follows the connection); the sandbox's shell tools and drive store use none of it.

## 0.8.26

- **Changed (Composer):** works beside ddd-clouddrive 0.17 (conflict `<0.11.0 || >=0.18.0`); require-dev ddd-clouddrive `^0.17.0`. ddd-clouddrive 0.17.0 changes only its web part (the folder card's own stylesheet, partial canvas registration, facts of old folder blocks); the sandbox's drive store uses none of it.

## 0.8.25

- **Changed (Composer):** works beside ddd-agents 0.38 (conflict `<0.17.0 || >=0.39.0`); require-dev ddd-agents `^0.38.0`. ddd-agents 0.38.0 lets a read-only connected-drive place refuse a person's writes too and keeps a store's own consent decision for its mount; the sandbox writes no connected drive, so nothing changes for it.

## 0.8.24

- **Changed (Composer):** works beside ddd-clouddrive 0.16 (conflict `<0.11.0 || >=0.17.0`); require-dev ddd-clouddrive `^0.16.0`. 0.8.23 refused ddd-clouddrive 0.16.0, so hosts could not move both. ddd-clouddrive 0.16.0 adds writable connected-drive mounts by place level, the folder card facts and the copy into a connected drive; the drive store of the sandbox skips connected-drive mounts and uses none of it.

## 0.8.23

- **Changed (Composer):** works beside ddd-agents 0.37 (conflict `<0.17.0 || >=0.38.0`); require-dev ddd-agents `^0.37.0`. ddd-agents 0.37.0 adds the file viewer, the picture block of attached files and three icon names; the sandbox web part imports nothing from ddd-agents, so nothing changes for it.

## 0.8.22

- **Changed (Composer):** works beside ddd-agents 0.36 (conflict `<0.17.0 || >=0.37.0`); require-dev ddd-agents `^0.36.0`. ddd-agents 0.36.0 adds the chat on a phone, compact bound controls and a FILES level per connected-drive place; the sandbox uses none of it.

## 0.8.21

- **Changed (Composer):** works beside ddd-agents 0.35 (conflict `<0.17.0 || >=0.36.0`); require-dev ddd-agents `^0.35.0`. ddd-agents 0.35.0 adds the admin settings tab of the chat side pane and `useResizableSplit`, 0.34.1 decides account-dependent MCP package offers per account (`MCPPackage::isAvailableToAuthenticatedAccount()`); the sandbox's packages check configuration only, so nothing changes for it.

## 0.8.20

- **Changed (Composer):** works beside ddd-agents 0.34 (conflict `<0.17.0 || >=0.35.0`); require-dev ddd-agents `^0.34.0`. ddd-agents 0.34.0 adds approvals of Slack step confirmations in Slack (cards with buttons, a strict text yes/no of the step's owner); the sandbox uses none of it.

## 0.8.19

- **Changed (Composer):** works beside ddd-agents 0.33 (conflict `<0.17.0 || >=0.34.0`); require-dev ddd-agents `^0.33.0`. ddd-agents 0.33.0 adds the Slack colleague mode (channel modes, read-along taint, channel conversations owned by a space, Slack files, `switchConversationModel`); the sandbox uses none of it.

## 0.8.18

- **Changed (Composer):** works beside ddd-agents 0.32 (conflict `<0.17.0 || >=0.33.0`); require-dev ddd-agents `^0.32.0`. ddd-agents 0.32.0 adds the Slack channel and people screens, the inbound installation check and the direct-message space default; the sandbox uses none of them.

## 0.8.17

- **Changed (Composer):** works beside ddd-agents 0.31 (conflict `<0.17.0 || >=0.32.0`); require-dev ddd-agents `^0.31.0`. ddd-agents 0.31.0 adds chat channel names to `listConnections`, chat-styled context parts and side-pane host tabs; the sandbox uses none of them, so nothing changes here.

## 0.8.16

- **Changed (Composer):** works beside ddd-agents 0.30 (conflict `<0.17.0 || >=0.31.0`); require-dev ddd-agents `^0.30.0`.
- **Fixed: a file of a connected drive gets the route into the own drive.** The file tools (`readWorkspaceFile`,
  `viewWorkspaceImages`, `writeWorkspaceFile`, …) refuse an `external/<id>` path with the copyFiles call that brings
  it into the own drive (`copyFiles {"paths": ["external/<id>"], "to": "inbox/<task>"}`, then
  `/workspace/inbox/<task>/…`); a failed command that did not find such a path gets the same line, whatever its cwd
  (`SandboxWorkspaceZones::findConnectedDriveReference()`, `buildConnectedDriveRouteText()`,
  `CONNECTED_DRIVE_REFERENCE_PATTERN`); the state note names the connected drives of the call with the route
  (`SandboxDriveWorkspaceStoreService::buildExternalDrivesStateLine()`). The skills Agent.Sandbox.Shell and
  Agent.Sandbox.Pptx say the same. On-demand import (the sandbox fetching the file itself) is not built.

## 0.8.15

- **Changed (Composer):** works beside ddd-agents 0.29 (conflict `<0.17.0 || >=0.30.0`). ddd-agents 0.29.0 adds chat-window parts to `@mgamadeus/ddd-agents/chat` and the route `AgentConversationModelChangeTrait`; the sandbox uses neither, so nothing changes here. require-dev ddd-agents moves to `^0.29.0`.

## 0.8.14

- **Changed (Composer):** works beside ddd-agents 0.28 (conflict `<0.17.0 || >=0.29.0`). ddd-agents 0.28.0 bundles several gated steps of one turn on one owner card (step-confirmation `bundleSteps` / `bundleHash`); the sandbox stores no owner steps and overrides no consent route, so nothing changes here. require-dev ddd-agents moves to `^0.28.0`.

## 0.8.13

- **Changed (Composer):** works beside ddd-agents 0.27 (conflict `<0.17.0 || >=0.28.0`). ddd-agents 0.27.0 adds mail attachments as the file source `mail`, a `contentKind` on `MCPToolReturnsUntrustedContent` (default unchanged, the shell tools keep web-text screening) and typed provider-failure counting for connections; the sandbox uses none of the changed contracts, so nothing changes here. require-dev ddd-agents moves to `^0.27.0`.

## 0.8.12

- **Changed (Composer):** works beside ddd-agents 0.26 (conflict `<0.17.0 || >=0.27.0`). ddd-agents 0.26.0 adds connection widgets for mail, calendar and contacts, calendar change tools and step previews; the sandbox uses none of them, so nothing changes here. require-dev ddd-agents moves to `^0.26.0`.

## 0.8.11

- **Changed (Composer):** works beside ddd-agents 0.25 (conflict `<0.17.0 || >=0.26.0`). ddd-agents 0.25.0 adds the connection status `GRANT_REVOKED`, a main connection per agent space, capability levels as data and drive root places; the sandbox uses no connection statuses or drive roots, so nothing changes here. require-dev ddd-agents moves to `^0.25.0`.

## 0.8.10

- **Changed (Composer):** works beside ddd-agents 0.24 (conflict `<0.17.0 || >=0.25.0`). ddd-agents 0.24.0 adds the drive root kind `MY_DRIVE` and refuses whole-drive shares in the service; the sandbox uses neither, so nothing changes here. require-dev ddd-agents moves to `^0.24.0`.

## 0.8.9

- **Changed (Composer):** works beside ddd-clouddrive 0.15 (conflict `<0.11.0 || >=0.16.0`); require-dev ddd-clouddrive `^0.15.0`. The sandbox drive store uses the working copy, `findNodeByPath()` and the change feed, none of which changed with 0.15.0 (its system-folder defaults apply to listings and searches only); tested against ddd-clouddrive 0.15.0 and ddd-agents 0.23.2.

## 0.8.8

- **Changed (Composer):** works beside ddd-agents 0.23 (conflict `<0.17.0 || >=0.24.0`). ddd-agents 0.23.0 breaks only hosts that map every web icon name (new name `folder`); the sandbox maps no icons, so nothing changes here. require-dev ddd-agents moves to `^0.23.0`.

## 0.8.7

- **Changed:** works beside ddd-clouddrive 0.14 (conflict range `<0.11.0 || >=0.15.0`; require-dev on ^0.14.0). The sandbox reads no clouddrive content token, so the switch of clouddrive's links to Core's purpose tokens changes nothing here.

## 0.8.6

- **Changed (Composer):** works beside `mgamadeus/ddd-agents` 0.22 and `mgamadeus/ddd-clouddrive` 0.13 too
  (`conflict` `<0.17.0 || >=0.23.0` and `<0.11.0 || >=0.14.0`, were `>=0.22.0` and `>=0.13.0`; `suggest` names
  ddd-agents 0.17 to 0.22 and ddd-clouddrive 0.11 to 0.13; require-dev ddd-agents `^0.22.0`, was `^0.21.0`;
  require-dev ddd-clouddrive stays `^0.12.0` until ddd-clouddrive 0.13.0 is released). No code change: the sandbox
  overrides neither `AgentDriveStoresService::resolveDrivePath()` (new optional call parameter) nor
  `CloudDriveAgentDriveStoreService::addSpaceMountsOfCall()` (its mode rules now in `buildSpaceMountOfCall()`), calls
  no `ToolDefinitions::forPackages()`, and its skill files carry no `<!-- ifToolOffered -->` markers (rendered
  unchanged). A space a call names by `drivespaces/<name>/` without a mount (ddd-agents' named mounts) reaches the
  drive tools only; the shell's `drivespaces/` still holds the mounts of `findMountsOfCall()`. No runner change
  (`MINIMUM_CONTRACT_VERSION` stays 0.8.0).

## 0.8.5

- **Changed (Composer):** works beside `mgamadeus/ddd-agents` 0.21 too (`conflict` `<0.17.0 || >=0.22.0`, was
  `>=0.21.0`; require-dev `^0.21.0`; `suggest` names 0.17 to 0.21). No code change: the sandbox calls none of the
  connection APIs 0.21 changed. No runner change (`MINIMUM_CONTRACT_VERSION` stays 0.8.0).

## 0.8.4

- **Changed (Composer):** works beside `mgamadeus/ddd-agents` 0.20 too (`conflict` `<0.17.0 || >=0.21.0`, was
  `>=0.20.0`; require-dev `^0.20.0`; `suggest` names 0.17 to 0.20). No code change; the suite runs against
  ddd-agents 0.20.0. No runner change (`MINIMUM_CONTRACT_VERSION` stays 0.8.0).

## 0.8.3

- **Changed (Composer):** works beside `mgamadeus/ddd-agents` 0.18 and 0.19 too (`conflict` `<0.17.0 || >=0.20.0`,
  was `>=0.18.0`; require-dev `^0.19.0`; `suggest` names 0.17 to 0.19). No code change; the suite runs against
  ddd-agents 0.19.0. No runner change (`MINIMUM_CONTRACT_VERSION` stays 0.8.0).

## 0.8.2

- **Changed (Composer):** works beside `mgamadeus/ddd-clouddrive` 0.12 too (`conflict` `<0.11.0 || >=0.13.0`, was
  `>=0.12.0`; require-dev `^0.12.0`; `suggest` names 0.11 and 0.12). No code change; the suite runs against clouddrive 0.12.0.

## 0.8.1

Needs `mgamadeus/ddd-agents` 0.17.0 (`AgentToolCallRefusedTemporarilyException`; Composer `conflict` with ddd-agents
< 0.17.0 and >= 0.18.0). No runner change: the runner contract stays compatible with 0.8.0 runners
(`MINIMUM_CONTRACT_VERSION` 0.8.0). After the deploy run `app:mcp:clear-cache --onlyPackageCaches` (the `shell` tool
description changed; tool documentation is cached for a day under a key the text does not change).

- **Fixed: a command that ended its shell showed and kept the wrong cwd.** A command that ends with `exit` (e.g.
  `test -f a.txt || { echo "MISSING: a.txt"; exit 1; }`) leaves no status, so the runner answers the dead shell's start
  directory (`/workspace`) as cwd, although the command ran in `work/<conversation>/`. The answer said `cwd /workspace`
  while the relative paths had been looked up in the work directory, and the next command of the conversation ran in
  `/workspace`: the same relative command failed once and passed on the next call. A foreground answer with
  `shellExited` now carries the cwd the command was started in, and the conversation keeps it
  (`SandboxWorkspacesService::takeOverCwdOfAnswer()`, both the plain and the windowed exec). No runner change.
- **Changed: the `shell` tool says where the shell starts.** Its description said "Runs a bash command in the
  workspace (/workspace)", and its examples used workspace paths relative to the cwd (`ls -la out`). The shell
  starts in `work/<conversation>/`, so such a first command found nothing. The description now says: the shell starts
  in the conversation's work folder below /workspace/work/, not in /workspace; name workspace files with absolute paths
  or `cd /workspace` first. The examples use `/workspace/out`. The skill Agent.Sandbox.Shell has the same line. A host
  that overrides the skill adds it as well.
- **Fixed: a file holding only JSON failed its drive save.** The runner's uploads to the drive service (I16 / I17)
  carried no `Content-Type` (the runner sends PHP's headers as they are), so the service read the file as a JSON body:
  a file holding only `12345` or `true` answered HTTP 500 (`UPSTREAM_REFUSED HTTP 500`), every save of the workspace
  retried it. `SandboxDriveWorkspaceStoreService::buildRunnerUploadsOfStagedBlob()` now sends
  `Content-Type: application/octet-stream` (`HEADER_CONTENT_TYPE`, `UPLOAD_CONTENT_TYPE`). No runner change.
- **Fixed: one workspace that cannot be saved no longer stops the sweep.** `SandboxWorkspacesService::sweepWorkspaces()`
  ended at the first failing flush (the worker `app:agent-sandbox:sessions --sweep` exited 1 every run, no other
  workspace was flushed or released). Each workspace is now swept on its own: a failure is logged as an error and
  listed in `SandboxSweepResult::$failedLines`, the rest is flushed and released, the failed one is tried again by the
  next sweep; the command prints the failed lines and still exits 1 when there are any. `releaseIdleSessions()` (also
  used before a claim) releases the others when one fails (new optional argument `?SandboxSweepResult`).
- **Fixed: a release whose save failed forgot the session.** `releaseSession()` dropped the session from the cache
  even when the save threw, so the next claim restored the workspace without the unsaved files (they were only in the
  runner). A session is now forgotten only once it is saved, or when the runner no longer holds it; otherwise the
  error is thrown and the session stays for the next release or sweep.
- **Fixed: one file whose save fails no longer stops the commit of the others.** `commitDriveChanges()` (turn end,
  release, the CLI's `drive commit`) saved first and ran no commit at all when one path failed. The save now throws
  `SandboxDriveSaveIncompleteException` (an `InternalErrorException`, same message as before) with `failedPaths` and
  `failedLines` after every other change is saved; the commit then runs with the paths it would have taken minus the
  failed ones, and each failed path comes back in `DriveCommitResult::$refusedLines` as `<path>: not saved (<reason>);
  the file stays in the workspace and is saved again by the next call or the turn end`
  (`SandboxDriveWorkspaceStoreService::buildNotSavedLine()`): in the summary line, in the CLI's answer and in the
  turn-end note, which now names refused files with their reason. The failure is in the error log
  (`sandboxWorkspace.drive.commit … not saved, committing the other …`). When nothing is left to commit (every file
  failed) the save's error stands as before. `SandboxWorkspacesService::commitAtTurnEnd()` no longer ends at a flush
  that left paths unsaved: its commit saves again and reports them. A flush, the sweep and the release keep failing on
  such a save (the unsaved mark and the session stay), as before.

- **Changed: refusals that pass are refused for now.** The limit of running background jobs of a conversation, the
  workspace limit, the admission limit `REFUSAL_REASON_TOO_MANY_JOBS` (both transports,
  `SandboxShellMCPPackage::buildAdmissionLimitRefusal()`) and "Every shell of this workspace is busy"
  (`SandboxWorkspacesService`, before a `ConflictException`, HTTP 409, now 400) throw ddd-agents'
  `AgentToolCallRefusedTemporarilyException`: the model reads the message without the failure prefix, and the call is
  marked as refused for now. The admission refusals for the owner turn's job count and for a scheduled run stay plain
  `BadRequestException`, since they do not pass within the turn. **Requires the ddd-agents release that ships
  `AgentToolCallRefusedTemporarilyException`** (the Composer constraint is unchanged in this change). The busy text
  names no waiting time of its own any more ("run it again in a minute" is gone): the plan note of ddd-agents says
  when to run the call again.

## 0.8.0

Two independent strands: long shell commands as background jobs (PHP, beside ddd-agents 0.16) and the operation of the
sandbox service (broker, runner, deploy). The first uses the runner API as it is; the release still needs the new
runner and broker images, because the runner contract follows the 0.x minor (`SandboxRunnerContract::CONTRACT_VERSION`
and `MINIMUM_CONTRACT_VERSION` 0.8.0: `check-runner` refuses a 0.7 runner beside 0.8). Roll out runner 0.8 first, then
the broker, then the PHP release.

- **Requires `mgamadeus/ddd-agents` 0.16** for the agent part (Composer `conflict` `<0.16.0 || >=0.17.0`); without
  ddd-agents the package works as before.

### Long shell commands as background jobs

- **Added (beside ddd-agents with background jobs):** over the `service` transport a `shell` command of a root
  conversation the core admits runs with the job limits (default 600 s, at most 1800 s) and is followed for the detach
  window of the core (`AI.backgroundJobs.detachWindowSeconds`, 30 s, shared by the calls of one model step: `shell`
  waits only what the calls before it in the same step left, at least 3 s;
  `AgentBackgroundJobsService::findDetachWindowSecondsOfCall()`). Still running then, it goes on as a background job of
  kind `sandbox.exec` (reference `<sandboxId>:<execId>`) and the answer says `Still running in the background as job #N`
  with the last 2,000 characters of its output. A command that still waits for the host after its window (no live
  store, or more drive rounds than it answers) runs on as a job as well. The end comes as the core's one notification
  with exit code, run time and the output as a marked third-party passage, and the lines of the changed files and the
  reason of a failed save are marked too (`CHANGED_FILES_SOURCE`, `SAVE_FAILURE_SOURCE`), so the screening reads them;
  the workspace is saved before the report. `background: true` is followed only
  `AI.Sandbox.shell.backgroundStartWindowSeconds` (new config file `config/app/AI/Sandbox/shell.php`, 5 s, at most the
  remaining window of the step); over the `direct` transport it is read once after those seconds and registered when
  still running. A scheduled run detaches like a chat and waits for the notification before it reports (it is capped by
  `AI.backgroundJobs.scheduledRun.maxJobsPerRun` of the core); sub-agents, eval and console calls keep the foreground
  limits. A refused job or a stopped turn (`AgentRunClaimLostException`) kills the command.
- **Workspace limits:** at most "shells minus one" (2) commands run in the background per conversation and per
  workspace (the conversations of an account or space share its three shells); beyond that a long command runs in the
  foreground (`DETACHING_REFUSAL_WORKSPACE_BACKGROUND_LIMIT`, `WORKSPACE_BACKGROUND_LIMIT_TEXT`; with `background: true`
  refused, nothing run) for at most `WORKSPACE_LIMIT_FOREGROUND_TIMEOUT_SECONDS` (30 s), so the last shell stays free for
  commands that end quickly; its timeout names the limit instead of advising `background: true`. The count and the reservation are one write under the lock of the marks before the command
  starts (`SandboxWorkspacesService::reserveDetachedExecPlace()`: a place `reserved-…` that the mark takes over, given back
  when the command ends in its window, gone by itself after the window plus a minute; without a session it claims the
  session first, so the first commands of a fresh workspace count too), so conversations that start long
  commands at the same moment cannot take every shell; a mark younger than
  `SandboxDetachedExec::REGISTRATION_GRACE_SECONDS` (120 s) without a job is never dropped by another conversation. A
  limit of the conversation in the core (jobs since the owner's message, unreported jobs, a scheduled run's maximum;
  `AgentBackgroundJobAdmission::isRefusedByALimit()`) refuses an explicit background start on both transports: nothing
  runs, not even a plain runner job, and the answer is the core's refusal followed by "Nothing was run.". The text of a call that finds every shell busy names the shared
  workspace and does not suggest `stop_background_job` for other conversations' commands. A hand-over that fails after
  the exec id is known ends the command and drops its mark, keeping the original failure (a job the core stored already
  is stopped as by the agent).
- **`shell {jobId}`** accepts the job number the answers print (`12` or `#12`) and the exec id of a command that runs as
  a background job of the conversation: it answers where the job stands without asking the runner; with `killJob` it
  stops the job as the agent (`stopJobByAgent()`, no notification). A job of another conversation that shares the
  workspace is refused ("Background job %s belongs to another conversation that shares this workspace: only that
  conversation can read or stop it. Nothing was done.") and never stopped. New wording of `ShellRequestDto::$timeoutSeconds`
  (leave it out for long work; 600 s in the background; only in a sub-agent nothing moves to the background) and
  `$jobId` (job number or jobId; never to poll). The skill `Agent.Sandbox.Shell` describes the background rules, the
  workspace limit and scheduled runs ("In a scheduled run the run waits for its background commands; report only after
  their notification.").
- **New:** port `SandboxDetachableExecTransport` (served by `SandboxServiceRunnerTransportService`:
  `executeWithinWindow()`, `continueExecWithinWindow()`, `readExec()` with `paused` kept, `killExec()`),
  `SandboxExecWindowResult`, `SandboxExecView`, `SandboxDetachedExec` / `SandboxDetachedExecs` (marks beside the session
  in `sandboxWorkspace.detachedExecs.<key>`, own lock, bound to the session id; the idle release keeps a session with a
  mark until its deadline), `SandboxWorkspacesService::runShellCommandDetachable()`, `readDetachedExec()` (no claim),
  `refuseDriveRequestsOfDetachedExec()`, `killDetachedExec()`, `saveAfterDetachedExec()`, the provider
  `SandboxExecBackgroundJobProviderService` (reading from the remembered session only, 410 or a missing session →
  `LOST`; drive verbs after detaching refused with "run `drive commit` as a command of its own"; outcome with marked
  output and the save under the `sync.<key>` lock; cancel kills the exec; live line from the mark);
  `SandboxShellResultReader` reads the new answers (`KIND_JOB_DETACHED`). Value objects: `SandboxDetachedExecReference`
  (`SandboxDetachedExec::parseReference()`, `SandboxExecBackgroundJobProviderService::parseJobReference()`),
  `SandboxExecDriveRequest` / `SandboxExecDriveRequests` (`SandboxExecView::$driveRequests`, the argument of
  `refuseDriveRequestsOfDetachedExec()`), `SandboxDetachingDecision` (`SandboxShellMCPPackage::decideDetaching()`);
  helpers `SandboxExecWindowContinuation` and `SandboxExecOutputCollector` (no services).
- **Breaking (port):** `SandboxLiveWorkspaceStore::answerPausedCommand()` takes an optional `?callable $continueExec`
  (the window's continue); an implementation of the port adds the parameter.
- **Host duties:** the transports, workers and the reaper cron of ddd-agents' background jobs (`ai_background_jobs`
  carries the checks and the end of a sandbox job, which saves files: allow up to about 90 s per message). For
  hours-long commands raise `AI.backgroundJobs.maxRunSeconds`, `AI.Sandbox.runner.maxJobTimeoutSeconds` and the runner's
  per-tenant `limits.maxExecSeconds` together. A host that overrides the skill file `Agent.Sandbox.Shell` copies the new
  wording (a stale copy teaches the model to poll and to set wake-ups for a running command). Needs the ddd-agents
  release with background jobs (port `AgentBackgroundJobProviderInterface`) including `AgentBackgroundJobAdmission::isRefusedByALimit()`. Without ddd-agents the
  package behaves as before (no provider registered).
- test: database suite `integration` (`tests/Integration`, a run of its own on ddd-agents' throwaway databases and test
  support, MariaDB and PostgreSQL): the provider on the real background jobs of ddd-agents (registered through the core
  tag, admission, start under the claim, end with the provider's outcome, the one notification with the marked output
  and the screening of a flagged output).

### Sandbox service operation (broker, runner, deploy)

- **Added (broker): reload of the tenant file without a restart.** Every role compares its content (the `transfer` role
  also the drive credential files) every `BROKER_TENANTS_RELOAD_INTERVAL` (default `3s`; `0`/`off`: only on `SIGHUP`)
  and at once on `SIGHUP`, robust for the symlink swap of ConfigMap and Secret volumes (a directory mount, never
  `subPath`). Only a valid file replaces the one in force, atomically; an invalid one (or another `issuer`, or an
  unreadable drive credential) keeps it, logs once per change and counts in
  `sandbox_broker_tenant_reloads_total{result="error"}` / `sandbox_broker_tenant_file_invalid`. A revoked key answers
  `401` from the reload on; tokens already minted run until they expire; a removed tenant's sandboxes are not released
  (they end by idle timeout or lifetime).
- **Changed (deploy):** the base `deploy/k8s/broker` keeps the tenant ConfigMap's name fixed (`disableNameSuffixHash`),
  so a change of the tenant file updates it in place and no longer rolls the Deployments (with `Recreate` a 503 window).
  The first apply after the update renames the ConfigMap from its hashed name to the fixed one and rolls the broker and
  transfer Deployments once. An overlay with `behavior: replace` keeps the option.
- **Added (broker): ingress listener `BROKER_INGRESS_LISTEN`** (optional): a second api+edge listener for the ingress
  only; once set, `X-Forwarded-For` / `X-Forwarded-Proto` count only there (and from `BROKER_TRUSTED_PROXIES`, if set),
  never on the main listener, so a pod in the trusted range can no longer pass a key's `sourceRanges` with a forged
  header. The port goes into the container and the Service, the Ingress points at it, and a NetworkPolicy admits only the
  ingress controller to it (example in `broker/README.md` "Ingress listener"). Without it nothing changes.
- **Added (runner):** `/healthz` names `apiMode` (`direct` | `service` | `both`) on the data and on the internal port
  (additive).
- **Update order:** the runner image first, then the broker; both images are rebuilt for this release.
- test: the end-to-end run of the service (`runner/test/service-e2e.py` on the compose stack of `deploy/compose`) gains
  the sections `ingress` (only the second listener believes `X-Forwarded-For` / `-Proto`: a key with `sourceRanges`, the
  create answer's url) and `reload` (a removed key, a removed tenant and a refused file reach the api+edge and the
  transfer role within the interval and at once on `SIGHUP`; data tokens minted before stay valid), and `health` checks
  `apiMode`. The compose stack serves the ingress port (`SBX_IT_INGRESS_PORT`, default 18490), checks the tenant file
  every 2 s and mounts it as a folder; `sbxtool gen` writes six API keys of two tenants (one limited to a documentation
  source range, one spare key the reload section removes). Go tests of the broker for the reload and the ingress
  listener (`broker/operations_test.go`).

## 0.7.0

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

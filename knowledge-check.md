# Knowledge check 3.2.0

Version: 3.2.0
Since: v3.1.1

## Changelog entries

- fix(drive): **a shell start no longer copies a large drive whole or calls the drive per file.** A claim of a space with 896 files cost 2,055 drive calls (a blob read and a restore grant per file) and 864 downloads. Now the restore grants of a claim, a pull and a `drive get` come in one call per working copy (`SandboxDriveWorkspaceStoreService::prefetchRestoreUrls()`, `SandboxDriveWorkspaceStoreService::prefetchRequestedItems()`; the blob states come with the base map), so a first call costs about 11 drive calls plus 5 per mount whatever the number of files, a repeat without a change 2, a pull of one changed file 7. While the own files exceed the eager window (`AI.Sandbox.drive.eagerMaxFiles` 200, `eagerMaxBytes` 64 MB), only text files up to `eagerTextFileMaxBytes` (256 KiB) are copied (`SandboxDriveWorkspaceStoreService::selectLazyOwnPaths()`, `SandboxDriveWorkspaceStoreService::isEagerTextPath()`, `SandboxDriveWorkspaceStoreService::EAGER_TEXT_EXTENSIONS`); the rest goes to the runner as `lazy` (new claim and pull field: not local whatever its size, listed in `.drive-index`, fetched by `drive get <path|folder>`), and the state note says so (`SandboxDriveWorkspaceStoreService::NOT_LOCAL_FILES_LINE`). A preparation runs under a ceiling of drive calls (`AI.Sandbox.drive.maxDriveRequestsPerPreparation` 200, `SandboxDriveWorkspaceStoreService::runWithDriveRequestCeiling()`), the own drive of an agent space is remembered in the process as well. Also `SandboxDriveWorkspaceStoreService::isBlobStateRestorable()`, `SandboxDriveWorkspaceStoreService::buildPullPlanOfTargets()`. Needs ddd-clouddrive 2.3+ (and ddd-clouddrive-server 3.4+) for the single grant call, else one grant per file as before; the runner image of this release for `lazy` (an older runner copies those files as before, the store gives it no content for them). Host steps: roll out the runner image; a host that wants the whole drive copied raises the eager window. — skill `ddd-module-agent-sandbox-specialist` bullet "Lazy files of a large own drive (3.2.0)" (added in this pass) and the troubleshooting row "a `shell` start in a large own drive takes thousands of drive calls …"; README › drive store ("Large spaces are not copied whole", every new member); `config/app/AI/Sandbox/drive.php` comments; runner/README.md (`lazy` in the claim body and the own-drive rule); model side: `Agent.Sandbox.Shell` (not-local rule, added in this pass) and the state note `NOT_LOCAL_FILES_LINE`.
- docs(skills): `Agent.Sandbox.Documents` has a part for pictures made for the document (a picture set): plan and picture descriptions in one first step, then the set and the build script in ONE step (no idle waiting), the file names known from the labels (`<date> <label>.png` in the images folder the set's result names), build in `work/`, only the finished PDF to `out/`, after the set only compile, look once, answer. Host steps: none. — `config/app/AI/Skills/Agent/Sandbox/Documents.md` (the picture-set part itself); no developer skill change needed (model behaviour only).
- fix(drive): **a busy drive is a warning and a clear answer, not an error on the agent host.** A drive step that meets a busy or restarting drive service (a Core `ServiceUnavailableException` with a retry hint, as ddd-clouddrive 2.2+ sends for "no free slot" after its own wait: `SandboxDriveWorkspaceStoreService::findTransientDriveRefusal()`) is logged as a warning instead of an error, and a `drive <verb>` of the sandbox CLI answers "drive commit: the drive is busy right now (a temporary refusal); nothing was changed. Run `drive commit` again in about 5 s." (`SandboxDriveWorkspaceStoreService::buildBusyDriveRequestMessage()`) instead of "failed on the agent host". With an older ddd-clouddrive (no retry hint) nothing changes. Host steps: none. — skill `ddd-module-agent-sandbox-specialist` troubleshooting row "`shell` or a `drive <verb>` meets \"The drive is busy right now\"" (`findTransientDriveRefusal()`, `buildBusyDriveRequestMessage()`).
- docs(skills): `Agent.Sandbox.Shell` has a rule for files of the own drive that are not local: `ls` and the file tools do not see them, `.drive-index` lists them, `drive get <path|folder>` fetches what the task needs, `drive pin <folder>` keeps a folder local; never fetch the whole drive, never call a file missing before looking in `.drive-index`. Host steps: none. — `config/app/AI/Skills/Agent/Sandbox/Shell.md` (the rule itself, added in this pass); skill `ddd-module-agent-sandbox-specialist` bullet "Lazy files of a large own drive (3.2.0)".
- **Host / operator:** - **Runner image:** deploy the runner image of this release with it (`deploy/k8s/base` `newTag`); it reads the new `lazy` field of claims and pulls (no other contract change, `SandboxRunnerContract::MINIMUM_CONTRACT_VERSION` stays). An older runner ignores `lazy` and treats those files as before (due up to `thresholdBytes`), but the store never sends their content, so they stay missing: roll the runner out with the PHP side. - **Settings** in `config/app/AI/Sandbox/drive.php` (`AI.Sandbox.drive.*`; a host whose file replaces the module's keeps the defaults unless it sets them): `eagerMaxFiles` (200) and `eagerMaxBytes` (64 MB) — the eager window of the own drive; `eagerTextFileMaxBytes` (256 KiB) — the text files copied beyond it; `maxDriveRequestsPerPreparation` (200) — the drive calls of one preparation (claim, pull, `drive get`). A host that wants the whole drive copied raises the window; a lower ceiling stops a per-file loop earlier. - **The model now sees lazy files:** in a large own drive most files are not local; `ls` and the file tools do not show them. The state note says how many (`NOT_LOCAL_FILES_LINE`) and `Agent.Sandbox.Shell` tells the model to look in `.drive-index` and fetch with `drive get <path|folder>` (or `drive pin <folder>`). A host with its own copy of that skill adds the rule. - **Versions:** one grant call per working copy needs ddd-clouddrive 2.3+ and ddd-clouddrive-server 3.4+ (else one grant per file as before); the call ceiling of a preparation needs ddd-clouddrive 2.3+ as well; a server's own nginx configuration needs its 3.4.0 `rate` branch for the request-budget refusal. - **Tests:** `SandboxDriveRequestCountTest` is skipped until ddd-clouddrive 2.3.0 is installed (it needs `DriveRestoreGrants`); CI runs it once the client release is out. — CHANGELOG host / operator section (added in this pass); skill bullet "Lazy files of a large own drive (3.2.0)" (runner image, settings, versions); README › drive store; `deploy/k8s/base/kustomization.yaml` (`newTag`).

## New symbols

| Symbol | Declared in | Knowledge |
|---|---|---|
| `SandboxDriveWorkspaceStoreService::DEFAULT_EAGER_MAX_BYTES` | src/Domain/AI/Services/Sandboxes/Agents/Drive/SandboxDriveWorkspaceStoreService.php | README.md |
| `SandboxDriveWorkspaceStoreService::DEFAULT_EAGER_MAX_FILES` | src/Domain/AI/Services/Sandboxes/Agents/Drive/SandboxDriveWorkspaceStoreService.php | README.md |
| `SandboxDriveWorkspaceStoreService::DEFAULT_EAGER_TEXT_FILE_MAX_BYTES` | src/Domain/AI/Services/Sandboxes/Agents/Drive/SandboxDriveWorkspaceStoreService.php | README.md |
| `SandboxDriveWorkspaceStoreService::DEFAULT_MAX_DRIVE_REQUESTS_PER_PREPARATION` | src/Domain/AI/Services/Sandboxes/Agents/Drive/SandboxDriveWorkspaceStoreService.php | README.md |
| `SandboxDriveWorkspaceStoreService::EAGER_TEXT_EXTENSIONS` | src/Domain/AI/Services/Sandboxes/Agents/Drive/SandboxDriveWorkspaceStoreService.php | .claude/skills/ddd-module-agent-sandbox-specialist/SKILL.md |
| `SandboxDriveWorkspaceStoreService::NOT_LOCAL_FILES_LINE` | src/Domain/AI/Services/Sandboxes/Agents/Drive/SandboxDriveWorkspaceStoreService.php | .claude/skills/ddd-module-agent-sandbox-specialist/SKILL.md |
| `SandboxDriveWorkspaceStoreService::buildBusyDriveRequestMessage()` | src/Domain/AI/Services/Sandboxes/Agents/Drive/SandboxDriveWorkspaceStoreService.php | .claude/skills/ddd-module-agent-sandbox-specialist/SKILL.md |
| `SandboxDriveWorkspaceStoreService::findTransientDriveRefusal()` | src/Domain/AI/Services/Sandboxes/Agents/Drive/SandboxDriveWorkspaceStoreService.php | .claude/skills/ddd-module-agent-sandbox-specialist/SKILL.md |
| `SandboxDriveWorkspaceStoreService::isBlobStateRestorable()` | src/Domain/AI/Services/Sandboxes/Agents/Drive/SandboxDriveWorkspaceStoreService.php | README.md |
| `SandboxDriveWorkspaceStoreService::isEagerTextPath()` | src/Domain/AI/Services/Sandboxes/Agents/Drive/SandboxDriveWorkspaceStoreService.php | README.md |
| `SandboxDriveWorkspaceStoreService::selectLazyOwnPaths()` | src/Domain/AI/Services/Sandboxes/Agents/Drive/SandboxDriveWorkspaceStoreService.php | .claude/skills/ddd-module-agent-sandbox-specialist/SKILL.md |

## Knowledge pass (a fresh session, not the one that built the change)

Checked by a session that did not build the change, over `git diff v3.1.1..HEAD` (c20ec31, ef1f6f0, e3e9843),
`## Unreleased`, README, runner/README.md, `config/app/AI/Sandbox/drive.php`, the runner's Go change, the model skills
`config/app/AI/Skills/Agent/Sandbox/*.md` and the specialist skill.

- **Code against docs (checked):** defaults `eagerMaxFiles` 200, `eagerMaxBytes` 64 MB, `eagerTextFileMaxBytes`
  256 KiB, `maxDriveRequestsPerPreparation` 200 in config and the `DEFAULT_*` constants; the runner's
  `ownChangeShouldBeLocal()` keeps a `lazy` change not local unless it is below a pinned folder (claim, claim downloads
  and pulls), `drive_lazy_test.go` covers claim, `.drive-index`, `notLocalFiles` and `drive get`;
  `runWithDriveRequestCeiling()` applies the ceiling only when the client has `runWithRequestCeiling()` (ddd-clouddrive
  2.3+), so with an older client there is no ceiling (the CHANGELOG said "still under the call ceiling": corrected).
  The own drive has no FUSE: a lazy file is absent from `ls` (a mount's placeholder FUSE lists it), which the model
  could not know: the state note says so, and in this pass `Agent.Sandbox.Shell` got the rule (it named neither
  `drive get` nor `drive pin` before). PHP suite green (300 tests, 3 skipped).
- **CI note:** `SandboxDriveRequestCountTest` (`tests/Domain/Sandboxes/Drive/`) is skipped while the installed
  ddd-clouddrive has no `DriveRestoreGrants` (2.2.0); it runs once 2.3.0 is released. Named in the CHANGELOG.
- **ddd-standards:** the four new keys are settings in the package config (`AI.Sandbox.drive.*`), no env variable.
- Skills new or updated, their `description` triggers: `ddd-module-agent-sandbox-specialist` — trigger "a large drive
  starts slowly or files not local (drive get)" added; to stay at 1,021 characters "transfer budgets",
  "tenant-file reload" and "migrate-to-drive" left the description (all stay in the body) and two phrasings were
  shortened. Model skills: `Agent.Sandbox.Shell` (not-local rule), `Agent.Sandbox.Documents` (picture set, with the
  feature). No new skill.
- References and READMEs updated: README and runner/README.md (with the feature); in this pass the specialist skill's
  "Lazy files of a large own drive (3.2.0)" bullet, `Agent.Sandbox.Shell` and the CHANGELOG host / operator section
  (runner image, settings, model, versions, the skipped test).
- Stale knowledge removed (renamed or removed symbols, contradictions, packages that link here): nothing renamed or
  removed. The old bullet "`drive get <path>` fetches one file" stays true (a folder works too, named in the new
  bullet). ddd-clouddrive 2.3.0 and ddd-clouddrive-server 3.4.0 name the batch grants this release uses; consistent.
- Version fields of the release: `composer.json` `version`, `web/package.json` `version`, `web/i18n-keys.json`
  `version`, SKILL.md `metadata.version`, `SandboxRunnerContract::CONTRACT_VERSION`, `deploy/k8s/base/kustomization.yaml`
  and `deploy/k8s/broker/kustomization.yaml` `newTag`.
- Trigger questions (1–2 per feature, a fresh session picks the right skill):
  - "One shell start takes minutes in a big space." → `ddd-module-agent-sandbox-specialist` (description "a large
    drive starts slowly", troubleshooting row "a `shell` start in a large own drive …", bullet "Lazy files"); the
    eager window and `maxDriveRequestsPerPreparation`.
  - "ls doesn't show my pictures." → model: `Agent.Sandbox.Shell` (look in `.drive-index`, `drive get`); developer:
    `ddd-module-agent-sandbox-specialist` ("files not local (drive get)", bullet "Lazy files").
  - "The drive answers 429 rate." → `ddd-module-clouddrive-specialist` / `ddd-module-clouddrive-server-specialist`;
    from here the troubleshooting row names "request budget for this minute is used up".

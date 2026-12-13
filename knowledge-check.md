# Knowledge check 3.3.0

Version: 3.3.0
Since: v3.2.0

## Changelog entries

- Host / operator: **the runner image MUST be rebuilt and rolled out with this release**, else pinned mount fonts stay unmappable. — CHANGELOG › Unreleased › "Host / operator" (first bullet); skill `ddd-module-agent-sandbox-specialist` › the bullet "Pinned files of a streamed mount are real files (3.3.0 runner)"
- Host / operator: no breaking change, no new setting, right, console option, env variable, schema step or floor; `SandboxRunnerContract::MINIMUM_CONTRACT_VERSION` unchanged; rollout order PHP side, then the runner image. — CHANGELOG › Unreleased › "Host / operator" (rewritten in this pass); skill `ddd-module-agent-sandbox-specialist` › the bullet "Pinned files of a streamed mount are real files (3.3.0 runner)"
- Host / operator: `locked:` lines need the ddd-clouddrive release after 2.3.0 and ddd-clouddrive-server 3.5+. — CHANGELOG › Unreleased › "Host / operator"; skill `ddd-module-agent-sandbox-specialist` › Troubleshooting (`drive commit` answers `locked:`)
- Host / operator: `consultAdvisor` needs mgamadeus/ddd-agents 2.12+ and an advisor model; without it the old check stays. — CHANGELOG › Unreleased › "Host / operator"; the agent skill text `config/app/AI/Skills/Agent/Sandbox/Pdf.md`; ddd-agents skill `ddd-module-agents-autonomy-specialist` › delegation-and-sub-agents.md › The advisor
- fix(runner): **a pinned file of a streamed mount is a real, memory-mappable file** (`.drive-pinned/<mount>/<path>`, symlink from the placeholder FUSE). — `runner/README.md` › "Placeholder FUSE (mounts)"; skill `ddd-module-agent-sandbox-specialist` › the bullet "Pinned files of a streamed mount are real files (3.3.0 runner)" and the Troubleshooting row "typst … ignores a pinned font of a mount" (both added in this pass); the agent skill text `config/app/AI/Skills/Agent/Sandbox/Shell.md` (pin the fonts folder, added in this pass)
- feat(runner): **`drive pin` and `drive get` say where a mappable copy is** (lists `real copies (…)` and `streamed (readable, but not memory-mappable …)`, ten lines each; the copies count in the mirror budget). — `runner/README.md` › "Placeholder FUSE (mounts)" (its "count once" sentence corrected in this pass); skill `ddd-module-agent-sandbox-specialist` › the bullet on pinned files (lists and budget added in this pass) and the lazy-files bullet
- docs(shell, pdf): programs that map files need a pinned folder or a copy in `work/`; never a `--font-path` on an unpinned mount folder. — the agent skill texts `config/app/AI/Skills/Agent/Sandbox/Shell.md` and `config/app/AI/Skills/Agent/Sandbox/Pdf.md`
- feat(drive): **`drive commit` names a version above the drive's scan limit at once** (`DriveCommitResult::$lockedLines` of ddd-clouddrive, read with `property_exists()`). — skill `ddd-module-agent-sandbox-specialist` › Troubleshooting (`drive commit` answers `locked:`)
- docs(documents): pictures downscaled to their printed size; a PDF of a few pages above about 10 MB shows full-size pictures. — the agent skill text itself (`config/app/AI/Skills/Agent/Sandbox/Documents.md`)
- docs(documents): **a missing input ends a build with an error, never a placeholder**; `Agent.Sandbox.Pdf` the same for every input and `consultAdvisor` for the final look. — the agent skill texts `config/app/AI/Skills/Agent/Sandbox/Documents.md` and `config/app/AI/Skills/Agent/Sandbox/Pdf.md`
- docs(shell): fonts of a mount for `--font-path` are pinned, not only fetched (added in this pass). — `config/app/AI/Skills/Agent/Sandbox/Shell.md`
- docs(shell): a file of a mount or a lazy file is fetched with `drive get <path>` before a program reads it; where a picture set's `folder` lands. — `config/app/AI/Skills/Agent/Sandbox/Shell.md`; `drive get` in `ddd-module-agent-sandbox-specialist` › SKILL.md (files of the drive)

## New symbols

None: no public PHP symbol is new since v3.2.0 (`ddd-knowledge-check` coverage: 0). The runner's new Go names
(`DrivePinnedDir`, `DriveState.PinnedCopies`, `syncPinnedCopies`) are runner internals, documented by behaviour in
`runner/README.md`.

## Knowledge pass (a fresh session, not the one that built the change)

Checked by a session that did not build the change, over `git diff v3.2.0..HEAD` (59eeb30, f15c773, 58c3416 and
the docs commits), `## Unreleased`, the developer skill, `runner/README.md` and README.md. This pass replaces the 3.2.1 draft
(v3.2.1 was never tagged; its entries are part of this release).

- **Code against docs (checked):** `SandboxDriveWorkspaceStoreService` appends `locked: <line>` for each locked line
  of ddd-clouddrive's commit result, read with `property_exists()`, so ddd-clouddrive 2.3.0 (no such property)
  changes nothing; the turn-end save line carries it through ddd-clouddrive's `buildSummaryLine()`. Runner:
  `syncPinnedCopies()` runs after every sync (`finishSync()`), writes through `writeRootFileFrom()` (an `os.Root`,
  `O_NOFOLLOW`, temporary file then rename: an agent-planted symlink below `.drive-pinned/` cannot redirect the
  write), keeps only local, pinned, present blobs and removes the rest; the FUSE link target is relative
  (`../` × (2 + depth)) and resolves from `drivespaces/<mount>/…`; `.drive-pinned` is excluded from the own drive
  (`alwaysExcluded`) and from the manifest walk (`helperManifest()`).
- **58c3416 (pin output, budget):** `drivePathsBelow()` and `renderMappableForms()` each take the state mutex in
  turn (not nested; `applyDriveResponse()` runs without it, `SetPinned()` has released it); the lists read
  `PinnedCopies` against the entry's sha, so a stale copy is reported as streamed; `treeBytes()` counts a copy whose
  sha matches; pinned entries are never evicted (`evictionOrder()`).
- **Stale knowledge found and fixed:** `Agent.Sandbox.Shell` told the agent to `drive get` a mount font before typst
  reads it; after the runner fix a fetched (unpinned) mount file is still a FUSE file that gVisor cannot map, so the
  text now says to pin the fonts folder. The developer skill had no word on `.drive-pinned`.
- **ddd-standards:** no token, secret, setting or env variable added.
- **Code rules:** no `private` / `final`, `declare(strict_types=1)` kept; no signature of an existing public or
  protected method changed.
- **Untrusted input:** no new parser or sink; the locked lines are the drive service's own text, printed like the
  existing `refused:` lines.
- Skills new or updated, their `description` triggers: `ddd-module-agent-sandbox-specialist` — description adds
  "typst misses a mount font" (1,022 characters, YAML-validated); a body bullet and a Troubleshooting row for the
  pinned copies. The agent skills Agent.Sandbox.Documents, .Pdf, .Shell are themselves the changed knowledge. No new
  skill.
- References and READMEs updated: CHANGELOG.md (Host / operator part rewritten), `runner/README.md` (with f15c773);
  README.md needs no change (it documents the drive bridge, not the skill texts).
- Version fields of the release: `composer.json` `version`, `SandboxRunnerContract::CONTRACT_VERSION`,
  `deploy/k8s/base` `newTag`, SKILL.md `metadata.version`.
- Notes, not blocking: no unit test covers the `locked:` line (`buildCommitMessageForCli()`); the copies now count
  in the mirror budget (58c3416), but `finishSync()` runs `enforceBudget()` before `syncPinnedCopies()`, so the copies
  a sync creates are counted only from the next sync on (a large first pin may pass the budget for one cycle); a copy an
  agent deletes stays a dangling symlink until that file changes or the folder is unpinned and pinned again; the pin
  and get lists print mount paths raw (as the other drive CLI lines do); the doc comment of `renderPull()` in
  `runner/drive_pause.go` now sits above `mappableFormLinesMax`.

## Trigger questions

| Question | Skill picked |
|---|---|
| "The agent saved a 60 MB PDF and the owner never sees it; `drive commit` printed `locked:`." | `ddd-module-agent-sandbox-specialist` ("a save names failed paths" → Troubleshooting: the version above the scan limit, downscale and commit again) |
| "typst says unknown font family for the library fonts in drivespaces, but cat reads the file." | `ddd-module-agent-sandbox-specialist` ("typst misses a pinned font" → Troubleshooting: runner image of 3.3.0, pin the fonts folder) |
| "A cheap run drew grey placeholders for the missing pictures and called the PDF done — which text tells the agent not to?" | `ddd-module-agent-sandbox-specialist` (the agent skills Agent.Sandbox.Documents / Agent.Sandbox.Pdf it ships; the final look via ddd-agents' `consultAdvisor` when offered) |
| "sqlite in the sandbox fails with errno 38 on a database file of a mounted space." | `ddd-module-agent-sandbox-specialist` (pinned files of a streamed mount: `drive pin` the folder or copy to `work/`; runner 3.3.0) |
| "In which order do we roll out the sandbox release — PHP or runner first?" | `ddd-module-agent-sandbox-specialist` ("rollout order" → CHANGELOG Host / operator: the runner image must come with the release, PHP side then runner) |

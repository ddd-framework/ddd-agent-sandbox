# Knowledge check 0.4.2

Version: 0.4.2
Since: v0.4.1

## Changelog entries

- docs: runner images and tags, `drive pin` into mounted spaces, the path hint of a failed command, the file changes of a shell call and their building blocks, logo preparation; runner README names `SandboxAdministrationService`; `knowledge-check.json`, gate `check --since v0.2.13` green. — skill `ddd-module-agent-sandbox-specialist`: rows "Images" (tags, `-full`, Debian snapshot, project image), "File changes of a call", "Building blocks of the file changes", "Skills" (the Logos part of `Agent.Sandbox.Shell`), Rules (mounted spaces and `drive pin`; the cwd and the path hint), Troubleshooting (four new rows), description; `runner/README.md` › Administration; `knowledge-check.json` at the root; CI job `knowledge` in `.github/workflows/ci.yml`

## New symbols

None (documentation-only release: no file added below `src/`, no new console command).

## Knowledge pass (a fresh session, not the one that built the change)

- Checked by: a fresh session that did not write these docs; read `git diff v0.4.1..HEAD` and verified the statements
  against `src/` (`SandboxCallChangesService` keys and defaults of `AI.fileChanges`, `buildCreatedDirectoryChanges()`,
  `SandboxWorkspaceZones::buildCwdRelativePathHintLines()`, `SandboxDriveWorkspaceStoreService::completeRequestedItem()`,
  `SandboxImageConfigService`, `SandboxRunnerContract`, `Agents\Trace\SandboxTraceStepEnricherService`),
  `runner/Dockerfile` (`DEBIAN_SNAPSHOT`, `Check-Valid-Until=false`, toolkits base / full), `.github/workflows/release.yml`
  (tags `X.Y.Z` and `X.Y.Z-full`), the skills `config/app/AI/Skills/Agent/Sandbox/Shell.md` / `Documents.md`, CHANGELOG 0.4.0 / 0.4.1.
- Skills new or updated, their `description` triggers: no new skill. `ddd-module-agent-sandbox-specialist` (description
  names images base and -full, mounted spaces, drive get / drive pin, file changes of a shell call
  (`SandboxCallChangesService`, `AI.fileChanges`), and the triggers "choosing the runner image tag", "drive pin is
  refused", "a command finds no file under drivespaces/"; 983 chars, no `#`; frontmatter gained `metadata` with the
  skill version 0.4.2).
- References and READMEs updated: `runner/README.md` › Administration now names `SandboxAdministrationService` (the
  former name `AgentSandboxAdministration` no longer exists in the package or in ddd-agents).
- Stale knowledge removed: the README class name above; the "Building blocks" row names only classes that exist (the
  consistency check passes).
- Findings and fixes of this pass:
  1. Row "File changes of a call" said the trace enricher adds the file changes and reads stored steps of the old tool
     names "readFile, writeFile, editFile". The enricher adds the terminal block of a `shell` step and marks
     `writeWorkspaceFile` / `editWorkspaceFile` (and the old `writeFile`, `editFile`; there is no `readFile`) as file
     edits; the changed files are attached by the trace of ddd-agents from the recorded changes. Corrected.
  2. Row "Images" said a project image builds `FROM` the tag of `buildImageTag()`. The `FROM` tag comes from
     `renderDockerfile()` (`SandboxRunnerContract::CONTRACT_VERSION` plus `-full`); `buildImageTag()` is the project
     image's own tag `<version>-<short hash>`. Corrected.
- Trigger questions (1–2 per feature, a fresh session picks the right skill):
  1. "Which runner image do I deploy for this package version, and do I need the -full one for PPTX/PDF work?" →
     `ddd-module-agent-sandbox-specialist` (description: "images base and -full", "choosing the runner image tag"); row
     "Images", Troubleshooting "the runner image of a release is missing".
  2. "`drive pin drivespaces/library/docs` is refused as not mounted" → same skill (description: "drive pin is
     refused"); Rules (mounted spaces) and the Troubleshooting row (update runner and package to ≥ 0.4.0).
  3. "The agent's `cat drivespaces/…` fails with No such file or directory" → same skill (description: "a command finds
     no file under drivespaces/"); Rules (cwd `work/<conversation>/`, the `/workspace` hint) and Troubleshooting.
  4. "The file changes of a shell call are missing or have no diff in the trace" → same skill (description: "file
     changes of a shell call (SandboxCallChangesService, AI.fileChanges)"); rows "File changes of a call" and
     "Building blocks", Troubleshooting row on `AI.fileChanges`.
  5. "How does the agent prepare a customer logo (SVG to transparent PNG)?" → the agent skill `Agent.Sandbox.Shell`
     (its Logos part), named by the row "Skills" of `ddd-module-agent-sandbox-specialist`.

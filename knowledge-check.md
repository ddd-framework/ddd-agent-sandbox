# Knowledge check 3.4.1

Version: 3.4.1
Since: v3.4.0

## Changelog entries

- **fix: workspace pictures are read without the shared files shell.** `viewWorkspaceImages` and the workspace picture reader of `consultAdvisor` (`SandboxWorkspacePictureReaderService`) checked a picture's size with a `stat` in the file tools' shell; a `shell` or picture call of the same step holding that shell made the runner answer `SHELL_BUSY` (409), which ended as an internal error. The size now comes from the folder's listing (`SandboxWorkspacesService::findListedWorkspaceFileSize()`, the runner's `GET …/files?path=`, no shell), the bytes from the direct read; the 10 MB cap still refuses a listed picture before its bytes are read, a file the listing does not name is measured after the read. — `ddd-module-agent-sandbox-specialist` › SKILL.md (Workspaces row: `SandboxWorkspacesService::findListedWorkspaceFileSize()`, no `stat` in the shared files shell); README.md (Agent tools: the workspace picture reader reads without a shell)
- **fix: a file tool waits for its busy shell.** `readWorkspaceFile` and `searchWorkspaceFiles` still need the files shell: on `SHELL_BUSY` the command is tried again (`SandboxWorkspacesService::FILES_SHELL_BUSY_ATTEMPTS`, 0.5 s apart); still busy, the call is refused temporarily (`SandboxWorkspacesService::FILES_SHELL_BUSY_REFUSAL`: "call the tool again"), never an internal error. — `ddd-module-agent-sandbox-specialist` › SKILL.md (Workspaces row: `runFilesToolCommand()` with the three constants)
- Nothing to do: no setting, no schema step, no runner image rebuild (the listing route exists in the runner already). — CHANGELOG › Host / operator (checked: nothing below `runner/`, `broker/`, `deploy/` changed; `GET /v1/sessions/{id}/files` and the internal twin are in the runner of 3.4.0)

## New symbols

| Symbol | Declared in | Knowledge |
|---|---|---|
| `SandboxWorkspacesService::FILES_SHELL_BUSY_ATTEMPTS` | src/Domain/AI/Services/Sandboxes/SandboxWorkspacesService.php | .claude/skills/ddd-module-agent-sandbox-specialist/SKILL.md |
| `SandboxWorkspacesService::FILES_SHELL_BUSY_REFUSAL` | src/Domain/AI/Services/Sandboxes/SandboxWorkspacesService.php | .claude/skills/ddd-module-agent-sandbox-specialist/SKILL.md |
| `SandboxWorkspacesService::FILES_SHELL_BUSY_RETRY_PAUSE_MICROSECONDS` | src/Domain/AI/Services/Sandboxes/SandboxWorkspacesService.php | .claude/skills/ddd-module-agent-sandbox-specialist/SKILL.md |
| `SandboxWorkspacesService::findListedWorkspaceFileSize()` | src/Domain/AI/Services/Sandboxes/SandboxWorkspacesService.php | .claude/skills/ddd-module-agent-sandbox-specialist/SKILL.md |

## Knowledge pass (a fresh session, not the one that built the change)

Checked by a session that did not build the change, over `git diff v3.4.0..HEAD` (f65b47c), `## Unreleased`, README.md,
the developer skill and the agent skill texts, against `SandboxWorkspacesService` (`runFilesToolCommand()`,
`findListedWorkspaceFileSize()`, `readWorkspaceFileBytes()`), `SandboxWorkspacePictureReaderService`,
`SandboxShellMCPPackage::readViewableImageBytes()`, both runner transports and the runner's `listFiles` / `readFile`.

- **Version:** 3.4.1, a patch: two fixes, three public constants and one public method on an existing service.
- **No breaking change:** no public or protected signature removed or changed; `runFilesToolCommand()` may now throw
  `AgentToolCallRefusedTemporarilyException` (ddd-agents, present in every supported ddd-agents line), which the agent
  loop of ddd-agents treats as a temporary refusal. Its two callers are the file tools, which exist only beside ddd-agents.
- **Code against docs (checked):** only `SHELL_BUSY` is retried, every other runner error is thrown at once; 4 tries,
  3 pauses of 0.5 s; the listing takes the folder of the path (`''` for the root), answers the size only for an entry
  of type file, and null for a missing folder, a truncated listing that lacks the name (`ListingMaxEntries` 2000 in the
  runner), a non-file or any runner refusal. The listing runs through the runner's helper, not a shell, so a busy shell
  never blocks it. The picture reader no longer calls `runFilesToolCommand()` at all, so it cannot meet `SHELL_BUSY`.
- **Finding (bug, fixed before release): the read of an unlisted file was not bounded.** When the listing did not
  name the file (a folder of more than 2000 entries, a listing the runner refuses), `readWorkspaceFileBytes()` read the
  whole file (both transports buffer the body) before `requireViewableImageSize()` checked the 10 MB cap — up to
  `RUNNER_MAX_FILE_BYTES` (1 GiB) in PHP memory. Fixed before the tag: both picture paths take the size from
  `SandboxWorkspacesService::findWorkspaceFileSizeBeforeRead()` — the listing first; a complete listing without the
  name means no such file; only a cut listing or a refused one falls back to a `stat` in the files shell (busy retry,
  then the temporary refusal). No file is read without its size known; covered by
  `WorkspacePictureReadsWithoutTheFilesShellTest` (an unlisted file above the cap is refused and never read; no
  listing and a busy shell: refused temporarily, nothing read).
- **Runner and images:** no file below `runner/`, `broker/`, `deploy/` changed; the release workflow still builds the
  runner and broker images for the tag and checks `SandboxRunnerContract::CONTRACT_VERSION` against the version.
- **Standards:** no token, secret, setting or env variable added. **Code rules:** no `private` / `final`,
  `declare(strict_types=1)`, services fetched inline.
- **Untrusted input:** the path is still contained by the reader (`findRelativeWorkspacePath()`) before the listing;
  the folder path goes to the runner as a query value, which cleans it again (`CleanRelativePath`); the bytes are
  still checked as a raster picture before the rendition.
- Skills new or updated, their `description` triggers: no new skill; the developer skill's Workspaces row names the
  listing and the busy retry (committed with the change). Its description (1,022 characters) already routes "sessions
  are busy"; not extended.
- References and READMEs updated: SKILL.md and README.md with the change; nothing else needed.
- Stale knowledge removed (renamed or removed symbols, contradictions, packages that link here): no doc still says the
  pictures are measured with `stat` (searched SKILL.md, README.md, runner/README.md, the agent skills
  `config/app/AI/Skills/Agent/Sandbox/*.md`). ddd-agents' 2.16.0 changelog said the sandbox reader still uses the files
  shell; corrected there to "before ddd-agent-sandbox 3.4.1".
- Version fields of the release (from the 3.4.0 and 3.1.1 release commits): `composer.json` `version`,
  `web/package.json` `version`, `web/i18n-keys.json` `version`, `SandboxRunnerContract::CONTRACT_VERSION` (the release
  workflow fails without it), `newTag` in `deploy/k8s/base/kustomization.yaml` and `deploy/k8s/broker/kustomization.yaml`
  (the images are built for every tag), SKILL.md `metadata.version`, the CHANGELOG heading. The doc line of
  `AgentSandboxModule::WORKSPACE_PICTURE_READER_CLASS` names the ddd-agents contract (2.14.0) and stays.

## Trigger questions

| Question | Skill picked |
|---|---|
| "viewWorkspaceImages fails with an internal error SHELL_BUSY right after a shell call in the same step" | `ddd-module-agent-sandbox-specialist` ("sessions are busy" → Workspaces row: the size from the listing, no shell since 3.4.1) |
| "consultAdvisor cannot read the check render the shell just wrote: 409 from the runner" | `ddd-module-agent-sandbox-specialist` (Workspaces row, README Agent tools: the picture reader uses no shell) |
| "searchWorkspaceFiles answers 'file tools are busy, call the tool again' — is that an error?" | `ddd-module-agent-sandbox-specialist` (Workspaces row: `FILES_SHELL_BUSY_ATTEMPTS`, then `FILES_SHELL_BUSY_REFUSAL`, a temporary refusal) |

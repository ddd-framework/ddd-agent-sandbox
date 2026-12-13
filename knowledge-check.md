# Knowledge check 3.4.0

Version: 3.4.0
Since: v3.3.0

## Changelog entries

- Host / operator: no breaking change; no new setting, right, console option, env variable, schema step, route or floor; `SandboxRunnerContract::MINIMUM_CONTRACT_VERSION` unchanged. — CHANGELOG › Unreleased › "Host / operator" (added in this pass)
- Host / operator: **the runner image needs no rebuild** (nothing below `runner/`, `broker/`, `deploy/` changed; the skill texts are read on the PHP side, `runner/Dockerfile` copies no `config/`). — CHANGELOG › Unreleased › "Host / operator" (added in this pass)
- Host / operator: the reader works only beside mgamadeus/ddd-agents 2.14.0 or later; with an older one it is no service and `consultAdvisor` is unchanged. — CHANGELOG › Unreleased › "Host / operator" (added in this pass); README.md › the ddd-agents bullet ("workspace picture reader port")
- feat(agents): **`consultAdvisor` of ddd-agents reads check renders of the workspace** (`SandboxWorkspacePictureReaderService`, `AgentSandboxModule::WORKSPACE_PICTURE_READER_CLASS`; `work/…`, `/workspace/…`, `drive/work/…`). — README.md › the ddd-agents bullet (with 273b5a1); the class doc comment; ddd-agents' own knowledge of `consultAdvisor` and its reader port (skill Agent.Advisor, `AgentWorkspacePicturesService`)
- docs(documents): pictures the order asks for are generated (`generateImageSet`), never drawn shapes; check renders stay in `work/`, never file cards; a shown file is never deleted; the build script downscales. — the agent skill text itself (`config/app/AI/Skills/Agent/Sandbox/Documents.md`)
- docs(shell): `drive get` runs in the same shell call as the program that reads the files (`drive get <folder> && <build>`). — the agent skill text itself (`config/app/AI/Skills/Agent/Sandbox/Shell.md`)

## New symbols

- `SandboxWorkspacePictureReaderService` (with `SandboxWorkspacePictureReaderService::PATH_PREFIXES`,
  `SandboxWorkspacePictureReaderService::findWorkspacePictureForModel()`,
  `SandboxWorkspacePictureReaderService::findRelativeWorkspacePath()`) — README.md, CHANGELOG.
- `AgentSandboxModule::WORKSPACE_PICTURE_READER_CLASS` — README.md, CHANGELOG.

`ddd-knowledge-check` coverage since v3.3.0: 2 new symbols, 2 named, 0 left out, 0 not named.

## Knowledge pass (a fresh session, not the one that built the change)

Checked by a session that did not build the change, over `git diff v3.3.0..HEAD` (273b5a1, db95ce7), `## Unreleased`,
README.md, the developer skill and the agent skill texts.

- **Code against docs (checked):** the reader strips `/workspace/`, `drive/`, `./`, refuses an empty path, `..` and the
  runner's own folder (`SandboxShellMCPPackage::RUNNER_FOLDER`), returns null with the sandbox off or a missing file,
  and applies the same size and format checks and rendition as `viewWorkspaceImages` (`requireViewableImageSize()`,
  `requireViewableImageFormat()`, `SandboxImageRenditionsService::renderForViewing()`, all present in 3.3.0). It is
  gated by `getNamespacesRequiringClasses()`, so with ddd-agents 2.13.0 it is neither a service nor loaded. A null
  answer matches the port's contract in ddd-agents (next reader, then the caller's "not found").
- **Runner:** no file below `runner/`, `broker/`, `deploy/` changed; no new runner verb is used (`runFilesToolCommand()`
  with `stat`, `readWorkspaceFileBytes()` exist in 3.3.0). No image rebuild.
- **Tests:** with ddd-agents 2.13.0 (the newest on Packagist at this pass) the two reader tests skip; run once against
  the ddd-agents `main` sources (2.14.0, not yet tagged) they pass (304 tests, 0 skipped).
- **Stale knowledge found and fixed:** the Unreleased entry said "the release after 2.13.0 on": now names 2.14.0.
  Not fixed (code, outside this pass): the doc comment of `AgentSandboxModule::WORKSPACE_PICTURE_READER_CLASS` says
  "ddd-agents 2.12.1", README.md and the test comment say "the release after 2.13.0"; both should say 2.14.0.
- **ddd-standards:** no token, secret, setting or env variable added.
- **Code rules:** no `private` / `final`, `declare(strict_types=1)`; services fetched inline with `getService()`; no
  signature of an existing public or protected method changed.
- **Untrusted input:** the path is the model's text: contained by `findRelativeWorkspacePath()` and passed to the
  runner shell with `escapeshellarg()`; the bytes are checked as a raster picture before the rendition, like
  `viewWorkspaceImages`.
- Skills new or updated: no new skill. The agent skills Agent.Sandbox.Documents and .Shell are themselves the changed
  knowledge. The developer skill `ddd-module-agent-sandbox-specialist` does not name the reader yet (not blocking:
  README.md covers it; a later docs commit may add a line beside the other ddd-agents ports).
- Version fields of the release: `composer.json` `version`, SKILL.md `metadata.version`; `SandboxRunnerContract`
  and `deploy/k8s/base` `newTag` stay (no runner change).

## Trigger questions

| Question | Skill picked |
|---|---|
| "consultAdvisor answers not found for work/…/check-1.png that the shell just rendered." | `ddd-module-agent-sandbox-specialist` (README and CHANGELOG Host / operator: the reader needs ddd-agents 2.14.0+ and the sandbox enabled) |
| "The agent drew the card pictures with matplotlib shapes instead of generating them — which text says not to?" | `ddd-module-agent-sandbox-specialist` (the agent skill Agent.Sandbox.Documents it ships: generated pictures with `generateImageSet`) |
| "Do we have to rebuild the sandbox runner image for 3.4.0?" | `ddd-module-agent-sandbox-specialist` (CHANGELOG Host / operator: no, PHP and skill texts only) |

# Knowledge check 3.7.0

Version: 3.7.0
Since: v3.6.4

## Changelog entries

- **feat: the file tools name the conversation folder without its id.** `readWorkspaceFile`, `writeWorkspaceFile` and `editWorkspaceFile` take `work/conversation/<name>` (`SandboxShellMCPPackage::CONVERSATION_FOLDER_ALIAS`) and resolve it to `work/<conversationKey>/<name>` (`SandboxShellMCPPackage::resolveConversationFolderAlias()`, for a call `resolveConversationFolderAliasOfCall()`; for a shell that starts in /workspace, to /workspace); the alias alone is refused, the resolved path is checked like any path; one rule for whether a key has a folder: `SandboxWorkspacesService::hasWorkDirectoryOfConversation()`. `viewWorkspaceImages`, `searchWorkspaceFiles` and the shell do not take the alias. — `config/app/AI/Skills/Agent/Sandbox/Shell.md` (the "Paths" bullet: the alias, the real path in the answer, which tools do not take it); `Documents.md` ("Build in your conversation folder", check step 2 with the real folder name for `viewWorkspaceImages`), `Pdf.md` (step 2), `Pptx.md` (the recipe); `ddd-module-agent-sandbox-specialist` › session rule "The shell starts in `work/<conversation>/`…" (the alias, its refusals, the tools without it); the tool docblocks of `readWorkspaceFile`, `writeWorkspaceFile`, `editWorkspaceFile` and `viewWorkspaceImages` and the `path` / `paths` documentation of `ReadWorkspaceFileRequestDto`, `WriteWorkspaceFileRequestDto`, `EditWorkspaceFileRequestDto`, `ViewWorkspaceImagesRequestDto`; `tests/Presentation/SandboxShellMCPPackageTest.php`

## New symbols

| Symbol | Declared in | Knowledge |
|---|---|---|
| `SandboxShellMCPPackage::CONVERSATION_FOLDER_ALIAS` | src/Presentation/Mcp/Client/Sandbox/SandboxShellMCPPackage.php | .claude/skills/ddd-module-agent-sandbox-specialist/SKILL.md, config/app/AI/Skills/Agent/Sandbox/Shell.md |
| `SandboxShellMCPPackage::resolveConversationFolderAlias()` | src/Presentation/Mcp/Client/Sandbox/SandboxShellMCPPackage.php | .claude/skills/ddd-module-agent-sandbox-specialist/SKILL.md |
| `SandboxWorkspacesService::hasWorkDirectoryOfConversation()` | src/Domain/AI/Services/Sandboxes/SandboxWorkspacesService.php | .claude/skills/ddd-module-agent-sandbox-specialist/SKILL.md |

## Knowledge pass (a fresh session, not the one that built the change)

- Checked by: a fresh session that did not build the change. `git log v3.6.4..HEAD`: `205442d` (MCP package, service,
  test, `Shell.md`, specialist skill, CHANGELOG). Read the `## Unreleased` entry and the net diff, then the three tools
  and `normalizePath()` as a model meets them.
- Verified against code: the alias is resolved after `normalizePath()` (a leading `/workspace/` and `./` dropped,
  `..` refused), so `/workspace/work/conversation/x` works in the three tools; `buildShellFolderHint()` gives no
  hint for a resolved path (it lies in the shell's folder); the excluded segments are checked on the alias path, and
  the resolution adds only the key's segment. A key `conversation` resolves to itself. Two gaps fixed in this pass
  (code): the alias alone (`work/conversation`) resolved to the folder for a real key, so a write or edit aimed at a
  folder; it is now refused for every key with "add a file name, e.g. work/conversation/build.py". For a shell in
  /workspace, `work/conversation/external/<id>/…` resolved to `external/<id>/…` after the connected-drive check had
  run, so the copyFiles route was lost; the resolved path now runs through `normalizePath()` again. Test added
  (`testTheConversationFolderAliasOfACallNamesAFileAndIsCheckedLikeAnyPath`).
- Model's view: the tool help (docblocks, summaries) of the three tools did not mention the alias, and the `path`
  documentation of their request DTOs neither: added. The `writeWorkspaceFile` example wrote a helper script to
  `out/` (only results go there): now `work/conversation/top10.py`. The `viewWorkspaceImages` help rendered from the
  start folder with `out/report.pdf work/check` (relative to the conversation folder: neither path held) and showed
  `work/check-1.png` (a bare `work/`): now `pdftoppm … /workspace/out/report.pdf check` and
  `work/conversation-<id>/check-1.png`, with the note that this tool does not take the alias; the empty-paths error
  of that tool names `out/reports/cover.png`.
- Skills new or updated, their `description` triggers: `Agent.Sandbox.Shell` taught the alias but not that
  `viewWorkspaceImages`, `searchWorkspaceFiles` and the shell need the real name: added; it never suggests
  `/workspace/work/conversation/…` in the shell (it says "that real path"). `Documents.md`, `Pdf.md`, `Pptx.md` named
  only `work/conversation-<id>/`: the script is now written as `work/conversation/<name>`, shell commands still run
  from the start folder, and the check's `viewWorkspaceImages` names the real folder. `ddd-module-agent-sandbox-specialist`
  updated (refusals, tools without the alias); its description already routes sandbox file-tool questions here.
- References and READMEs updated: none needed. README.md names the tools only; runner/README.md and docs/ hold no
  statement on tool paths.
- Stale knowledge removed (renamed or removed symbols, contradictions, packages that link here): the three inline
  copies of the key rule (`preg_match` in `buildShellStartStateLine()`, `prepareWorkDirectory()`,
  `buildShellFolderHint()`) now call `hasWorkDirectoryOfConversation()`; no text left that names a bare `work/check`.
  CHANGELOG heading of the previous release checked: `## 3.6.4 (2026-12-21)`.
- Open, not a defect: `viewWorkspaceImages` and `searchWorkspaceFiles` could take the alias too; the skills and the
  tool help say they do not.
- Standards (`ddd-standards`): no token, signed link, secret, setting or env variable added.

## Trigger questions

A session given only the skill descriptions; the skill it picked:

| Question | Picked | Expected |
|---|---|---|
| The agent created a stray folder `work/conversation-<a location id>/` with writeWorkspaceFile before its first workspace answer; how should a model name its conversation folder in the file tools? | ddd-module-agent-sandbox-specialist | ddd-module-agent-sandbox-specialist |
| writeWorkspaceFile took `work/conversation/build.py` but viewWorkspaceImages says no file at `work/conversation/check-1.png`; which sandbox tools take the conversation folder alias? | ddd-module-agent-sandbox-specialist | ddd-module-agent-sandbox-specialist |

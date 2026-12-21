# Knowledge check 3.6.4

Version: 3.6.4
Since: v3.6.3

## Changelog entries

- **fix: the write and edit tools name the file by its absolute path.** `writeWorkspaceFile` answered `wrote work/a.py` while the shell starts in `work/<conversation>/`; a model read the path against that folder and ran `python3 /workspace/work/<conversation>/a.py`, which failed. The answers now read `wrote /workspace/work/a.py` and `edited /workspace/…` (`SandboxShellMCPPackage::buildAbsoluteWorkspacePath()`), and a file written below `work/` but outside the shell's folder gets the line `the shell starts in /workspace/work/<conversation>/, not here: name this file in the shell as /workspace/work/a.py` (`SandboxShellMCPPackage::buildShellFolderHint()`; not for a shell that starts in `/workspace`, a call without a conversation). Host: nothing to change. — `ddd-module-agent-sandbox-specialist` › session rules, the line "The shell starts in `work/<conversation>/`, workspace paths are relative to `/workspace`" (the absolute answers of `writeWorkspaceFile` / `editWorkspaceFile`, the shell-folder line and when it is left out; the exception for a shell that starts in `/workspace` added in this pass); the docblocks of `SandboxShellMCPPackage::buildAbsoluteWorkspacePath()` and `SandboxShellMCPPackage::buildShellFolderHint()`; the `shell` tool description (already told the model to name workspace files as `/workspace/<path>`); `tests/Presentation/SandboxShellMCPPackageTest.php`

## New symbols

| Symbol | Declared in | Knowledge |
|---|---|---|
| `SandboxShellMCPPackage::buildAbsoluteWorkspacePath()` | src/Presentation/Mcp/Client/Sandbox/SandboxShellMCPPackage.php | .claude/skills/ddd-module-agent-sandbox-specialist/SKILL.md |
| `SandboxShellMCPPackage::buildShellFolderHint()` | src/Presentation/Mcp/Client/Sandbox/SandboxShellMCPPackage.php | .claude/skills/ddd-module-agent-sandbox-specialist/SKILL.md |

## Knowledge pass (a fresh session, not the one that built the change)

- Checked by: a fresh session that did not build the change. `git log v3.6.3..HEAD`: `08d4e7c` fix (MCP package,
  test, skill, CHANGELOG). Read the `## Unreleased` entry and the net diff.
- Verified against code: `writeWorkspaceFile` answers `wrote /workspace/<path> · …` and adds the shell-folder line
  after it; `editWorkspaceFile` answers `edited /workspace/<path> · lines …` (no shell-folder line, as the changelog
  says). The shell's start folder comes from `SandboxWorkspacesService::prepareWorkDirectory()`: `work/<key>/` only
  for a real conversation key of `[A-Za-z0-9._-]`; a call without a conversation (`harness`) or another key starts in
  `/workspace`. The change gave those calls the line "the shell starts in /workspace/work/harness/" although their
  shell is in `/workspace`: fixed in this pass (`buildShellFolderHint()` answers null for them, test cases added).
- Skills new or updated, their `description` triggers: `ddd-module-agent-sandbox-specialist` updated with the change
  (session rule on the start folder); this pass added the exception for a shell that starts in `/workspace`. The
  description already routes "sandbox file tools" / workspace questions here; nothing added (it is near the limit).
- References and READMEs updated: none needed. README.md names the tools only; runner/README.md and docs/ describe
  no answer text of the file tools.
- Stale knowledge removed (renamed or removed symbols, contradictions, packages that link here): no text says the
  file tools answer a relative path. The tool docblocks of `writeWorkspaceFile` / `editWorkspaceFile` take paths
  relative to `/workspace` (input unchanged); the `shell` docblock already says to name workspace files as
  `/workspace/<path>`. The state note "Your shell starts in work/<conversation>/" stays relative on purpose (a
  folder, not a file to call). CHANGELOG heading of the previous release checked: `## 3.6.3 (2026-12-17)`.
- Standards (`ddd-standards`): no token, signed link, secret, setting or env variable added.

## Trigger questions

A session given only the skill descriptions; the skill it picked:

| Question | Picked | Expected |
|---|---|---|
| The agent wrote `work/a.py` with writeWorkspaceFile and then ran `python3 a.py` in the sandbox shell, which failed with "No such file"; why, and what does the tool answer tell it? | ddd-module-agent-sandbox-specialist | ddd-module-agent-sandbox-specialist |
| Why does the answer of editWorkspaceFile now say `edited /workspace/…` instead of the path the agent passed? | ddd-module-agent-sandbox-specialist | ddd-module-agent-sandbox-specialist |

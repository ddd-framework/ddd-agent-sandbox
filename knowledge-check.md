# Knowledge check 3.6.4

Version: 3.6.4
Since: v3.6.3

## Changelog entries

- **fix: the workspace skills name the conversation folder, not a bare `work/`.** `Agent.Sandbox.Shell` said "your `work/<conversation>/`" and elsewhere "stay in `work/`"; a model wrote `work/a.py` and looked for it in the shell's start folder. The skill now has a "Paths" rule after "Write": the file tools take paths relative to /workspace (or `/workspace/<path>`), not to the shell's start folder, with the example `work/conversation-<id>/build.py`, and a script names files outside that folder absolutely; every bare `work/` in `Agent.Sandbox.Shell`, `Agent.Sandbox.Documents`, `Agent.Sandbox.Pdf` and `Agent.Sandbox.Pptx` now names the conversation folder, and the commands that depended on the start folder hold from it: the check of `Documents` writes a pptx's PDF twin next to it in `out/` and an xlsx's check PDF into the conversation folder (was `--outdir work`), `Pdf` compiles from the conversation folder (`typst compile --root /workspace report.typ /workspace/out/reports/<name>.pdf`, no `cd /workspace` that would stay for the next calls) and says how a `.typ` names a kit file (`/.preload/…` from the root), `Pptx` saves to `/workspace/out/…` (was `prs.save("out/…")`). The workspace state names the folder for the file tools too ("a file of this folder: work/conversation-<id>/<name>"), and for a conversation key no work folder is made for it says "Your shell starts in /workspace" (it named a `work/<key>/` folder the shell never used). A host that overrides one of these skills compares its copy. Host: nothing else to change. — `config/app/AI/Skills/Agent/Sandbox/Shell.md` (the start-folder bullet, the new "Paths" bullet, the scratch rule, the drive-index and mount bullets, the Logos part), `Documents.md` ("Build in your conversation folder", check step 1 with the PDF twin, "Show early"), `Pdf.md` (steps 2–4), `Pptx.md` (the recipe); `ddd-module-agent-sandbox-specialist` › the "Skills" row (the conversation folder, the "Paths" bullet, commands that hold from the start folder, a host with other conversation keys overrides the skill files) and the session rule "The shell starts in `work/<conversation>/`…" (the state-note line and its `/workspace` form); `SandboxWorkspacesService::buildShellStartStateLine()` (protected, docblock); `tests/Domain/Sandboxes/SandboxWorkspacesServiceTest.php` (`testStateNoteNamesWhereTheShellStarts`)
- **fix: the write and edit tools name the file by its absolute path.** `writeWorkspaceFile` answered `wrote work/a.py` while the shell starts in `work/<conversation>/`; a model read the path against that folder and ran `python3 /workspace/work/<conversation>/a.py`, which failed. The answers now read `wrote /workspace/work/a.py` and `edited /workspace/…` (`SandboxShellMCPPackage::buildAbsoluteWorkspacePath()`), and a file written below `work/` but outside the shell's folder gets the line `the shell starts in /workspace/work/<conversation>/, not here: name this file in the shell as /workspace/work/a.py` (`SandboxShellMCPPackage::buildShellFolderHint()`; not for a shell that starts in `/workspace`, a call without a conversation). Host: nothing to change. — `ddd-module-agent-sandbox-specialist` › session rules, the line "The shell starts in `work/<conversation>/`, workspace paths are relative to `/workspace`" (the absolute answers of `writeWorkspaceFile` / `editWorkspaceFile`, the shell-folder line and when it is left out; the exception for a shell that starts in `/workspace` added in this pass); the docblocks of `SandboxShellMCPPackage::buildAbsoluteWorkspacePath()` and `SandboxShellMCPPackage::buildShellFolderHint()`; the `shell` tool description (already told the model to name workspace files as `/workspace/<path>`); `tests/Presentation/SandboxShellMCPPackageTest.php`

## New symbols

| Symbol | Declared in | Knowledge |
|---|---|---|
| `SandboxShellMCPPackage::buildAbsoluteWorkspacePath()` | src/Presentation/Mcp/Client/Sandbox/SandboxShellMCPPackage.php | .claude/skills/ddd-module-agent-sandbox-specialist/SKILL.md |
| `SandboxShellMCPPackage::buildShellFolderHint()` | src/Presentation/Mcp/Client/Sandbox/SandboxShellMCPPackage.php | .claude/skills/ddd-module-agent-sandbox-specialist/SKILL.md |

## Knowledge pass (a fresh session, not the one that built the change)

- Checked by: a fresh session that did not build the change. `git log v3.6.3..HEAD`: `08d4e7c` fix (MCP package,
  test, skill, CHANGELOG), `9c79231` (no shell-folder hint for a shell in `/workspace`), `8832ecf` (the workspace
  skill texts and the state-note line; checked by a second fresh session, notes below). Read the `## Unreleased` entry and the net diff.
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
- Second part (`8832ecf`, the skill texts): read `Shell.md`, `Documents.md`, `Pdf.md`, `Pptx.md` as the model reads
  them and checked them against the code. The start folder is `SandboxWorkspaceZones::buildWorkDirectoryOfConversation()`
  of the call's conversation key; the package's keys are `conversation-<rootConversationId>`
  (`SandboxAgentWorkspaceKeysService::buildConversationKey()`, a sub-agent works in its root's folder), a host may
  override the keys, so the skills say "the workspace state names it". Fixed in this pass: Documents' check rendered
  the pptx's PDF into the scratch folder (`--outdir .`) while Pptx and the hand-over want the PDF twin next to the
  pptx (now `--outdir /workspace/out/<folder>` for a pptx, `.` only for an xlsx's check PDF); Pdf ran
  `cd /workspace && typst …`, and the `cd` stays in the shell, so a later `python3 build.py` or `--outdir .` of
  Documents ran in /workspace (now compiled from the conversation folder with an absolute output path; the `.typ`'s
  image paths are relative to its folder, a kit file `/.preload/…` from the root); Shell's `drive get work/pics`
  example was a bare `work/` (now `inbox/<task>`, `python3`); the Paths bullet adds that the file tools take
  `/workspace/<path>` too (`normalizePath()` drops the prefix) and that a script names files outside the folder
  absolutely; long lines the change left rewrapped. Code bug found and fixed: the state note said "Your shell starts in
  work/<key>/" for a conversation key `prepareWorkDirectory()` makes no folder for (other characters than
  `[A-Za-z0-9._-]`), whose shell starts in /workspace; both note variants now use
  `buildShellStartStateLine()`, which says "Your shell starts in /workspace" for such a key (test added). The specialist
  skill's "Skills" row still said originals and working copies stay in `work/`: updated. README.md and docs/ hold no
  statement on these skill texts or the state-note wording.
- Standards (`ddd-standards`): no token, signed link, secret, setting or env variable added.

## Trigger questions

A session given only the skill descriptions; the skill it picked:

| Question | Picked | Expected |
|---|---|---|
| The agent wrote `work/a.py` with writeWorkspaceFile and then ran `python3 a.py` in the sandbox shell, which failed with "No such file"; why, and what does the tool answer tell it? | ddd-module-agent-sandbox-specialist | ddd-module-agent-sandbox-specialist |
| Why does the answer of editWorkspaceFile now say `edited /workspace/…` instead of the path the agent passed? | ddd-module-agent-sandbox-specialist | ddd-module-agent-sandbox-specialist |
| A model wrote `work/build.py` with writeWorkspaceFile and then ran `python3 build.py` in the sandbox shell, which did not find it; what do the workspace skills and the state note tell the model about paths? | ddd-module-agent-sandbox-specialist | ddd-module-agent-sandbox-specialist |
| The agent's PDF report via typst ran `cd /workspace` and afterwards its helper scripts in the conversation folder were not found; where is the Agent.Sandbox.Pdf recipe and how should it compile? | ddd-module-agent-sandbox-specialist | ddd-module-agent-sandbox-specialist |

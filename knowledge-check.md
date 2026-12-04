# Knowledge check 0.8.1

Version: 0.8.1
Since: v0.8.0

## Changelog entries

- Head of the entry: needs `mgamadeus/ddd-agents` 0.17.0 (Composer `conflict` `<0.17.0 || >=0.18.0`, require-dev and
  suggest `^0.17.0`); no runner change, `MINIMUM_CONTRACT_VERSION` stays 0.8.0; operators clear the package tool caches
  after the deploy (`app:mcp:clear-cache --onlyPackageCaches`). — CHANGELOG.md (dependency floor and operator step);
  `composer.json`.
- **Fixed: a command that ended its shell showed and kept the wrong cwd** (`SandboxWorkspacesService::takeOverCwdOfAnswer()`).
  — SKILL.md › Troubleshooting ("a relative command fails once …").
- **Changed: the `shell` tool says where the shell starts** (`work/<conversation>/`, absolute workspace paths). — agent
  skill `Agent.Sandbox.Shell` (the line "The shell starts in your `work/<conversation>/` …"); the tool description
  itself. A host that overrides the agent skill adds the line (CHANGELOG).
- **Fixed: a file holding only JSON failed its drive save** (runner uploads carry `Content-Type:
  application/octet-stream`, `SandboxDriveWorkspaceStoreService::HEADER_CONTENT_TYPE`, `UPLOAD_CONTENT_TYPE`). —
  SKILL.md › Pieces (Drive save) and `runner/README.md` (octet-stream); the constants are wire details (CHANGELOG only).
- **Fixed: one workspace that cannot be saved no longer stops the sweep** (`SandboxSweepResult::$failedLines`,
  `releaseIdleSessions(?SandboxSweepResult)`). — SKILL.md › Pieces / Troubleshooting (`failedLines`); the optional
  argument of `releaseIdleSessions()` is CHANGELOG only (no caller outside the package documented).
- **Fixed: a release whose save failed forgot the session.** — SKILL.md › Troubleshooting (unsaved paths stay for the
  next save).
- **Fixed: one file whose save fails no longer stops the commit of the others** (`SandboxDriveSaveIncompleteException`
  with `failedPaths` / `failedLines`, `buildNotSavedLine()`, `refusedLines`). — SKILL.md › Pieces (Drive save) and ›
  Troubleshooting.
- tests: `SandboxDriveCommitWithFailedSaveTest`, `SandboxShellExitCwdTest`, `SandboxSweepFailuresTest`, the wire test
  of the upload header. — test files; CHANGELOG.md only.

## New symbols

| Symbol | Declared in | Knowledge |
|---|---|---|
| `SandboxDriveSaveIncompleteException` | src/Domain/AI/Exceptions/Sandboxes/SandboxDriveSaveIncompleteException.php | .claude/skills/ddd-module-agent-sandbox-specialist/SKILL.md |

## Knowledge pass (a session that did not build the change)

- Checked by: the maintainer session, which did not build the change; read `git diff v0.8.0..HEAD` (the services,
  `SandboxSweepResult`, `SandboxSessions`, `SandboxShellMCPPackage`, the agent skill, the tests) against the CHANGELOG,
  SKILL.md, README and `runner/README.md`.
- Skills new or updated, their `description` triggers: no new skill; SKILL.md rows Drive save and three
  Troubleshooting rows (by the builder). The description is unchanged (drive store, shell and sweep are named).
- Stale knowledge removed: the CHANGELOG head now names ddd-agents 0.17 (the 0.8.0 file is superseded).
- Findings: none in code. Version: 0.8.1 (a dependency floor raise and fixes; no runner change, so the 0.x rule keeps
  0.8 runners: `CONTRACT_VERSION` 0.8.1, `MINIMUM_CONTRACT_VERSION` 0.8.0).
- Trigger questions:
  1. "The agent's drive save fails with HTTP 500 for a file that only contains a number" →
     `ddd-module-agent-sandbox-specialist`; fixed in 0.8.1 (octet-stream uploads), drive server 0.3.1 additionally
     never reads byte routes as JSON.
  2. "`app:agent-sandbox:sessions --sweep` exits 1 every minute and no workspace is released" →
     `ddd-module-agent-sandbox-specialist`; SKILL.md Troubleshooting (`failedLines`, one workspace no longer stops the
     sweep).

## Open points

None.

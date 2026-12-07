# Knowledge check 0.8.10

Version: 0.8.10
Since: v0.8.9

## Changelog entries

- **Changed (Composer): works beside ddd-agents 0.24** (`conflict` `<0.17.0 || >=0.25.0`, was `>=0.24.0`; `suggest`
  `^0.17.0` to `^0.24.0`; require-dev ddd-agents `^0.24.0`, was `^0.23.0`). No code change; ddd-agents 0.24.0 changes
  the drive roots and shares of agent connections (root kind `MY_DRIVE`, refusals of whole-drive shares), which the
  sandbox does not use. — CHANGELOG.md; `composer.json`; README.md (Agent part: 0.17.x to 0.24.x); SKILL.md (row
  Drive store: ddd-agents 0.17 to 0.24; "Long commands 0.8": Composer conflict outside 0.17.x to 0.24.x).

## New symbols

None.

## Knowledge pass (a session that did not build the change)

- Checked by: a session that did not build the change, reading `git diff` against v0.8.9 (composer.json,
  CHANGELOG.md, SKILL.md, the version fields) and grepping the repository outside vendor/ and node_modules/ (README.md,
  AGENTS.md, broker/ runner/ web/, `.claude/skills/` with its references, the agent skill files under
  `config/app/AI/Skills/`, docblocks) for the former range ("0.23", ">=0.24", "0.17") and the former version "0.8.9".
- CHANGELOG against composer.json: matches (conflict, suggest, require-dev).
- Version fields: composer.json, `SandboxRunnerContract::CONTRACT_VERSION`, `web/package.json`, `web/i18n-keys.json`
  and the skill's `metadata.version` all name 0.8.10; `MINIMUM_CONTRACT_VERSION` stays 0.8.0 (no runner change).
- Stale knowledge: two fixed — README.md named the agent part "0.17.x to 0.23.x" and SKILL.md's "Long commands 0.8"
  named the Composer conflict "outside 0.17.x to 0.23.x"; both now name 0.24.x (docs only). Left as is on purpose:
  the CHANGELOG history and "ddd-agents 0.16 or later" (the floor of background jobs, unchanged).
- Verified against the ddd-agents 0.24.0 changes (drive root kind `MY_DRIVE`, `mayShareWholeMyDriveRoot()`,
  `requireNoWholeMyDriveAmongFolderItemIds()`, `requireNoWholeAccountDriveRootForShare()`, the new optional
  `$releaseScopeBoundaries` of `releaseToAgentSpace()`, `AgentConnectionRefusedException` in place of
  `BadRequestException`, the deprecated `AdminAgentConnectionsTrait::requireNoWholeAccountDriveRoot()`, the web union
  types `AgentConnectionDriveRootRuleKind` / `AgentConnectionDriveScopeChoice`):
  - The sandbox (src/, config/, broker/, runner/, web/src/) calls, catches or extends none of them; a grep for
    `releaseToAgentSpace`, `AgentConnectionRefusedException`, `requireNoWholeAccountDriveRoot`, `MY_DRIVE`,
    `WHOLE_ACCOUNT`, `AgentConnectionDriveRoot` and `AdminAgentConnectionsTrait` finds nothing outside the CHANGELOG.
  - The only contact with agent connections is `SandboxDriveWorkspaceStoreService::isExternalDriveMount()`: an external
    drive's mount is never mirrored into the workspace, whatever its roots, so a `MY_DRIVE` root changes nothing there.
  - The web part has no screen over connections, so the widened union types need no change.
  - The suite passes against the installed vendor (ddd-agents 0.24.0, ddd-clouddrive 0.15.0): 264 tests.
- Skills new or updated, their `description` triggers: no new skill; the description names no ddd-agents range,
  triggers unchanged.
- Findings: none. Version: 0.8.10 (a widened dependency range, no code and no runner change).
- Trigger questions:
  1. "Composer refuses ddd-agents 0.24 beside ddd-agent-sandbox" → `ddd-module-agent-sandbox-specialist`; fixed in
     0.8.10, which allows 0.17 to 0.24.
  2. "Does a My Drive root of ddd-agents 0.24 reach the sandbox workspace?" → `ddd-module-agent-sandbox-specialist`
     (CHANGELOG 0.8.10); no, external drive mounts are never mirrored into the workspace, and the sandbox uses no drive
     roots or shares.

## Open points

None.

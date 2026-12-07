# Knowledge check 0.8.11

Version: 0.8.11
Since: v0.8.10

## Changelog entries

- **Changed (Composer): works beside ddd-agents 0.25** (`conflict` `<0.17.0 || >=0.26.0`, was `>=0.25.0`; `suggest`
  `^0.17.0` to `^0.25.0`; require-dev ddd-agents `^0.25.0`, was `^0.24.0`). No code change; ddd-agents 0.25.0 adds the
  connection status `GRANT_REVOKED`, a main connection per agent space, capability levels as data and the place of a
  drive root, none of which the sandbox uses. — CHANGELOG.md; `composer.json`; README.md (Agent part: 0.17.x to
  0.25.x); SKILL.md (row Drive store: ddd-agents 0.17 to 0.25; "Long commands 0.8": Composer conflict outside 0.17.x
  to 0.25.x).

## New symbols

None.

## Knowledge pass (a session that did not build the change)

- Checked by: a session that did not build the change, reading `git diff` against v0.8.10 (composer.json,
  CHANGELOG.md, README.md, SKILL.md, the version fields) and grepping the repository outside vendor/ and node_modules/
  (README.md, AGENTS.md, broker/ runner/ web/, `.claude/skills/` with its references, the agent skill files under
  `config/app/AI/Skills/`, docblocks) for the former range ("0.24", ">=0.25") and the former version "0.8.10". Hits
  only in the CHANGELOG history and the suggest list (which keeps `^0.24.0` as one of its alternatives).
- CHANGELOG against composer.json: matches (conflict, suggest, require-dev).
- Version fields: composer.json, `SandboxRunnerContract::CONTRACT_VERSION`, `web/package.json`, `web/i18n-keys.json`
  and the skill's `metadata.version` all name 0.8.11; `MINIMUM_CONTRACT_VERSION` stays 0.8.0 (no runner change).
- Stale knowledge: none left. README.md and SKILL.md (row Drive store, "Long commands 0.8") name 0.25 in this change.
  Left as is on purpose: the CHANGELOG history and "ddd-agents 0.16 or later" (the floor of background jobs,
  unchanged).
- Verified against the ddd-agents 0.25.0 changes (`AgentConnection::STATUS_GRANT_REVOKED`,
  `RECONNECT_NEEDED_STATUSES`, `needsReconnect()`, `AgentConnectionGrantRevokedException` below
  `AgentConnectionExpiredException`, the main connection of an agent space and the new optional `$agentSpaceId` of
  `resolveConnectionForCapability()`, `capabilityLevels`, `AgentConnectionDriveRootPathsService` with `path`,
  `section`, `lastCheckedAt`) and the 0.24.1 fixes (`AI.agentConnections.lockCacheGroup`,
  `AgentConnectionLockCacheService`, `AgentConnectionReadCacheService::getGeneration()` replaced by `findGeneration()`,
  the voice attach lease and the activity narrator lock):
  - The sandbox (src/, config/, broker/, runner/, web/src/) calls, catches, maps or extends none of them; a grep for
    `GRANT_REVOKED`, `STATUS_EXPIRED`, `needsReconnect`, `AgentConnectionExpiredException`, `getGeneration`,
    `AgentConnectionReadCacheService`, `lockCacheGroup`, `AgentConnection`, voice lease and activity-line classes finds
    nothing outside the CHANGELOG. The host step of 0.25.0 ("a module that maps the status") does not apply: the drive
    store maps no connection status.
  - The only contact with agent connections is `SandboxDriveWorkspaceStoreService::isExternalDriveMount()`: an external
    drive's mount is never mirrored into the workspace, whatever its status, roots or main mark.
  - The sandbox's own locks (claims and named locks of `SandboxWorkspacesService`) live in
    its own cache group `AI.Sandbox.runner.cacheGroup` (default `redis`), untouched by `lockCacheGroup`.
  - The web part has no screen over connections, so the new `AgentConnectionStatus` value needs no `Record` or `switch`
    entry there.
  - The suite passes against the installed vendor (ddd-agents 0.25.0, ddd-clouddrive 0.15.0): 264 tests, 1244
    assertions.
- Skills new or updated, their `description` triggers: no new skill; the description names no ddd-agents range,
  triggers unchanged.
- Findings: none. Version: 0.8.11 (a widened dependency range, no code and no runner change).
- Trigger questions:
  1. "Composer refuses ddd-agents 0.25 beside ddd-agent-sandbox" → `ddd-module-agent-sandbox-specialist`; fixed in
     0.8.11, which allows 0.17 to 0.25.
  2. "Does a revoked Google grant (GRANT_REVOKED) of ddd-agents 0.25 break the sandbox drive store?" →
     `ddd-module-agent-sandbox-specialist` (CHANGELOG 0.8.11); no, the sandbox reads no connection status and never
     mirrors an external drive's mount into the workspace.

## Open points

None.

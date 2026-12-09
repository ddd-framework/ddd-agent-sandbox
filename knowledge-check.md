# Knowledge check 0.8.27

Version: 0.8.27
Since: v0.8.26

## Changelog entries

- **Changed (Composer): works beside ddd-agents 0.39** — the README (agent part: 0.17.x to 0.39.x), the module skill
  (`ddd-module-agent-sandbox-specialist`: drive store row "ddd-agents 0.17 to 0.39", long commands "conflict outside
  0.17.x to 0.39.x", `metadata.version` 0.8.27) name the new range; `composer.json` conflict
  `<0.17.0 || >=0.40.0`, suggest gains `^0.39.0`, require-dev `^0.39.0`. No code change, so no other skill or
  reference changes.

## New symbols

- None (compatibility patch; no new class, command, export or public member).

## Knowledge pass (a fresh session, not the one that built the change)

Done by a session that did not build the change, against the working tree over `v0.8.26` (7 files). Nothing blocks.

- ddd-agents: the lock moved from 0.38.0 (not 0.38.3), so the whole range `v0.38.0..v0.39.0` was read (36 commits,
  20 files below `src/` and `config/`). Every PHP change is in the connections part: the team share of a
  connected-drive place follows the connection (`AgentConnectionsService`, `AgentConnectionRelease`,
  `AgentConnectionDriveReleasesService`, `AgentConnectionDrivePlaceLevelsService`, the admin drives trait and DTOs),
  inbound drops (`AgentConnectionDroppedInboundsService`, the Slack adapter) and two new commands
  (`app:agent:connections:inbound-drops`, `app:agent:connections:team-shares-follow-connection`). None of these
  classes is imported by the sandbox (`src`, `tests`, `config`, `web/src`). The surfaces the sandbox uses are
  unchanged: `MCPPackage`, `MCPController`, `ToolResult`, the drive store and Agent.Files ports, the eval participant,
  background jobs (`sandbox.exec`) and the settled-turn flush. The web changes of 0.38.1 to 0.39.0 (composer tiles,
  file viewer veil, design language per surface, drives drawer) do not concern the sandbox's web part, which does not
  depend on `@mgamadeus/ddd-agents`. Nothing to adapt.
- 0.39.0 is marked breaking (a release without `filesLevel` for a space's first root gets the connection's level; a
  level above the connection's answers 400). The sandbox makes no connection releases; its drive store only asks
  `ExternalDriveAgentStoreService::isExternalMount()` of ddd-clouddrive, unchanged.
- Stale ranges: `git grep` for `0.17 to 0.38`, `0.17.x to 0.38.x`, `0.38.x`, `0.38` and `0.8.26` outside the
  CHANGELOG, the lock and this file found only the suggest list's `^0.38.0 || ^0.39.0` (intended).
- Version fields: `composer.json`, `SandboxRunnerContract::CONTRACT_VERSION`, `web/package.json`,
  `web/i18n-keys.json` and the skill's `metadata.version` all read 0.8.27; `MINIMUM_CONTRACT_VERSION` stays 0.8.0
  (same minor, no runner change).
- Public surface: no host, persona or application name, no local path.

## Trigger questions

- "Can a host install the sandbox beside ddd-agents 0.39?" → `ddd-module-agent-sandbox-specialist` (drive store row
  and long-commands line name 0.17 to 0.39).
- "Does the sandbox's drive store need a change for team shares that follow the connection?" →
  `ddd-module-agent-sandbox-specialist` (drive store, connected-drive mounts never mirrored); the share levels
  themselves are `ddd-module-agents-tools-specialist` (agent connections).

## Runs

- `composer update mgamadeus/ddd-agents -W`: ddd-agents 0.38.0 → 0.39.0, nothing else moved.
- `vendor/bin/phpunit`: 267 tests OK, 1253 assertions (against the installed ddd-agents 0.39.0).
- web: `npm run typecheck` OK; `npm test` 12 tests, 12 pass; `npm run i18n:check` OK (138 keys).
- `ddd-knowledge-check release --since v0.8.26`: OK; coverage 0 new symbols; consistency 183 symbols, 0 findings.

## Open points

- None.

# Knowledge check 0.8.18

Version: 0.8.18
Since: v0.8.17

## Changelog entries

- **Changed (Composer): works beside ddd-agents 0.32** — the README (agent part range 0.17.x to 0.32.x) and the module
  skill (`ddd-module-agent-sandbox-specialist`: drive store row 0.17 to 0.32, long commands conflict outside 0.17.x to
  0.32.x) name the new range; `composer.json` conflict `<0.17.0 || >=0.33.0`, suggest gains `^0.32.0`, require-dev
  `^0.32.0`. No code change, so no other skill or reference changes.

## New symbols

- None (compatibility patch; no new class, command, export or public member).

## Knowledge pass (a fresh session, not the one that built the change)

Done by a session that did not build the change, against the working tree over `v0.8.17` (7 files), as an adversarial
review. Nothing blocks.

- ddd-agents 0.32.0 (CHANGELOG read in `vendor/mgamadeus/ddd-agents`): the Slack channel and people routes and screens
  (`AgentConnectionSlackWorkspaceService`, `SlackAgentConnectionAdapter`, `AgentConnectionSlackDetail`,
  `AgentConnectionsApi` hooks, context `agent-connection-slack`), inbound kind `WORKSPACE_CHANGE`, the
  `connectionsInbound` check of `app:agent:check-installation`, the direct-message space default of
  `AgentConnectionInboundService::findAgentSpaceForInboundConversation()`, the nullable `addresses` / `accountLinks` of
  `AdminAgentConnectionGetResponseDto`, the posting-use normalisation (`setBehaviourAndPostingUse()`,
  `getEffectivePostingUse()`) and `AgentConnectionOperation::$recipientLabels`. A grep of the repository (outside
  `vendor/` and `node_modules/`) finds none of these names in the sandbox's PHP, tests, skills or web part. The sandbox
  reads no connection detail and resolves no inbound conversation; its only contact with connections is the external
  drive mount check (`SandboxDriveWorkspaceStoreService::isExternalDriveMount()`, through ddd-clouddrive's
  `ExternalDriveAgentStoreService`), which 0.32.0 does not touch. The web part imports nothing from
  `@mgamadeus/ddd-agents` at runtime (`web/scripts/check-package.mjs`). No collision with a sandbox class, tool, skill
  or i18n context.
- Stale ranges: `git grep` for `0.31` and `0.8.17` outside `vendor/` and `node_modules/` finds only the historical
  suggest list in `composer.json` (`^0.31.0` stays a supported line) and the CHANGELOG history.
- Version fields: `composer.json`, `SandboxRunnerContract::CONTRACT_VERSION`, `web/package.json`,
  `web/i18n-keys.json` and the skill's `metadata.version` all read 0.8.18; `MINIMUM_CONTRACT_VERSION` stays 0.8.0
  (same minor, no runner change).
- Public surface: no host, persona or application name, no local path.

## Runs

- `vendor/bin/phpunit`: 267 tests OK, 1253 assertions (against the installed ddd-agents 0.32.0).
- `ddd-knowledge-check release --since v0.8.17`: OK; coverage 0 new symbols; consistency 183 symbols, 0 findings.

## Open points

- None.

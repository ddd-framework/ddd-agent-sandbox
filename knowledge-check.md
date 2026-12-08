# Knowledge check 0.8.21

Version: 0.8.21
Since: v0.8.20

## Changelog entries

- **Changed (Composer): works beside ddd-agents 0.35** — the README (agent part range 0.17.x to 0.35.x) and the module
  skill (`ddd-module-agent-sandbox-specialist`: drive store row 0.17 to 0.35, long commands conflict outside 0.17.x to
  0.35.x) name the new range; `composer.json` conflict `<0.17.0 || >=0.36.0`, suggest gains `^0.35.0`, require-dev
  `^0.35.0`. No code change, so no other skill or reference changes.

## New symbols

- None (compatibility patch; no new class, command, export or public member).

## Knowledge pass (a fresh session, not the one that built the change)

Done by a session that did not build the change, against the working tree over `v0.8.20` (7 files), as an adversarial
review. Nothing blocks.

- ddd-agents 0.34.1 (CHANGELOG read in `vendor/mgamadeus/ddd-agents`): the skill binding now caches per process only
  what the installation runs (`AISkill::getInstallationPackageClassesBySkillName()`, `MCPPackage::isAvailable()`);
  what an account is offered is decided per read through the new `MCPPackage::isAvailableToAuthenticatedAccount()`.
  The sandbox's only MCP package, `SandboxShellMCPPackage` (`agent.sandbox.shell`), overrides neither
  `isAvailable()` nor the new hook (it keeps the defaults: available), so nothing account-dependent is cached per
  process. Its per-account gate is the class attributes `MCPRequiresAdminWithAccessToAllResources` and
  `MCPRequiresAccountRights(SandboxAccountRights::USE_SANDBOX)`, which ddd-agents checks through the tool entitlements
  per call, not through the cached binding; unchanged by 0.34.1. A grep of `src/`, `tests/`, `web/src` and the skills
  finds no call of `getPackageClassesBySkillName`, `getInstallationPackageClassesBySkillName` or any other `AISkill`
  method. The summary fixes of 0.34.1 (fallback titles, the reaper pass,
  `app:agent:backfill-conversation-summaries`, the summary language) touch no sandbox class.
- ddd-agents 0.35.0: web-only additions (the admin settings tab of the side pane, `useAgentAdminSettings`,
  `useResizableSplit`, `AgentsCanvasLayout.showsResizeHandle`, `adminDriveOverrides` of the chat drive) plus a PHP test.
  The sandbox web part (`@mgamadeus/ddd-agent-sandbox`) depends on `@mgamadeus/ddd-admin-ui` and `@mgamadeus/ddd-web`
  only and imports nothing from `@mgamadeus/ddd-agents`; no side pane, chat or canvas part of it. Nothing to adapt.
- Stale ranges: `git grep` for `0.34.x`, `0.17 to 0.34`, `0.17.x to 0.34`, `>=0.35` and `0.8.20` outside the
  CHANGELOG and this file finds nothing; `^0.34.0` remains only in the suggest list (a supported line).
- Version fields: `composer.json`, `SandboxRunnerContract::CONTRACT_VERSION`, `web/package.json`,
  `web/i18n-keys.json` and the skill's `metadata.version` all read 0.8.21; `MINIMUM_CONTRACT_VERSION` stays 0.8.0
  (same minor, no runner change). README and skill ranges read 0.17.x to 0.35.x, matching the conflict.
- Public surface: no host, persona or application name, no local path.

## Trigger questions

- "Does the sandbox work beside ddd-agents 0.35?" → `ddd-module-agent-sandbox-specialist` (drive store row and long
  commands note name the range 0.17 to 0.35).

## Runs

- `composer update mgamadeus/ddd-agents -W`: ddd-agents 0.34.0 → 0.35.0, no other package moved.
- `vendor/bin/phpunit`: 267 tests OK, 1253 assertions (against the installed ddd-agents 0.35.0).
- web: `npm run typecheck` OK; `npm test` 12 tests, 12 pass; `npm run i18n:check` OK (138 keys).
- `ddd-knowledge-check release --since v0.8.20`: OK; coverage 0 new symbols; consistency 183 symbols, 0 findings.

## Open points

- None.

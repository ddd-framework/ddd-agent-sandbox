# Knowledge check 0.8.25

Version: 0.8.25
Since: v0.8.24

## Changelog entries

- **Changed (Composer): works beside ddd-agents 0.38** — the README (agent part beside ddd-agents 0.17.x to 0.38.x)
  and the module skill (`ddd-module-agent-sandbox-specialist`: drive store row "ddd-agents 0.17 to 0.38", long
  commands "conflict outside 0.17.x to 0.38.x") name the new range; `composer.json` conflict `<0.17.0 || >=0.39.0`,
  suggest gains `^0.38.0`, require-dev `^0.38.0`. No code change, so no other skill or reference changes.

## New symbols

- None (compatibility patch; no new class, command, export or public member).

## Knowledge pass (a fresh session, not the one that built the change)

Done by a session that did not build the change, against the working tree over `v0.8.24` (7 files). Nothing blocks.

- ddd-agents 0.38.0 (CHANGELOG read in `vendor/mgamadeus/ddd-agents`; PHP diff of the ddd-agents repository
  `v0.37.0..v0.38.0` over `src/`, 7 files):
  - A READ connected-drive place refuses a person's writes (`AgentConnectionOperationsService::runPersonStep()`,
    `AgentConnectionPlaceReadOnlyException`, `AgentConnectionDrivePlaceLevelsService`): the sandbox calls neither
    `runPersonStep()` nor any connection service (grep of `src/`, `tests/` and `web/src` finds none), its web part has
    no drive write action, and its drive store skips connected-drive mounts
    (`SandboxDriveWorkspaceStoreService::isExternalDriveMount()`). Nothing to adapt.
  - A store's own outward-write decision is kept (`AgentDriveStoresService::applyOutwardWriteConsentDecision()` skips a
    mount whose `AgentDriveMount::$isOutwardWriteConsentRequired` is already set): the sandbox never sets that flag and
    builds no `AgentDriveMount` for the registry. Its claim mode (`buildEffectiveMountMode()`, which turns a READ_WRITE
    shared space into WRITE_WITH_CONSENT for `drive status`) and `SPACE.md` read only `DriveSpaceMount::$mode`; the
    change concerns connected-drive places (ddd-clouddrive's `ExternalDriveAgentStoreService` sets false), which the
    sandbox does not mount. Nothing to adapt.
- Stale ranges: `git grep` for `0.37.x`, `0.17 to 0.37`, `0.17.x to 0.37`, `>=0.38` and `0.8.24` outside the
  CHANGELOG, the lock and this file found none (docblocks included).
- Version fields: `composer.json`, `SandboxRunnerContract::CONTRACT_VERSION`, `web/package.json`,
  `web/i18n-keys.json` and the skill's `metadata.version` all read 0.8.25; `MINIMUM_CONTRACT_VERSION` stays 0.8.0
  (same minor, no runner change). README and skill ranges read 0.17 to 0.38, matching the conflict.
- Public surface: no host, persona or application name, no local path.

## Trigger questions

- "Can a host run the sandbox beside ddd-agents 0.38?" → `ddd-module-agent-sandbox-specialist` (drive store row and
  long-commands rule name 0.17 to 0.38).
- "Does a read-only connected-drive place change what the sandbox may write?" → `ddd-module-agent-sandbox-specialist`
  (connected drives are never mirrored into /workspace; copyFiles into the own drive).

## Runs

- `composer update mgamadeus/ddd-agents -W`: ddd-agents 0.37.0 → 0.38.0, no other package moved.
- `vendor/bin/phpunit`: 267 tests OK, 1253 assertions (against the installed ddd-agents 0.38.0).
- web: `npm run typecheck` OK; `npm test` 12 tests, 12 pass; `npm run i18n:check` OK (138 keys).
- `ddd-knowledge-check release --since v0.8.24`: OK; coverage 0 new symbols; consistency 183 symbols, 0 findings.

## Open points

- None.

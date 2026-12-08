# Knowledge check 0.8.26

Version: 0.8.26
Since: v0.8.25

## Changelog entries

- **Changed (Composer): works beside ddd-clouddrive 0.17** — the README (agent part and "Drive store": ^0.11 to
  ^0.17), the module skill (`ddd-module-agent-sandbox-specialist`: description "ddd-clouddrive 0.11-0.17", drive store
  row "ddd-clouddrive 0.11 to 0.17") and the `SandboxDriveWorkspaceStoreService` docblock name the new range;
  `composer.json` conflict `<0.11.0 || >=0.18.0`, suggest gains `^0.17.0`, require-dev `^0.17.0`. No code change, so
  no other skill or reference changes.

## New symbols

- None (compatibility patch; no new class, command, export or public member).

## Knowledge pass (a fresh session, not the one that built the change)

Done by a session that did not build the change, against the working tree over `v0.8.25` (8 files). Nothing blocks.

- ddd-clouddrive 0.17.0 (CHANGELOG and the repository diff `v0.16.1..v0.17.0`, 24 files): only `web/` (the
  `DriveFolder` card's own stylesheet `./styles.css`, partial canvas registration `registerCloudDriveCanvases({ kinds,
  widgets, storeOpener })`, facts of old `DriveFolder` blocks), docs, the skill and the version field. No file below
  `src/` or `config/` changed. The sandbox's web part does not depend on `@mgamadeus/ddd-clouddrive` (no import in
  `web/src`, not in `web/package.json`), so the required stylesheet import of 0.17.0 does not concern it. Nothing to
  adapt.
- The lock moved from ddd-clouddrive 0.16.0, so `v0.16.0..v0.16.1` was read as well: PHP changes only in the
  connected-drive (External) classes. The sandbox uses only `ExternalDriveAgentStoreService::isExternalMount()`
  (`SandboxDriveWorkspaceStoreService::isExternalDriveMount()`), which is unchanged; the new members
  (`findReadOnlyPlaceItemIdsOfSpace()`, `findReadOnlyPlaceItemIds()`) are not called by the sandbox. Nothing to adapt.
- Stale ranges: `git grep` for `0.11-0.16`, `0.11 to 0.16`, `^0.16 (` and `0.8.25` outside the CHANGELOG, the lock
  and this file found none (docblocks included); the remaining "0.16" mentions name ddd-agents 0.16 (long commands)
  or a runner Python pin.
- Version fields: `composer.json`, `SandboxRunnerContract::CONTRACT_VERSION`, `web/package.json`,
  `web/i18n-keys.json` and the skill's `metadata.version` all read 0.8.26; `MINIMUM_CONTRACT_VERSION` stays 0.8.0
  (same minor, no runner change).
- Public surface: no host, persona or application name, no local path.

## Trigger questions

- "Can a host run the sandbox's drive store beside ddd-clouddrive 0.17?" → `ddd-module-agent-sandbox-specialist`
  (description and drive store row name 0.11 to 0.17).
- "Does the sandbox admin screen need the new `@mgamadeus/ddd-clouddrive/styles.css` import?" →
  `ddd-module-agent-sandbox-specialist` (the sandbox's web part builds on admin-ui blocks, not on the drive's canvas);
  the import itself is `ddd-module-clouddrive-specialist`.

## Runs

- `composer update mgamadeus/ddd-clouddrive -W`: ddd-clouddrive 0.16.0 → 0.17.0, masterminds/html5 2.12.0 → 2.13.0.
- `vendor/bin/phpunit`: 267 tests OK, 1253 assertions (against the installed ddd-clouddrive 0.17.0).
- web: `npm run typecheck` OK; `npm test` 12 tests, 12 pass; `npm run i18n:check` OK (138 keys).
- `ddd-knowledge-check release --since v0.8.25`: OK; coverage 0 new symbols; consistency 183 symbols, 0 findings.

## Open points

- None.

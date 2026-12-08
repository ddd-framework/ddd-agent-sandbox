# Knowledge check 0.8.24

Version: 0.8.24
Since: v0.8.23

## Changelog entries

- **Changed (Composer): works beside ddd-clouddrive 0.16** — the README (drive store beside ddd-clouddrive ^0.11 to
  ^0.16, twice) and the module skill (`ddd-module-agent-sandbox-specialist`: description "ddd-clouddrive 0.11-0.16",
  drive store row 0.11 to 0.16) name the new range; `composer.json` conflict `<0.11.0 || >=0.17.0`, suggest gains
  `^0.16.0`, require-dev `^0.16.0`. No code change, so no other skill or reference changes.

## New symbols

- None (compatibility patch; no new class, command, export or public member).

## Knowledge pass (a fresh session, not the one that built the change)

Done by a session that did not build the change, against the working tree over `v0.8.23` (8 files). Nothing blocks.

- ddd-clouddrive 0.16.0 (CHANGELOG read in `vendor/mgamadeus/ddd-clouddrive`; PHP diff of the ddd-clouddrive
  repository `v0.15.10..v0.16.0` over `src/` and `config/`):
  - Writable connected-drive mounts by place level (`ExternalDriveAgentStoreService::buildMountModeOfFilesLevel()`,
    `createFolderInMount()`, `renameItemInMount()`, `moveItemInMount()`, `trashItemInMount()`): the sandbox drive
    store never mirrors a connected drive. Its own mounts come from `DriveSpaceMountResolverService::findMountsOfAgentSpace()`
    (unchanged; own drive and library); the mounts of the call (`CloudDriveAgentDriveStoreService::findMountsOfCall()`)
    are used only for the state-note line and every external one is skipped by
    `SandboxDriveWorkspaceStoreService::isExternalDriveMount()` (`ExternalDriveAgentStoreService::isExternalMount()`,
    unchanged: space key prefix). The mount mode now varies, but the sandbox reads no mode of an external mount, and
    its texts (state line, `SandboxWorkspaceZones` route text, skill) say "not in /workspace, copy into the own drive",
    never "read-only", so they stay true. Nothing to adapt.
  - `DriveFolder` widget facts, `driveNodeId` nullable, `showDriveFolder` over connected drives, folder canvas options
    (`registerCloudDriveCanvases({ folderCanvasBody, renderFolderThumbnailRow })`): the sandbox writes and reads no
    `DriveFolder` widget (grep of `src/`, `tests/` and `web/src` finds none) and its web part imports nothing from
    `@mgamadeus/ddd-clouddrive`. Nothing to adapt.
  - `copyFromDrive` (`ExternalDriveAdminService::copyDriveNodesIntoFolder()`): an admin route of the drive screen; the
    sandbox uses no external admin service. Nothing to adapt.
  - Classes the drive store calls (`DriveWorkingCopiesService`, `DriveSpacesService`, `DriveNodesService`,
    `DriveVersionsService`, `DriveCallContextsService`, `DriveSpaceMountResolverService`, working-copy and staged-upload
    entities, `DriveSpaceMount`, `DriveSpace`): not changed between 0.15.10 and 0.16.0 except a docblock of
    `DriveSpace::EXTERNAL_SPACE_KIND` and two comment/message lines of `CloudDriveAgentDriveStoreService`
    (`findMountsOfCall()` comment, the `saveDriveFiles()` refusal for an external target, which the sandbox never
    calls with one).
- Stale ranges: `git grep` for `0.11-0.15`, `0.11 to 0.15`, `^0.15 (`, `0.15.x`, `>=0.16` and `0.8.23` outside the
  CHANGELOG, the lock and this file found one leftover, the class docblock of `SandboxDriveWorkspaceStoreService`
  ("ddd-clouddrive 0.11 to 0.15"); fixed to 0.16 in this pass. Now none.
- Version fields: `composer.json`, `SandboxRunnerContract::CONTRACT_VERSION`, `web/package.json`,
  `web/i18n-keys.json` and the skill's `metadata.version` all read 0.8.24; `MINIMUM_CONTRACT_VERSION` stays 0.8.0
  (same minor, no runner change). README and skill ranges read 0.11 to 0.16, matching the conflict.
- Public surface: no host, persona or application name, no local path.

## Trigger questions

- "Can a host run the sandbox's drive store beside ddd-clouddrive 0.16?" → `ddd-module-agent-sandbox-specialist`
  (description and drive store row name 0.11 to 0.16).
- "A connected drive is writable now; does the sandbox see it in /workspace?" → `ddd-module-agent-sandbox-specialist`
  (connected drives are never mirrored; copyFiles into the own drive).

## Runs

- `composer update mgamadeus/ddd-clouddrive -W`: ddd-clouddrive 0.15.0 → 0.16.0, no other package moved
  (ddd 3.63.2, ddd-agents 0.37.0).
- `vendor/bin/phpunit`: 267 tests OK, 1253 assertions; `--filter Drive`: 53 tests OK, 301 assertions (against the
  installed ddd-clouddrive 0.16.0).
- web: `npm run typecheck` OK; `npm test` 12 tests, 12 pass; `npm run i18n:check` OK (138 keys).
- `ddd-knowledge-check release --since v0.8.23`: OK; coverage 0 new symbols; consistency 183 symbols, 0 findings.

## Open points

- Optional, not needed for this release: with a writable connected drive the state-note line
  (`SandboxDriveWorkspaceStoreService::buildExternalDrivesStateLine()`) names only the way in (copyFiles into
  `inbox/<task>`); it could also name the way out (a result of the sandbox copied into the connected drive with
  copyFiles, under the place's level), which ddd-clouddrive's own place line already tells the model.

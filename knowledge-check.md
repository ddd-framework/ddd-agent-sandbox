# Knowledge check 0.8.23

Version: 0.8.23
Since: v0.8.22

## Changelog entries

- **Changed (Composer): works beside ddd-agents 0.37** — the README (agent part range 0.17.x to 0.37.x) and the module
  skill (`ddd-module-agent-sandbox-specialist`: drive store row 0.17 to 0.37, long commands conflict outside 0.17.x to
  0.37.x) name the new range; `composer.json` conflict `<0.17.0 || >=0.38.0`, suggest gains `^0.37.0`, require-dev
  `^0.37.0`. No code change, so no other skill or reference changes.

## New symbols

- None (compatibility patch; no new class, command, export or public member).

## Knowledge pass (a fresh session, not the one that built the change)

Done by a session that did not build the change, against the working tree over `v0.8.22` (7 files). Nothing blocks.

- ddd-agents 0.37.0 (CHANGELOG read in `vendor/mgamadeus/ddd-agents`; PHP diff of the ddd-agents repository
  `v0.36.1..v0.37.0` over `src/` and `config/`: one docblock in `AttachedFilesConversationWidget::$files`):
  - File viewer (`FileViewer`, `openFileViewerOverPage`), one viewer for `ImageGallery` / `DriveFiles`, the picture
    block of attached files (`AttachedFilesStrip`, `AttachedFilesGallery`, `AttachedFileTile`,
    `AttachedFilesComposerTiles`, `data-agents-design-language`), `downloadFile` / `showFileInFiles` hooks,
    `ConversationMessageUser.messageId`, drive file canvas restore: web-only. The sandbox web part
    (`@mgamadeus/ddd-agent-sandbox`) peers on `@mgamadeus/ddd-admin-ui`, `@mgamadeus/ddd-web`, `lucide-react` and React
    only and imports nothing from `@mgamadeus/ddd-agents`; a grep of `web/src` finds none of these names. Nothing to
    adapt.
  - New icon names `chevronLeft`, `zoomIn`, `zoomOut` (breaking for an exhaustive host `Icon` map): the sandbox has no
    `AgentsIconName` map (its icons come from `lucide-react`). Nothing to adapt; the host duty is ddd-agents'.
  - New roles `--agents-viewer-veil`, `--agents-accent-on-dark`, `--agents-file-viewer-layer`: the sandbox web part uses
    no `--agents-*` role. Nothing to adapt.
  - `AttachedFile` `size` / `modifiedAt`: web block fields, kept as written by the server; the sandbox writes and reads
    no `AttachedFiles` widget (grep of `src/` and `tests/` for `AttachedFiles` finds nothing). Nothing to adapt.
- Stale ranges: `git grep` for `0.36.x`, `0.17 to 0.36`, `0.17.x to 0.36`, `>=0.37` and `0.8.22` outside the
  CHANGELOG, the lock and this file finds nothing; `^0.36.0` remains only in the suggest list (a supported line).
- Version fields: `composer.json`, `SandboxRunnerContract::CONTRACT_VERSION`, `web/package.json`,
  `web/i18n-keys.json` and the skill's `metadata.version` all read 0.8.23; `MINIMUM_CONTRACT_VERSION` stays 0.8.0
  (same minor, no runner change). README and skill ranges read 0.17.x to 0.37.x, matching the conflict.
- Public surface: no host, persona or application name, no local path.

## Trigger questions

- "Does the sandbox work beside ddd-agents 0.37?" → `ddd-module-agent-sandbox-specialist` (drive store row and long
  commands note name the range 0.17 to 0.37).

## Runs

- `composer update mgamadeus/ddd-agents -W`: ddd-agents 0.36.0 → 0.37.0, no other package moved.
- `vendor/bin/phpunit`: 267 tests OK, 1253 assertions (against the installed ddd-agents 0.37.0).
- web: `npm run typecheck` OK; `npm test` 12 tests, 12 pass; `npm run i18n:check` OK (138 keys).
- `ddd-knowledge-check release --since v0.8.22`: OK; coverage 0 new symbols; consistency 183 symbols, 0 findings.

## Open points

- None.

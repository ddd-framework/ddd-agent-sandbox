# Knowledge check 0.8.40

Version: 0.8.40
Since: v0.8.39

## Changelog entries

- fix(drive): a pull never moves the own drive's cursor past a new file whose content has not come in. Before, only a version whose change carried the state `STAGED` or `PENDING` held the cursor; a fresh download whose blob was still `UPLOADING`, or whose change carried no state, went out without content and was acknowledged. The runner records a new path only with its content, so `drive get` answered `no drive file at this path` and `drive pull` `already up to date` until the file's next version. The wait covers `UPLOADING` too (`SandboxDriveWorkspaceStoreService::BLOB_STATES_CONTENT_STILL_COMING`), and any change sent without a URL holds the cursor unless its blob is blocked, failed or purged (`SandboxDriveWorkspaceStoreService::isBlobContentStillComing()`). The runner is unchanged. — README › "Drive store", the bullet "Pull"; SKILL.md › troubleshooting row "a fresh download is not there yet for `drive get`" (this pass).

## New symbols

| Symbol | Declared in | Knowledge |
|---|---|---|
| `SandboxDriveWorkspaceStoreService::BLOB_STATES_CONTENT_STILL_COMING` | src/Domain/AI/Services/Sandboxes/Agents/Drive/SandboxDriveWorkspaceStoreService.php | README.md |

## Knowledge pass (a fresh session, not the one that built the change)

Done by a session that did not build the change, over `git diff v0.8.39` and the `## Unreleased` entry.

- Skills new or updated, their `description` triggers: no new skill, no description change; the description already
  routes "drive changes miss the sandbox". SKILL.md gets a troubleshooting row for a fresh download missing in
  `drive get` and a pull that sends the same changes again (this pass).
- References and READMEs updated: README "Pull" bullet (with the change).
- Stale knowledge removed: none found; no text said only `STAGED` / `PENDING` hold the cursor outside the changelog.
- `ddd-standards` / untrusted input: no token, link, secret, env variable or setting; the restore URL still comes only
  for released or scan-failed content (and the own staged / `work/` cases), so no unscanned content reaches the sandbox.
- Version fields: not bumped in this pass (`composer.json`, `SandboxRunnerContract::CONTRACT_VERSION`,
  `web/package.json`, `web/i18n-keys.json`, SKILL.md `metadata.version` still 0.8.39); the release bumps all of them.
- Trigger questions (fresh-session choice: `ddd-module-agent-sandbox-specialist`):
  - "The agent downloaded a logo, but `drive get .agent/web/…/logo.svg` says no drive file at this path" → the
    troubleshooting row and README "Pull".
  - "Why does every pull send the same change again?" → same row.

## Review findings

- (a) FIXED before the tag (was blocking): the cursor could be held forever. A blob that stays `UPLOADING` for good (a crashed upload or copy whose
  version already references it) is never released: the server sweep skips every blob a version references
  (ddd-clouddrive-server `DriveMaintenanceService::sweepBlobs()`), and nothing moves an expired `UPLOADING` blob on.
  In the pull, `isBlobScanStuck()` only ends the wait, the change is still held
  (src/Domain/AI/Services/Sandboxes/Agents/Drive/SandboxDriveWorkspaceStoreService.php:861-862), and the post-loop
  check holds it again for any existing blob not blocked / failed / purging
  (src/Domain/AI/Services/Sandboxes/Agents/Drive/SandboxDriveWorkspaceStoreService.php:871-872, :889). The hold is
  per working copy (`buildAcknowledgedCursor()`), so every later change is sent again at every pull, and past
  `MAX_PULL_PAGES` × `DriveWorkingCopiesService::MAX_CHANGES_PER_PAGE` later changes the newest are never read.
  Fix built as proposed (`isBlobContentStillComing()` answers false for an `UPLOADING` blob past its expiry; the stuck
  branch holds only while the content can still come; test case "uploading past its expiry: never comes in"). Proposal was: an `UPLOADING` blob past its `DriveBlob::$expiresAt` (the drive's
  `unfinishedUploadExpiryHours`, after which the server refuses to resume it) never comes in, so
  `isBlobContentStillComing()` answers false for it, and the stuck branch at :861 sets
  `$this->isChangeHeldBack = $this->isBlobContentStillComing((int)$changedFile->driveBlobId)` instead of `true`;
  plus a case "uploading, expired → cursor passes" in
  `SandboxDriveWorkspaceStoreTest::testANewFileWhoseContentIsStillComingHoldsTheCursorWhateverItsState`.
  The same unbounded hold existed before for a `STAGED` / `PENDING` scan that never ends; this change extends it to
  `UPLOADING` and to every change sent without a URL.
- Minor: a version whose state lookup answers nothing skips the wait loop and its stuck check, and is held by
  `isBlobContentStillComing()` alone (no bound at all for that path).
- (d) Untrusted content: unchanged (no URL for unscanned content of others).
- (e) No object list on the public surface: `BLOB_STATES_CONTENT_STILL_COMING` is a `string[]` of states.

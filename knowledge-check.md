# Knowledge check 1.0.1

Version: 1.0.1
Since: v1.0.0

## Changelog entries

- **fix(drive): a file a tool saves into the own drive in this turn reaches `drive get` and `drive pull`**
  (`SandboxDriveWorkspaceStoreService::applyReleasedFactsOfVersion()`, `SandboxDriveWorkspaceStoreService::isContentHash()`)
  — README › "Drive store", bullet "Pull" (the feed's sha256 only at the release, facts read again from the version,
  a change without a hash holds the cursor, writers other than the runner write without the working copy's key);
  `ddd-module-agent-sandbox-specialist` SKILL.md troubleshooting rows "a file the server stored is not in the session"
  and "a file saved in this turn".
- **fix(runner): `drive get` names the accepted argument forms and, for an unknown `drive/<id>`, `drive pull`** —
  `ddd-module-agent-sandbox-specialist` SKILL.md, the bullet on mounted spaces and `drive get` (added in this pass).

## New symbols

| Symbol | Declared in | Knowledge |
|---|---|---|
| `SandboxDriveWorkspaceStoreService::isContentHash()` | src/Domain/AI/Services/Sandboxes/Agents/Drive/SandboxDriveWorkspaceStoreService.php | README.md, CHANGELOG.md |

`applyReleasedFactsOfVersion()` is protected (an override point), named in README and SKILL.md.

## Knowledge pass (a fresh session, not the one that built the change)

Done by a session that did not build the change, over `git diff v1.0.0..HEAD` and `## Unreleased`.

- **Verification in code:**
  - No content without its scan: `buildRestoreUrl()` still allows only RELEASED or SCAN_FAILED blobs (own drive: also
    the working copy's own staged blob and pending scratch of `work/`, unchanged); `applyReleasedFactsOfVersion()`
    changes the facts only for a RELEASED or SCAN_FAILED version, and the URL is built after it against the blob's
    own state. A pending `work/` scratch change without a hash now gets no URL sent either (held until its release):
    the safe direction.
  - Hold of a change without a hash: only while `isBlobContentStillComing()` (unchanged); the 0.8.40 expiry bound
    (an UPLOADING blob past `DriveBlob::$expiresAt`) and blocked, failed, purged blobs let the cursor pass. A change
    without a blob is skipped without a hold, as before.
  - Runner: `GOOS=linux go vet ./...` and `GOOS=linux go test -c` green; the new test ran green in a Linux container.
- **Gates:** PHP suite 280 tests green; `ddd-knowledge-check release --since v1.0.0` green with the version set to
  1.0.1 for the run.
- **Skills new or updated, their `description` triggers:** `ddd-module-agent-sandbox-specialist` — body only (the
  `drive get` forms); the existing trigger "drive changes miss the sandbox" covers the fix. No new skill.
- **References and READMEs updated:** SKILL.md bullet on `drive get` (argument forms, unknown reference → `drive
  pull`).
- **Stale knowledge removed:** no doc quoted the old runner message; no renamed or removed symbol. ddd-agents'
  reference on imports (`DriveImportOptions::$workingCopyKey` picks the working copy to pull) still holds.
- **ddd-standards:** no own token or link format; restore URLs stay the drive's grants.
- **Trigger questions:**
  - "The agent downloaded a file with the browser and right after that `drive get` says no drive file at this path —
    why?" → `ddd-module-agent-sandbox-specialist` (troubleshooting row "a file saved in this turn").
  - "`drive get drive/24513` fails in the sandbox shell, what forms does it take?" →
    `ddd-module-agent-sandbox-specialist` (the `drive get` bullet).

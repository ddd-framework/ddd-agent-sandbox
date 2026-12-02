# Knowledge check 0.6.0

Version: 0.6.0
Since: v0.5.1

## Changelog entries

- **Breaking: the drive store runs on ddd-clouddrive 0.10**, with the rollout order (runner image 0.6.0 before or with
  the PHP; `MINIMUM_CONTRACT_VERSION` 0.6.0; transfer proxy to the drive service; ddd-clouddrive's own upgrade) —
  README › "Drive store" (intro, "Rollout order") and › "Runner contract"; skill `ddd-module-agent-sandbox-specialist`:
  rows "Drive store", "Runner contract", Troubleshooting rows "restores fail with 403 …" and "`contract … does not
  serve this package`"; AGENTS.md › Rules ("runner first, then PHP")
- Drive calls as the operator's USER call context (`runAsOperator()`, host's `DriveCallContextProvider`), own lookups
  SYSTEM `sandbox`, seed SYSTEM `sandbox-library-seed` (`buildLibraryScopeKeys()`), migration SYSTEM
  `sandbox-migration` — README › "Drive store" › "Rights" and "Preload"; skill rows "Drive calls" and "Drive store"
- Saving through `stageChanges()` → runner PUT with `X-Drive-Token` → `DriveWorkingCopiesService::completeStagedBlob()`
  — README › "Drive store" › "After a call"; skill row "Drive save"; runner/README › "Transfers" and the
  `POST …/drive/upload` row
- Restore URLs with `#driveToken=<token>`, stream reads by `readRestoreBlob()`, migration by `putStagedBlob()` —
  README › "Drive store" › "Claim"; skill row "Drive restore"; runner/README › "Transfers" and § Protocol (drive mode)
- Pull waits by version state, call-change text by ids — internal behaviour, no host-facing knowledge change (README
  › "Pull" still holds: waits 30 s, else holds back)
- A save never loses other paths to one failure (chunks of `MAX_STAGED_CHANGES`, per-path refusal, blob-id tracking)
  — README › "Drive store" › "After a call" and "Failed paths"; skill row "Drive save" and Troubleshooting row "a save
  ends with an error naming some paths"
- Refusals with their code (`describeDriveRefusal()`) — README › "Failed paths"; skill row "Drive save" and the
  Troubleshooting row
- `SandboxDriveStagingResult` instead of an out-parameter; `buildPartEtagList()` returns `ObjectStorageUploadedParts`
  — README › "After a call"; skill row "Drive save"
- Runner: `reasonCode` of a refused PUT, `describeUploadFailure()` — runner/README `POST …/drive/upload` row; README
  › "Failed paths"; skill row "Drive save" and Troubleshooting row
- Scratch lookup: only `DriveServiceNotFoundException` means "no scratch drive" — CHANGELOG only (internal error
  handling; README › "Which keys" unchanged)
- Migration: `failed: <reason>`, run goes on, exit 1 — README › "Moving existing workspaces"; skill Commands row
  `migrate-to-drive` and Troubleshooting row "`app:agent-sandbox:migrate-to-drive` exits 1"
- `logError()` without `error_log()` fallback — CHANGELOG only (internal)
- Runner protocol (`#driveToken=` → `X-Drive-Token`, part `etag` from JSON) — runner/README › "Transfers" and the
  upload row
- Transfer proxy forwards only to `/drive-content/workingCopies/*` with the host's credential — README › Installation
  step 9; runner/README › "Transfers"; skill Troubleshooting row "restores or uploads `UPSTREAM_REFUSED` 401/403"
- Tests: suite inside a host's `vendor/`, bootstrap isolation (`APP_PREFIX`, `APP_ROOT_DIR`, `CACHE_*`) — README ›
  "Development"

## New symbols

| Symbol | Declared in | Knowledge |
|---|---|---|
| `SandboxDriveStagingResult` | src/Domain/AI/Entities/Sandboxes/Drive/SandboxDriveStagingResult.php | README.md › Drive store; skill `ddd-module-agent-sandbox-specialist` row "Drive save" |

## Knowledge pass (a fresh session, not the one that built the change)

- Checked by: a fresh session that did not build the change; read `git log` / `git diff v0.5.1..HEAD` and checked the
  statements against `SandboxDriveWorkspaceStoreService` (`runAsOperator()`, `buildOperatorCallContext()`,
  `stageChangesInChunks()`, `describeUploadFailure()`, `describeDriveRefusal()`, `buildPartEtagList()`,
  `findScratchDriveSpaceId()`), `SandboxDriveLibrarySeedService`, `SandboxDriveMigrationService`,
  `SandboxDriveStagingResult`, `runner/drive_transfer.go` and `tests/bootstrap.php`; symbol existence checked against
  ddd-clouddrive 0.10.
- Skills new or updated, their `description` triggers: no new skill. `ddd-module-agent-sandbox-specialist` updated:
  rows "Drive store", "Drive calls", "Drive save", "Drive restore"; description now names "drive store on
  ddd-clouddrive 0.10", "operator call context", "X-Drive-Token" and the triggers "rollout order", "restores answer
  403", "a save names failed paths (FOLDER_TRASHED, UPLOAD_COMPLETED)", "migrate-to-drive fails" (1020 characters,
  quoted, no '#').
- References and READMEs updated: README › Drive store (rollout order, Rights, After a call, Failed paths, Preload,
  migration), › Runner contract (protocol minors: runner first), › Development; runner/README (upload row: `url`,
  `X-Drive-Token`, `reasonCode`, `etag`; "a runner below 0.6.0"); CHANGELOG Unreleased (upgrade steps in order). web/
  unchanged in this release, web/README needs no change. AGENTS.md already states "runner first, then PHP".
- Stale knowledge removed: the internal route labels of the drive service (I8, I14, I16–I19, K1, K5, D4, D5) in
  README, skill and CHANGELOG replaced by plain names and client methods; runner/README "`headers`: exactly the
  signed ones" (presigned URLs are gone); the merged Troubleshooting row split into the runner-version case and the
  proxy case; the two separate test entries of the CHANGELOG merged.
- Findings and fixes of this pass:
  1. Nothing told a host that the PHP needs runner 0.6.0 first: added to CHANGELOG (step 1), README › Drive store and
     › Runner contract, skill Troubleshooting.
  2. Per-path failures, reason codes and the migration's exit code were in the CHANGELOG only: now in README and the
     skill.
  3. The skill frontmatter `metadata.version` still reads 0.5.1; it is set at release with the other version fields.
  4. The local `vendor/` of the checkout still holds ddd-clouddrive 0.9.0, so `check` there reports
     `DriveCallContextProvider` as declared by no code; against ddd-clouddrive 0.10 the check is OK (release
     ddd-clouddrive 0.10 first, then `composer update`).
- Trigger questions (1–2 per feature, a fresh session picks the right skill):
  1. "After updating ddd-agent-sandbox every restore in the sandbox fails with 403" → `ddd-module-agent-sandbox-specialist`
     (description: "restores answer 403 (… rollout order)"); Troubleshooting: deploy runner image 0.6.0 first.
  2. "In which order do I roll out the sandbox runner and the PHP package for 0.6.0?" → same skill ("choosing the
     runner image tag or rollout order"); README › Drive store › Rollout order.
  3. "The sandbox save says `[FOLDER_TRASHED]` for one file, are the others lost?" → same skill ("a save names failed
     paths"); row "Drive save" and Troubleshooting: only that path stays unsaved.
  4. "`migrate-to-drive` exits 1, what happened?" → same skill ("migrate-to-drive fails"); Troubleshooting row.
  5. "Which rights do the sandbox's drive calls run with on ddd-clouddrive 0.10?" → same skill ("operator call
     context"); row "Drive calls".

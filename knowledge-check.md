# Knowledge check 3.1.0

Version: 3.1.0
Since: v3.0.2

## Changelog entries

- feat(agents): **a card for the results committed at the turn's end.** After the turn-end commit of a drive workspace, the committed files of `out/` (not removed) go to ddd-agents' `AgentTurnDeliverablesService::showFilesCommittedAtTurnEnd()` as `drive/<node id>` references of the store `clouddrive`: every file no `DriveFiles` card of the turn showed gets one card written by the platform, after a normal end and a budget close alike (a reply that ended at its step limit could no longer call `showFiles`). New: `SandboxTurnEndCommit`, `SandboxWorkspacesService::commitAtTurnEndReportingResultFiles()`, `SandboxDriveWorkspaceStoreService::commitAtTurnEndReportingResultFiles()` and `::findResultFileReferencesOfCommit()`, `SandboxSettledTurnFlushListener::showResultFilesCommittedAtTurnEnd()`; `commitAtTurnEnd()` is unchanged (it answers the summary line). Works with ddd-agents 1.x / 2.x: before ddd-agents 2.9 the service does not exist and nothing is shown (checked by class and method). Host steps: none; the card needs ddd-agents 2.9 or later. — skill `ddd-module-agent-sandbox-specialist` › drive store
  paragraph "Deliverables at the turn end" (and its description trigger "out/ files get no card"); `composer.json`
  `suggest` of `mgamadeus/ddd-agents` names the card from 2.9.

## New symbols

| Symbol | Declared in | Knowledge |
|---|---|---|
| `SandboxDriveWorkspaceStoreService::commitAtTurnEndReportingResultFiles()` | src/Domain/AI/Services/Sandboxes/Agents/Drive/SandboxDriveWorkspaceStoreService.php | .claude/skills/ddd-module-agent-sandbox-specialist/SKILL.md |
| `SandboxDriveWorkspaceStoreService::findResultFileReferencesOfCommit()` | src/Domain/AI/Services/Sandboxes/Agents/Drive/SandboxDriveWorkspaceStoreService.php | .claude/skills/ddd-module-agent-sandbox-specialist/SKILL.md |
| `SandboxSettledTurnFlushListener::SHOW_FILES_COMMITTED_AT_TURN_END_METHOD` | src/Domain/AI/Services/Sandboxes/Agents/SandboxSettledTurnFlushListener.php | .claude/skills/ddd-module-agent-sandbox-specialist/SKILL.md |
| `SandboxSettledTurnFlushListener::showResultFilesCommittedAtTurnEnd()` | src/Domain/AI/Services/Sandboxes/Agents/SandboxSettledTurnFlushListener.php | .claude/skills/ddd-module-agent-sandbox-specialist/SKILL.md |
| `SandboxTurnEndCommit` | src/Domain/AI/Entities/Sandboxes/SandboxTurnEndCommit.php | .claude/skills/ddd-module-agent-sandbox-specialist/SKILL.md |
| `SandboxWorkspacesService::commitAtTurnEndReportingResultFiles()` | src/Domain/AI/Services/Sandboxes/SandboxWorkspacesService.php | .claude/skills/ddd-module-agent-sandbox-specialist/SKILL.md |

## Knowledge pass (a fresh session, not the one that built the change)

Checked by a session that did not build the change, over `git diff v3.0.2..HEAD`, `## Unreleased` and the skill.

- **Code against docs (checked):** `SandboxSettledTurnFlushListener` now calls
  `SandboxWorkspacesService::commitAtTurnEndReportingResultFiles()`; a drive store answers
  `SandboxDriveWorkspaceStoreService::commitAtTurnEndReportingResultFiles()`, any other live store is wrapped with
  `SandboxTurnEndCommit::ofSummaryLine()` (no files). `findResultFileReferencesOfCommit()` keeps committed files that
  are not removed, not system files, carry a node id and lie in zone `out` (`SandboxWorkspaceZones::findZoneOfPath()`:
  `work/`, root, `lib/`, `NOTES.md`, `inbox/` excluded), as `drive/<node id>` (`CloudDriveFileSourceService::SOURCE_NAME`),
  deduplicated, in commit order; the store name is `CloudDriveAgentDriveStoreService::STORE_NAME` (`clouddrive`).
  `commitAtTurnEnd()` on both services keeps its signature and returns the summary line. The listener calls the
  deliverables service only when `SandboxTurnEndCommit::hasResultFiles()`, the class exists and the method
  `showFilesCommittedAtTurnEnd` exists; a throw is logged to the timing logger, never rethrown. The call matches the
  signature of ddd-agents 2.9.0 (`showFilesCommittedAtTurnEnd(AIConversation, string $storeName, array $fileReferences,
  ?string $title = null)`); that method returns null for a sub-agent conversation. Changelog agrees with the code.
  `vendor/bin/phpunit`: 295 tests OK (the new `SandboxTurnEndDeliverablesCardTest` and drive-store tests included).
- **Fixed in this pass:** the skill paragraph now says that a sub-agent conversation gets no card (its parent shows
  what it delivers) and that files saved outside `out/` get none; the description gained the trigger "out/ files get
  no card" (shortened elsewhere: 1,019 characters, no unquoted `#`).
- **ddd-standards:** no own token, HMAC format, secret, setting or env variable.
- **Runner contract:** no runner or protocol change: `SandboxRunnerContract::MINIMUM_CONTRACT_VERSION` stays 0.8.0;
  `SandboxRunnerContract::CONTRACT_VERSION` follows the package version (3.1.0) at the release.
- Version fields of the release: `composer.json`, `web/package.json`, `web/i18n-keys.json`, SKILL.md
  `metadata.version`, `SandboxRunnerContract::CONTRACT_VERSION`, `deploy/k8s/base/kustomization.yaml` and
  `deploy/k8s/broker/kustomization.yaml` `newTag`.
- Skills new or updated, their `description` triggers: `ddd-module-agent-sandbox-specialist` (paragraph "Deliverables
  at the turn end", trigger "out/ files get no card"). No new skill. The card itself (`DriveFiles`, reason
  `turnEndDeliverables`) is documented by ddd-agents 2.9.
- References and READMEs updated: CHANGELOG.md, `composer.json` `suggest`. The runner README is unaffected (no runner
  change).
- Stale knowledge removed: none found; no doc said the turn-end commit returns only a string or that a reply must call
  `showFiles` itself for the turn's results.

## Trigger questions

| Question | Skill picked |
|---|---|
| "The agent saved a PDF in the sandbox, the drive shows it, but no card appeared in the chat. Why?" | `ddd-module-agent-sandbox-specialist` (trigger "out/ files get no card"; paragraph "Deliverables at the turn end": only `out/`, ddd-agents 2.9+, no card for a sub-agent or a file a card already showed) |
| "A reply ran out of steps before it could call showFiles: does the user still see the files the sandbox produced?" | `ddd-module-agent-sandbox-specialist` (same paragraph: the platform card after a normal end and a budget close alike) |

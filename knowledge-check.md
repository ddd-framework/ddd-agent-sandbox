# Knowledge check 0.8.22

Version: 0.8.22
Since: v0.8.21

## Changelog entries

- **Changed (Composer): works beside ddd-agents 0.36** — the README (agent part range 0.17.x to 0.36.x) and the module
  skill (`ddd-module-agent-sandbox-specialist`: drive store row 0.17 to 0.36, long commands conflict outside 0.17.x to
  0.36.x) name the new range; `composer.json` conflict `<0.17.0 || >=0.37.0`, suggest gains `^0.36.0`, require-dev
  `^0.36.0`. No code change, so no other skill or reference changes.

## New symbols

- None (compatibility patch; no new class, command, export or public member).

## Knowledge pass (a fresh session, not the one that built the change)

Done by a session that did not build the change, against the working tree over `v0.8.21` (7 files), as an adversarial
review. Nothing blocks.

- ddd-agents 0.36.0 (CHANGELOG read in `vendor/mgamadeus/ddd-agents`):
  - FILES level per place of a connected drive (`AgentConnectionDriveRoot::findEffectiveFilesLevelUnder()`, enforced in
    `AgentConnectionOperationsService::runOutwardStep()`; the host note says a drive store writing through a mount of a
    connected drive honours it only through that step). The sandbox never writes a connected drive: its mounts are
    skipped (`SandboxDriveWorkspaceStoreService::isExternalDriveMount()`), its files reach the workspace only as copies
    made by `copyFiles` into the own drive, and the shell writes no mounted space (`MODE_READ_WRITE` /
    `MODE_WRITE_WITH_CONSENT` lines say "only through the drive tools"). A grep of `src/`, `tests/`, `web/src` and the
    skills finds no `AgentConnectionDriveRoot`, `filesLevel` or `runOutwardStep`. Nothing to adapt.
  - Phone layout (`AgentsEnvironment.phoneLayout`, `AgentSheet`, `AgentSidePaneSheet`, canvas on a phone) and compact
    bound controls (`AgentsControlSize`): web-only. The sandbox web part (`@mgamadeus/ddd-agent-sandbox`) peers on
    `@mgamadeus/ddd-admin-ui` and `@mgamadeus/ddd-web` only and imports nothing from `@mgamadeus/ddd-agents`; no chat,
    sheet, canvas or bound control of it. Nothing to adapt.
  - 0.35.1 (`ResizableSplitHandle.testId`, `storageKey` of `useResizableSplit`): web-only, unused here.
- ddd-agents 0.36.1 (committed in the ddd-agents repository, not yet tagged; read from its CHANGELOG and diff over
  0.36.0): step confirmations — `AgentStepConfirmationsService` becomes a turn-start listener (`beforeTurnStarts()`)
  that tells expired steps in one signal (`StepConfirmationConversationSignalSource::STEP_CONFIRMATIONS_ENDED`),
  `OwnerConsentVerdict::CALL_AGAIN_WHILE_WAITING_TEXT`, and no second widget for a repeat in the same owner turn. A grep
  of the sandbox for `OwnerConsent`, `StepConfirmation`, `beforeTurnStarts`, `ConversationSignalSource`,
  `MCPToolRequiresOwnerConfirmation` and `withBundleKey` finds nothing: the shell tools ask no consent and store no step.
  The sandbox's only signal-source use (`AIConversationMessage::SIGNAL_SOURCE_BACKGROUND_JOB_ENDED`, an integration
  test) is unchanged. `vendor/bin/phpunit` also passes with the 0.36.1 sources copied into vendor (then restored). The
  conflict `<0.17.0 || >=0.37.0` admits 0.36.1. Nothing to adapt.
- Stale ranges: `git grep` for `0.35.x`, `0.17 to 0.35`, `0.17.x to 0.35`, `>=0.36` and `0.8.21` outside the
  CHANGELOG and this file finds nothing; `^0.35.0` remains only in the suggest list (a supported line).
- Version fields: `composer.json`, `SandboxRunnerContract::CONTRACT_VERSION`, `web/package.json`,
  `web/i18n-keys.json` and the skill's `metadata.version` all read 0.8.22; `MINIMUM_CONTRACT_VERSION` stays 0.8.0
  (same minor, no runner change). README and skill ranges read 0.17.x to 0.36.x, matching the conflict.
- Public surface: no host, persona or application name, no local path.

## Trigger questions

- "Does the sandbox work beside ddd-agents 0.36?" → `ddd-module-agent-sandbox-specialist` (drive store row and long
  commands note name the range 0.17 to 0.36).

## Runs

- `composer update mgamadeus/ddd-agents -W`: ddd-agents 0.35.0 → 0.36.0, no other package moved (0.36.1 not yet on
  Packagist).
- `vendor/bin/phpunit`: 267 tests OK, 1253 assertions (against the installed ddd-agents 0.36.0; the same against the
  0.36.1 sources).
- web: `npm run typecheck` OK; `npm test` 12 tests, 12 pass; `npm run i18n:check` OK (138 keys).
- `ddd-knowledge-check release --since v0.8.21`: OK; coverage 0 new symbols; consistency 183 symbols, 0 findings.

## Open points

- None.

# Knowledge check 0.8.12

Version: 0.8.12
Since: v0.8.11

## Changelog entries

- **Changed (Composer): works beside ddd-agents 0.26** (`conflict` `<0.17.0 || >=0.27.0`, was `>=0.26.0`; `suggest`
  `^0.17.0` to `^0.26.0`; require-dev ddd-agents `^0.26.0`, was `^0.25.0`). No code change; ddd-agents 0.26.0 adds
  connection widgets for mail, calendar and contacts, calendar change tools, proposal widgets and typed step previews,
  none of which the sandbox uses. — CHANGELOG.md; `composer.json`; README.md (Agent part: 0.17.x to 0.26.x); SKILL.md
  (row Drive store: ddd-agents 0.17 to 0.26; "Long commands 0.8": Composer conflict outside 0.17.x to 0.26.x).

## New symbols

None.

## Knowledge pass (a session that did not build the change)

- Checked by: a session that did not build the change, reading `git diff` against v0.8.11 (composer.json,
  CHANGELOG.md, README.md, SKILL.md, the version fields) and grepping the repository outside vendor/ and node_modules/
  (README.md, AGENTS.md, broker/ runner/ web/, `.claude/skills/` with its references, the agent skill files under
  `config/app/AI/Skills/`, docblocks, tests) for the former range ("0.25", ">=0.26") and the former version "0.8.11".
  Hits only in the CHANGELOG history and the suggest list (which keeps `^0.25.0` as one of its alternatives); the other
  "0.25" hits are unrelated (a tool version in runner/README.md, a retry pause in a test comment).
- CHANGELOG against composer.json: matches (conflict, suggest, require-dev).
- Version fields: composer.json, `SandboxRunnerContract::CONTRACT_VERSION`, `web/package.json`, `web/i18n-keys.json`
  and the skill's `metadata.version` all name 0.8.12; `MINIMUM_CONTRACT_VERSION` stays 0.8.0 (no runner change).
- Stale knowledge: none left. README.md and SKILL.md (row Drive store, "Long commands 0.8") name 0.26 in this change.
  Left as is on purpose: the CHANGELOG history and "ddd-agents 0.16 or later" (the floor of background jobs,
  unchanged).
- Verified against the ddd-agents 0.26.0 changes and its host steps:
  - Host step 6 (a host's own `CalendarAgentConnectionAdapter` implements `getCalendarEvent()`,
    `updateCalendarEvent()`, `cancelCalendarEvent()`): does not apply. The sandbox implements no calendar adapter and
    no connection adapter of any capability; a grep of src/, config/, broker/, runner/, web/src/ and tests/ for
    `CalendarAgentConnectionAdapter`, `AgentConnection*` and "calendar" finds nothing.
  - Host steps 1, 2, 4, 5 and 7 (widget wire names, English plurals, `AgentConversationConnectionsTrait`, API client
    regeneration, conversation client binding): do not apply. The web part depends on `@mgamadeus/ddd-admin-ui` and
    `@mgamadeus/ddd-web` only, keeps no map of agent widget types and no conversation client; the PHP part writes no
    widget (`ConversationWidget`, `StepProposalConversationWidget`, `ConnectionSnapshotConversationWidget` not used).
  - Host step 3 (pending contact and calendar steps asked again): no sandbox step is a contact or calendar step.
  - Step confirmations and previews (`AgentStepPreview`, `DRIVE_ITEM_CHANGE`, `AgentConnectionDriveStepsService`,
    `OwnerConsentRequest::withStepProposalWidget()`): the sandbox creates no step confirmation; it never writes a
    connected drive (`SandboxDriveWorkspaceStoreService::isExternalDriveMount()`: an external drive's mount is never
    mirrored into the workspace), so the drive change preview never runs for it.
  - Activity lines (`AgentActivityLinesService::acquireNarratorLock()`) and the Agent.UI counter
    (`AgentUIMCPPackage::readCounterOfUserTurn()` now `getCounter()`): the sandbox extends neither. Its own locks
    (`SandboxWorkspacesService`, claims and named locks) live in its cache group `AI.Sandbox.runner.cacheGroup`
    (default `redis`); with Core 3.61.0 a group that cannot hold locks throws from `acquireLock()` instead of answering
    "busy", which is a Core change and needs no sandbox code.
  - The extension points the sandbox implements (`AgentEvalWorkspaceParticipant`,
    `AIConversationSettledOwnerTurnListener`, `AgentBackgroundJobProvider`, `AgentTraceStepEnricher`,
    `AgentFeatureTableCondition`) are unchanged between ddd-agents v0.25.0 and v0.26.0; the only change in
    `MCPToolExecutorService` (reading rule on the owner-confirmation refusal of an untrusted tool) is internal.
  - The suite passes against the installed vendor (ddd 3.61.0, ddd-agents 0.26.0, ddd-clouddrive 0.15.0): 264 tests,
    1244 assertions.
- Skills new or updated, their `description` triggers: no new skill; the description names no ddd-agents range,
  triggers unchanged.
- Findings: none. Version: 0.8.12 (a widened dependency range, no code and no runner change).
- Trigger questions:
  1. "Composer refuses ddd-agents 0.26 beside ddd-agent-sandbox" → `ddd-module-agent-sandbox-specialist`; fixed in
     0.8.12, which allows 0.17 to 0.26.
  2. "Does the sandbox need the new calendar adapter methods of ddd-agents 0.26?" →
     `ddd-module-agent-sandbox-specialist` (CHANGELOG 0.8.12); no, the sandbox implements no connection adapter and
     shows no connection widget or step proposal.

## Open points

None.

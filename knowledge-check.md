# Knowledge check 0.8.15

Version: 0.8.15
Since: v0.8.14

## Changelog entries

- **Changed (Composer): works beside ddd-agents 0.29** (`conflict` `<0.17.0 || >=0.30.0`, was `>=0.29.0`; `suggest`
  `^0.17.0` to `^0.29.0`; require-dev ddd-agents `^0.29.0`, was `^0.28.0`). No code change; ddd-agents 0.29.0 adds the
  chat-window parts in `@mgamadeus/ddd-agents/chat` (and `AgentContextDialog` / `AgentContextPanels` in `./admin`), the
  route `AgentConversationModelChangeTrait` and `modelName` on conversation reads, none of which the sandbox relies on.
  — CHANGELOG.md; `composer.json`; README.md (Agent part: 0.17.x to 0.29.x); SKILL.md (row Drive store: ddd-agents 0.17
  to 0.29; "Long commands 0.8": Composer conflict outside 0.17.x to 0.29.x).

## New symbols

None.

## Knowledge pass (a session that did not build the change)

- Checked by: a session that did not build the change, reading `git diff` against v0.8.14 (composer.json,
  CHANGELOG.md, README.md, SKILL.md, the version fields) and grepping the repository outside vendor/ and node_modules/
  (README.md, AGENTS.md, broker/ runner/ web/, `.claude/skills/` with its references, the agent skill files under
  `config/app/AI/Skills/`, docblocks, tests) for the former range ("0.28") and the former version "0.8.14". Hits only
  in the CHANGELOG history, the suggest list (which keeps `^0.28.0` as one of its alternatives) and
  `web/pnpm-lock.yaml` (esbuild 0.28.2, unrelated).
- CHANGELOG against composer.json: matches (conflict, suggest, require-dev).
- Version fields: composer.json, `SandboxRunnerContract::CONTRACT_VERSION`, `web/package.json`, `web/i18n-keys.json`
  and the skill's `metadata.version` all name 0.8.15; `MINIMUM_CONTRACT_VERSION` stays 0.8.0 (no runner change).
- Stale knowledge: none left. README.md and SKILL.md (row Drive store, "Long commands 0.8") name 0.29 in this change.
  Left as is on purpose: the CHANGELOG history and "ddd-agents 0.16 or later" (the floor of background jobs,
  unchanged).
- Verified against the ddd-agents 0.29.0 changes and its host steps:
  - Chat-window parts (`AgentModelPicker`, `useLatestContextFill`, `AgentContextFillRing`, `AgentContextDialog`,
    `AgentContextPanels`, the side-pane parts, `TraceViewModeMenu`, the composer attach parts,
    `canSeeAgentDebugParts`): a grep of src/, config/, tests/, broker/, runner/ and web/ finds none of them. The web
    part imports nothing from `@mgamadeus/ddd-agents` (`web/scripts/check-package.mjs` only allows the specifier) and
    declares no peer dependency on it, so no name collides and no binding is due.
  - Texts: the 20 keys ddd-agents 0.29.0 added to its `src/i18n-keys.json` share no key with the sandbox's
    `web/i18n-keys.json`; a host's text export takes both without a clash.
  - Model change of a shown conversation: `AgentConversationModelChangeTrait`, its DTOs,
    `throwForbiddenUnlessConversationModelChangeAllowed()`, `AgentSelectableModelsTrait`, `SelectableModel`,
    `modelName` and `aiModelNameOverride` appear nowhere in the sandbox; it mounts no conversation controller and
    declares no `POST /{id}/model`, so the host step does not apply.
  - The PHP files ddd-agents changed between v0.28.1 and v0.29.0 below src/ and config/ are only the three new ones
    (`AgentConversationModelChangeTrait`, `AIConversationModelChangePostRequestDto`,
    `AIConversationModelChangePostResponseDto`); the sandbox imports none of them. The extension points it implements
    (`AgentEvalWorkspaceParticipant`, `AIConversationSettledOwnerTurnListener`, `AgentBackgroundJobProvider`,
    `AgentTraceStepEnricher`, `AgentFeatureTableCondition`), `AgentDriveMount`, `MCPToolExecutorService` and
    `MCPToolReturnsUntrustedContent` are unchanged.
  - Schema: none (the model pick lives in ddd-agents' existing `aiModelNameOverride`).
  - The suite passes against the installed vendor (ddd 3.62.1, ddd-agents 0.29.0, ddd-clouddrive 0.15.0): 264 tests,
    1244 assertions.
- Skills new or updated, their `description` triggers: no new skill; the description names no ddd-agents range,
  triggers unchanged.
- Findings: none. Version: 0.8.15 (a widened dependency range, no code and no runner change).
- Trigger questions:
  1. "Composer refuses ddd-agents 0.29 beside ddd-agent-sandbox" → `ddd-module-agent-sandbox-specialist`; fixed in
     0.8.15, which allows 0.17 to 0.29.
  2. "Must the sandbox admin screen bind the new chat-window parts or the model change route of ddd-agents 0.29?" →
     `ddd-module-agent-sandbox-specialist` (CHANGELOG 0.8.15); no, the sandbox web part has no chat window and no
     conversation controller.

## Open points

None.

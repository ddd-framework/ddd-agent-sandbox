# Knowledge check 0.8.14

Version: 0.8.14
Since: v0.8.13

## Changelog entries

- **Changed (Composer): works beside ddd-agents 0.28** (`conflict` `<0.17.0 || >=0.29.0`, was `>=0.28.0`; `suggest`
  `^0.17.0` to `^0.28.0`; require-dev ddd-agents `^0.28.0`, was `^0.27.0`). No code change; ddd-agents 0.28.0 bundles
  several gated steps of one turn on one owner card (`OwnerConsentRequest::$bundleKey`, step routes answer
  `bundleSteps` / `bundleHash`, `execute()` takes `bundleHash`), none of which the sandbox relies on. — CHANGELOG.md;
  `composer.json`; README.md (Agent part: 0.17.x to 0.28.x); SKILL.md (row Drive store: ddd-agents 0.17 to 0.28; "Long
  commands 0.8": Composer conflict outside 0.17.x to 0.28.x).

## New symbols

None.

## Knowledge pass (a session that did not build the change)

- Checked by: a session that did not build the change, reading `git diff` against v0.8.13 (composer.json,
  CHANGELOG.md, README.md, SKILL.md, the version fields) and grepping the repository outside vendor/ and node_modules/
  (README.md, AGENTS.md, broker/ runner/ web/, `.claude/skills/` with its references, the agent skill files under
  `config/app/AI/Skills/`, docblocks, tests) for the former range ("0.27", ">=0.28") and the former version "0.8.13".
  Hits only in the CHANGELOG history and the suggest list (which keeps `^0.27.0` as one of its alternatives).
- CHANGELOG against composer.json: matches (conflict, suggest, require-dev).
- Version fields: composer.json, `SandboxRunnerContract::CONTRACT_VERSION`, `web/package.json`, `web/i18n-keys.json`
  and the skill's `metadata.version` all name 0.8.14; `MINIMUM_CONTRACT_VERSION` stays 0.8.0 (no runner change).
- Stale knowledge: none left. README.md and SKILL.md (row Drive store, "Long commands 0.8") name 0.28 in this change.
  Left as is on purpose: the CHANGELOG history and "ddd-agents 0.16 or later" (the floor of background jobs,
  unchanged).
- Verified against the ddd-agents 0.28.0 changes and its host steps:
  - Owner consent and step confirmation (`OwnerConsentRequest`, `OwnerConsentVerdict`, `AgentStepConfirmation`,
    `AgentStepConfirmationsService`, `OwnerConsentsService`): a grep of src/, config/, tests/, broker/, runner/ and
    web/src/ for `OwnerConsent`, `StepConfirmation`, `bundleKey`, `MCPToolRequiresOwnerConfirmation` and `ownerStep`
    finds nothing. The sandbox stores no owner step, gates none of its tools on consent and overrides no
    `execute()`.
  - Host step "own consent widget, client binding or evaluation click sends `bundleHash`": does not apply. The web part
    has no step-confirmation widget or client (`ConversationStepConfirmation` not used), and
    `SandboxAgentEvalWorkspaceParticipantService` only prepares and cleans workspaces; it sends no `[[ownerStep:run]]`.
  - Host step "regenerate the agent surface snapshot": does not apply. The sandbox has no `AgentSurfaceSnapshotTestCase`
    subclass; its tools (`agent.sandbox.shell`) answer as before.
  - Host step "a drive store module sets `$targetMount->buildWriteBundleKey()` on its write tools": does not apply.
    `SandboxDriveWorkspaceStoreService` builds its own mounts (`buildEffectiveMountMode()` turns a read-write shared
    space into `MODE_WRITE_WITH_CONSENT`), but issues no consent request: every space below `drivespaces/` is a
    read-only FUSE folder in the runner (`runner/fuse.go` answers `EROFS`), and the SPACE.md of such a mount says
    writes go only through the drive tools. The consent and its bundle key belong to the drive store that owns those
    tools (ddd-agents' `copyFiles`, ddd-clouddrive's write tools). The sandbox's own save writes only the own drive's
    working copy, which needs no consent. No follow-up.
  - Schema: none (the bundle lives in the `targetText` JSON column of ddd-agents' own table).
  - Of the 13 source files ddd-agents changed between v0.27.3 and v0.28.0, the only one the sandbox imports is
    `AgentDriveMount`, and only additively (`buildWriteBundleKey()`); the constants it uses (`MOUNTED_SPACES_FOLDER`,
    `MODES`, `MODE_*`) are unchanged. The extension points it implements (`AgentEvalWorkspaceParticipant`,
    `AIConversationSettledOwnerTurnListener`, `AgentBackgroundJobProvider`, `AgentTraceStepEnricher`,
    `AgentFeatureTableCondition`), `MCPToolExecutorService` and `MCPToolReturnsUntrustedContent` are unchanged.
  - The suite passes against the installed vendor (ddd 3.62.1, ddd-agents 0.28.0, ddd-clouddrive 0.15.0): 264 tests, 1244 assertions.
- Skills new or updated, their `description` triggers: no new skill; the description names no ddd-agents range,
  triggers unchanged.
- Findings: none. Version: 0.8.14 (a widened dependency range, no code and no runner change).
- Trigger questions:
  1. "Composer refuses ddd-agents 0.28 beside ddd-agent-sandbox" → `ddd-module-agent-sandbox-specialist`; fixed in
     0.8.14, which allows 0.17 to 0.28.
  2. "Must the sandbox's drive mounts set a consent bundle key with ddd-agents 0.28?" →
     `ddd-module-agent-sandbox-specialist` (CHANGELOG 0.8.14, row Drive store); no, the shell cannot write into a
     mounted space, and the drive tools that can write set the key themselves.

## Open points

None.

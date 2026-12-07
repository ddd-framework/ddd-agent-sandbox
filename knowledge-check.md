# Knowledge check 0.8.13

Version: 0.8.13
Since: v0.8.12

## Changelog entries

- **Changed (Composer): works beside ddd-agents 0.27** (`conflict` `<0.17.0 || >=0.28.0`, was `>=0.27.0`; `suggest`
  `^0.17.0` to `^0.27.0`; require-dev ddd-agents `^0.27.0`, was `^0.26.0`). No code change; ddd-agents 0.27.0 adds
  mail attachments as the file source `mail`, an optional `contentKind` on `MCPToolReturnsUntrustedContent` and typed
  provider-failure counting for connections, none of which the sandbox relies on. — CHANGELOG.md; `composer.json`;
  README.md (Agent part: 0.17.x to 0.27.x); SKILL.md (row Drive store: ddd-agents 0.17 to 0.27; "Long commands 0.8":
  Composer conflict outside 0.17.x to 0.27.x).

## New symbols

None.

## Knowledge pass (a session that did not build the change)

- Checked by: a session that did not build the change, reading `git diff` against v0.8.12 (composer.json,
  CHANGELOG.md, README.md, SKILL.md, the version fields) and grepping the repository outside vendor/ and node_modules/
  (README.md, AGENTS.md, broker/ runner/ web/, `.claude/skills/` with its references, the agent skill files under
  `config/app/AI/Skills/`, docblocks, tests) for the former range ("0.26", ">=0.27") and the former version "0.8.12".
  Hits only in the CHANGELOG history and the suggest list (which keeps `^0.26.0` as one of its alternatives).
- CHANGELOG against composer.json: matches (conflict, suggest, require-dev).
- Version fields: composer.json, `SandboxRunnerContract::CONTRACT_VERSION`, `web/package.json`, `web/i18n-keys.json`
  and the skill's `metadata.version` all name 0.8.13; `MINIMUM_CONTRACT_VERSION` stays 0.8.0 (no runner change).
- Stale knowledge: none left. README.md and SKILL.md (row Drive store, "Long commands 0.8") name 0.27 in this change.
  Left as is on purpose: the CHANGELOG history and "ddd-agents 0.16 or later" (the floor of background jobs,
  unchanged).
- Verified against the ddd-agents 0.27.0 changes and its host steps:
  - `MCPToolReturnsUntrustedContent` (new second constructor argument `contentKind`, default
    `CONTENT_KIND_WEB_TEXT`): `SandboxShellMCPPackage` uses the attribute five times (`shell`, `readWorkspaceFile`,
    `viewWorkspaceImages`, `editWorkspaceFile`, `searchWorkspaceFiles`), each with the reason as the only positional
    argument; the signature `__construct(string $reason = '', string $contentKind = self::CONTENT_KIND_WEB_TEXT)` keeps
    them valid, and workspace output keeps the web-text screening. The optional host step (declare correspondence for a
    tool that returns mail) does not apply: no sandbox tool returns mail.
  - Host step "mail adapters read one attachment" (`MailAgentConnectionAdapter::readMailAttachment()`): does not apply.
    The sandbox implements no connection adapter; a grep of src/, config/, tests/, broker/, runner/ and web/src/ for
    `MailAgentConnectionAdapter`, `AgentConnection*` and `FileSource` finds only the docblock of
    `SandboxDriveWorkspaceStoreService::isExternalDriveMount()` (an external drive's mount is never mirrored).
  - File source `mail` (`AgentConnectionMailAttachmentFileSourceService`, Core port `FileSource`): the sandbox registers
    no file source, so no name clash with `mail`; it uses no `FileSourcesService` and no `AgentToolCallScopeService`.
  - Host step "own copy of `Agent.Connections.Mail`": does not apply; the sandbox ships only its `Agent.Sandbox.*`
    skills.
  - Connection failure counting (`AgentConnectionsService::recordProviderCallFailure()`, `FAILURE_OUTCOME_*`,
    `AgentConnectionInternalFailureException`): the sandbox calls no provider and records no connection failure.
  - Platform note of the mail and agenda reads (`AgentConnectionResultMcpResponseDto`,
    `MCPToolResponsePlatformNoteProvider`): no sandbox code or test reads those notes.
  - The extension points the sandbox implements (`AgentEvalWorkspaceParticipant`,
    `AIConversationSettledOwnerTurnListener`, `AgentBackgroundJobProvider`, `AgentTraceStepEnricher`,
    `AgentFeatureTableCondition`) and `MCPToolExecutorService` are unchanged between ddd-agents v0.26.0 and v0.27.0
    (`git diff --stat` empty for their files); the only changed file the sandbox touches is
    `MCPToolReturnsUntrustedContent` (above).
  - The suite passes against the installed vendor (ddd 3.62.1, ddd-agents 0.27.0, ddd-clouddrive 0.15.0): 264 tests,
    1244 assertions.
- Skills new or updated, their `description` triggers: no new skill; the description names no ddd-agents range,
  triggers unchanged.
- Findings: none. Version: 0.8.13 (a widened dependency range, no code and no runner change).
- Trigger questions:
  1. "Composer refuses ddd-agents 0.27 beside ddd-agent-sandbox" → `ddd-module-agent-sandbox-specialist`; fixed in
     0.8.13, which allows 0.17 to 0.27.
  2. "Do the sandbox's shell tools need a `contentKind` with ddd-agents 0.27?" →
     `ddd-module-agent-sandbox-specialist` (CHANGELOG 0.8.13); no, the default (web text) is unchanged and fits
     workspace output.

## Open points

None.

# Knowledge check 0.8.32

Version: 0.8.32
Since: v0.8.31

## Changelog entries

- **Works beside ddd-agents 0.44 (Slack channel history and context of a new top-level chat conversation)**: the
  README (agent part: 0.17.x to 0.44.x) and the module skill (`ddd-module-agent-sandbox-specialist`: drive store row
  "ddd-agents 0.17 to 0.44", long commands "conflict outside 0.17.x to 0.44.x", `metadata.version` 0.8.32) name the
  new range. In `composer.json` the conflict is `<0.17.0 || >=0.45.0`, the suggest list gains `^0.44.0` and
  require-dev is `^0.44.0`. There is no code change, so no other skill or reference changes.

## New symbols

- None. This is a compatibility patch with no new class, command, export or public member.

## Knowledge pass (a fresh session, not the one that built the change)

A session that did not build the change ran this pass against the working tree over `v0.8.31` (8 files). Nothing
blocks the release.

- ddd-agents: the lock moved from 0.43.0 to 0.44.0, Core from 3.64.0 to 3.64.1. Both changelogs (`## 0.44.0`,
  `## 3.64.1`) were read against every surface the sandbox imports from `src/` and `tests/`.
- Channel history and context of a new top-level chat conversation: `ChatChannelHistoryAgentConnectionAdapter`,
  `AgentConnectionChatThreadRequestDto` (`$threadId` now optional), `AgentConnectionChatMessage` (`$replyCount`,
  `$isFromPureBot`), `AgentConnectionInboundService` and the signal source `CHAT_CONTEXT_READ_TRUSTED` are not
  imported by the sandbox, which has no connection or chat code (the only hit for "AgentConnections" is a comment on
  an external drive's mount in `SandboxDriveWorkspaceStoreService`). The sandbox's untrusted marking goes through
  `MCPToolReturnsUntrustedContent` and `ToolResultUntrustedSegments`, which did not change.
- New limits (`AgentLimitSettings::CHAT_CHANNEL_HISTORY_MAX_MESSAGES`, `operationLimits.chatChannelContext*`): the
  sandbox does not read `AgentLimitSettings`.
- Level refusal text (`requireLevel()`, `explainLowerLevel()`, `buildLevelGapGuidance()`): the sandbox neither calls
  nor quotes it; no skill or test of the sandbox carries the old "raises the level" wording.
- Core 3.64.1 (`GuardedHttpFetchService` connect fallback, `findGuardedConnectCandidateIps()`, URL redaction in the
  log): the sandbox neither uses nor subclasses `GuardedHttpFetchService`; its Core untrusted-input imports
  (`RasterImageDecoder`, `ContainedPath`, `UntrustedContentHeaders`, `UntrustedContentResponseDto`,
  `UntrustedSinkScanTestCase`) did not change.
- Web: the sandbox web part does not depend on `@mgamadeus/ddd-agents` (only `@mgamadeus/ddd-admin-ui`). The new
  ddd-agents behaviour does not affect it.
- Stale ranges: `git grep` for `0.17 to 0.43`, `0.17.x to 0.43.x`, `>=0.44.0`, `^0.43.0"` and `0.8.31` outside the
  CHANGELOG, the lock and this file found nothing. `0.43` appears only in the suggest list, which is intended.
- Version fields: `composer.json`, `SandboxRunnerContract::CONTRACT_VERSION`, `web/package.json`,
  `web/i18n-keys.json` and the skill's `metadata.version` all read 0.8.32. `MINIMUM_CONTRACT_VERSION` stays 0.8.0
  (same minor, no runner change).
- Public surface: no host, persona or application name, and no local path.

## Trigger questions

- "Can a host install the sandbox beside ddd-agents 0.44?" → `ddd-module-agent-sandbox-specialist` (the drive store
  row and the long-commands line name 0.17 to 0.44).
- "Does the channel context of a new Slack conversation change what the sandbox shell may do?" →
  `ddd-module-agents-tools-specialist` (`references/slack-colleague-mode.md`, `references/agent-connections.md`:
  untrusted reads and the write gate hold for every tool of the turn, the sandbox's included).

## Runs

- `composer update mgamadeus/ddd-agents -W`: ddd-agents 0.43.0 → 0.44.0, Core (`mgamadeus/ddd`) 3.64.0 → 3.64.1.
- `vendor/bin/phpunit`: 267 tests OK, 1253 assertions, against the installed ddd-agents 0.44.0 and Core 3.64.1.
- web: `npm run typecheck` OK; `npm test` 12 tests, 12 pass; `npm run i18n:check` OK (138 keys).
- `ddd-knowledge-check release --since v0.8.31`: OK; coverage 0 new symbols; consistency 183 symbols, 0 findings.

## Open points

- Still open from 0.8.29: `viewWorkspaceImages` could show a workspace SVG through Core's `SvgRasterizer`, as
  `viewImages` does. This is a decision for the maintainer.
- Still open from 0.8.28: `minReasoningEffort: medium` for `Agent.Sandbox.Documents`.
- Possible follow-up, not a defect: a file source for manifest-store workspace files would let mail and Slack `files`
  name a workspace file directly. Today such a file goes through a drive copy.

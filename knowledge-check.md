# Knowledge check 0.8.19

Version: 0.8.19
Since: v0.8.18

## Changelog entries

- **Changed (Composer): works beside ddd-agents 0.33** — the README (agent part range 0.17.x to 0.33.x) and the module
  skill (`ddd-module-agent-sandbox-specialist`: drive store row 0.17 to 0.33, long commands conflict outside 0.17.x to
  0.33.x) name the new range; `composer.json` conflict `<0.17.0 || >=0.34.0`, suggest gains `^0.33.0`, require-dev
  `^0.33.0`. No code change, so no other skill or reference changes.

## New symbols

- None (compatibility patch; no new class, command, export or public member).

## Knowledge pass (a fresh session, not the one that built the change)

Done by a session that did not build the change, against the working tree over `v0.8.18` (7 files), as an adversarial
review. Nothing blocks.

- ddd-agents 0.33.0 (CHANGELOG read in `vendor/mgamadeus/ddd-agents`): the Slack colleague mode (channel behaviours,
  audiences, `agentSpaceId` on addresses, `AgentConnectionThreadMessages`, `AgentConnectionChatSchemaService`,
  `AdminAgentConnectionChatConversationsTrait`, `ArgusAgentChatAddressedDecision`, `switchConversationModel` and
  `AgentConversationModelSwitchesService`), the read-along taint (`AgentTurnUntrustedReadsService`, signal source
  `CHAT_MESSAGE_READ`), the sub-task taint inheritance, the schema degrade, the new hooks
  (`storeChatFileInDrive()`, `mayAccountSwitchConversationModel()`, `isUntrustedReadSignalSource()`,
  `endRunningThreadsOfChannel()`) and `findAgentSpaceForInboundConversation()` now asked only for direct messages. A
  grep of the repository (outside `vendor/` and `node_modules/`) finds none of these names in the sandbox's PHP, tests,
  skills or web part. The sandbox reads no connection, resolves no inbound conversation, overrides none of the hooks
  and posts nothing into a chat.
- Conversation id without messages: the sandbox's code builds no `AgentToolCallProvenance` (only tests do; the
  integration test of background jobs builds one with a conversation id to register a job, not to pass the write
  gate). Its tools reach the executor's gate with the loop's provenance; the new read of the conversation
  (`findUntrustedSignalLabelsOfCall()`) applies only there, and only to calls carrying an `AIConversation`.
- Write gate: the sandbox does not rely on it. Its tools carry `MCPToolEffect::WORKSPACE` (`shell`,
  `writeWorkspaceFile`, `editWorkspaceFile`) or `MCPToolEffect::READ`; `holdCallAfterUntrustedRead()` holds only
  `WRITE` and `DELETE`, so a tainted turn (read-along or inherited by a sub-task) changes nothing for the sandbox. The
  sandbox's own signal (`SIGNAL_SOURCE_BACKGROUND_JOB_ENDED`) is no untrusted-read source under the default
  `isUntrustedReadSignalSource()`; its output stays marked with `ToolResultUntrustedSegments` as before.
- Workspace keys: `SandboxAgentWorkspaceKeysService` keys a sub-task by its root conversation; 0.33.0 changes no field of
  `AgentToolCallProvenance` it reads. The web part imports nothing from `@mgamadeus/ddd-agents` at runtime
  (`web/scripts/check-package.mjs`). No collision with a sandbox class, tool, skill or i18n context.
- Stale ranges: `git grep` for `0.32` and `0.8.18` outside `vendor/` and `node_modules/` finds only the historical
  suggest list in `composer.json` (`^0.32.0` stays a supported line) and the CHANGELOG history.
- Version fields: `composer.json`, `SandboxRunnerContract::CONTRACT_VERSION`, `web/package.json`,
  `web/i18n-keys.json` and the skill's `metadata.version` all read 0.8.19; `MINIMUM_CONTRACT_VERSION` stays 0.8.0
  (same minor, no runner change).
- Public surface: no host, persona or application name, no local path.

## Runs

- `vendor/bin/phpunit`: 267 tests OK, 1253 assertions (against the installed ddd-agents 0.33.0).
- `ddd-knowledge-check release --since v0.8.18`: OK; coverage 0 new symbols; consistency 183 symbols, 0 findings.

## Open points

- None.

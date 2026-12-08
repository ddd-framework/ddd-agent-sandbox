# Knowledge check 0.8.20

Version: 0.8.20
Since: v0.8.19

## Changelog entries

- **Changed (Composer): works beside ddd-agents 0.34** — the README (agent part range 0.17.x to 0.34.x) and the module
  skill (`ddd-module-agent-sandbox-specialist`: drive store row 0.17 to 0.34, long commands conflict outside 0.17.x to
  0.34.x) name the new range; `composer.json` conflict `<0.17.0 || >=0.35.0`, suggest gains `^0.34.0`, require-dev
  `^0.34.0`. No code change, so no other skill or reference changes.

## New symbols

- None (compatibility patch; no new class, command, export or public member).

## Knowledge pass (a fresh session, not the one that built the change)

Done by a session that did not build the change, against the working tree over `v0.8.19` (7 files), as an adversarial
review. Nothing blocks.

- ddd-agents 0.34.0 (CHANGELOG read in `vendor/mgamadeus/ddd-agents`): approvals of Slack step confirmations in the
  Slack thread (`AgentConnectionChatStepCardsService`, cards with APPROVE / REJECT buttons, the owner's strict text
  yes / no), the settings `adapters.<PROVIDER>.stepApproval` (`AgentConnectionStepApprovalSettings`),
  `AgentStepConfirmation::$chatCard` (`AgentStepChatCard`, stored under `chatCard` of the `targetText` JSON column),
  `AgentStepPreview::KIND_CHAT_POST`, `SlackAgentConnectionAdapter::postStepCard()` / `postEphemeralLine()`, the trace
  markers `STEP_CARD` / `STEP_APPROVED` / `STEP_CANCELLED`, Interactivity on the inbound route and the host hook
  `getChatStepCardsService()`. A grep of the repository (outside `vendor/` and `node_modules/`) finds none of these
  names, nor `AgentStepConfirmation`, `targetText`, `postChatMessage` or `handleChannelMessage`, in the sandbox's PHP,
  tests, skills or web part. The sandbox stores, reads and answers no step confirmation, overrides no inbound or
  adapter service and posts nothing into a chat.
- Step confirmations of sandbox tools from Slack: none arise. The tools of `SandboxShellMCPPackage` carry
  `MCPToolEffect::WORKSPACE` (`shell`, `writeWorkspaceFile`, `editWorkspaceFile`) or `MCPToolEffect::READ`
  (`readWorkspaceFile`, `searchWorkspaceFiles`, `viewWorkspaceImages`); ddd-agents 0.34.0 still documents a WORKSPACE
  call as "no owner confirmation and no mandate" (`MCPToolEffect::WORKSPACE`), and a READ call needs none either. So a
  sandbox call never becomes a stored step, and the new Slack cards and text answers never apply to it. A turn that
  holds a stored step of another package's WRITE / DELETE tool and resumes after a Slack approval continues as after
  an approval in the admin; the sandbox's flush at a settled turn and its workspace keys are unchanged by that path.
- Background jobs: the sandbox's `sandbox.exec` job and its signal `SIGNAL_SOURCE_BACKGROUND_JOB_ENDED` are untouched by
  0.34.0; no field of `AgentToolCallProvenance` the sandbox reads changes. The web part imports nothing from
  `@mgamadeus/ddd-agents` at runtime. No collision with a sandbox class, tool, skill or i18n context.
- Stale ranges: `git grep` for `0.33` and `0.8.19` outside `vendor/`, `node_modules/`, the CHANGELOG and this file
  finds only the historical suggest list in `composer.json` (`^0.33.0` stays a supported line).
- Version fields: `composer.json`, `SandboxRunnerContract::CONTRACT_VERSION`, `web/package.json`,
  `web/i18n-keys.json` and the skill's `metadata.version` all read 0.8.20; `MINIMUM_CONTRACT_VERSION` stays 0.8.0
  (same minor, no runner change). README and skill ranges read 0.17.x to 0.34.x, matching the conflict.
- Public surface: no host, persona or application name, no local path.

## Runs

- `vendor/bin/phpunit`: 267 tests OK, 1253 assertions (against the installed ddd-agents 0.34.0).
- `ddd-knowledge-check release --since v0.8.19`: OK; coverage 0 new symbols; consistency 183 symbols, 0 findings.

## Open points

- None.

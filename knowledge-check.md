# Knowledge check 0.8.30

Version: 0.8.30
Since: v0.8.29

## Changelog entries

- **Works beside ddd-agents 0.42 (admin conversation views with the chat renderer)** — the README (agent part: 0.17.x
  to 0.42.x), the module skill (`ddd-module-agent-sandbox-specialist`: drive store row "ddd-agents 0.17 to 0.42", long
  commands "conflict outside 0.17.x to 0.42.x", `metadata.version` 0.8.30) name the new range; `composer.json`
  conflict `<0.17.0 || >=0.43.0`, suggest gains `^0.42.0`, require-dev `^0.42.0`. No code change, so no other skill or
  reference changes.

## New symbols

- None (compatibility patch; no new class, command, export or public member).

## Knowledge pass (a fresh session, not the one that built the change)

Done by a session that did not build the change, against the working tree over `v0.8.29` (7 files). Nothing blocks.

- ddd-agents: the lock moved from 0.41.0 to 0.42.0 (Core stays 3.64.0); its `## 0.42.0`, `## 0.41.2` and
  `## 0.41.1` changelogs were read against every surface the sandbox imports.
- Admin conversation views read-only, the new `…/stepConfirmations/…`, `…/activity` and `…/realtimeToken` routes of
  `AdminAgentConversationsInspectTrait` / `AdminAgentConnectionChatConversationsTrait`, the new hooks and services
  (`AgentConversationInspectService::findReaderActivity()`, `AgentActivityLinesService`,
  `AgentStepConfirmationsService`, `AgentConnectionChatConversationsService`): the sandbox imports none of them; its
  admin part is its own `SandboxesControllerTrait`.
- `AgentConnectionThreadMessage::$stepConfirmationId` (additive DDL, code before schema): the sandbox has no connection
  thread rows and no model of that table; no host action for the sandbox.
- Background-job labels (0.41.1): notices now name a job by its label, but the detached tool answer keeps the number.
  Verified in the installed 0.42.0: `AgentBackgroundJob` still returns `Still running in the background as job #<id>
  (limit <n> s). …`, which `SandboxShellResultReader::DETACHED_ANSWER_LINE_PREFIX` reads;
  `SandboxShellDetachingTest` passes against it. The sandbox's own "Still running: ask again later with the same
  jobId." is its own text. No change needed.
- Web (0.41.1/0.41.2/0.42.0 exports, roles, text keys): the sandbox web part does not depend on
  `@mgamadeus/ddd-agents` (only `@mgamadeus/ddd-admin-ui`).
- Stale ranges: `git grep` for `0.17 to 0.41`, `0.17.x to 0.41.x`, `>=0.42.0`, `^0.41.0"` and `0.8.29` outside the
  CHANGELOG, the lock and this file found nothing; `0.41` appears only in the suggest list (intended).
- Version fields: `composer.json`, `SandboxRunnerContract::CONTRACT_VERSION`, `web/package.json`,
  `web/i18n-keys.json` and the skill's `metadata.version` all read 0.8.30; `MINIMUM_CONTRACT_VERSION` stays 0.8.0
  (same minor, no runner change).
- Public surface: no host, persona or application name, no local path.

## Trigger questions

- "Can a host install the sandbox beside ddd-agents 0.42?" → `ddd-module-agent-sandbox-specialist` (drive store row
  and long-commands line name 0.17 to 0.42).
- "Does the sandbox still recognise a shell command that went to the background after ddd-agents renamed job
  notices?" → `ddd-module-agent-sandbox-specialist` (long commands, background jobs `sandbox.exec`).

## Runs

- `composer update mgamadeus/ddd-agents -W`: ddd-agents 0.41.0 → 0.42.0 (nothing else moved).
- `vendor/bin/phpunit`: 267 tests OK, 1253 assertions (against the installed ddd-agents 0.42.0).
- web: `npm run typecheck` OK; `npm test` 12 tests, 12 pass; `npm run i18n:check` OK (138 keys).
- `ddd-knowledge-check release --since v0.8.29`: OK; coverage 0 new symbols; consistency 183 symbols, 0 findings.

## Open points

- Still open from 0.8.29: `viewWorkspaceImages` could show a workspace SVG through Core's `SvgRasterizer` like
  `viewImages` does. A decision for the maintainer.
- Still open from 0.8.28: `minReasoningEffort: medium` for `Agent.Sandbox.Documents`.

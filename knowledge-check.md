# Knowledge check 0.8.31

Version: 0.8.31
Since: v0.8.30

## Changelog entries

- **Works beside ddd-agents 0.43 (mail attachments, forwarding and signatures)**: the README (agent part: 0.17.x
  to 0.43.x) and the module skill (`ddd-module-agent-sandbox-specialist`: drive store row "ddd-agents 0.17 to 0.43",
  long commands "conflict outside 0.17.x to 0.43.x", `metadata.version` 0.8.31) name the new range. In `composer.json`
  the conflict is `<0.17.0 || >=0.44.0`, the suggest list gains `^0.43.0` and require-dev is `^0.43.0`. There is no
  code change, so no other skill or reference changes.

## New symbols

- None. This is a compatibility patch with no new class, command, export or public member.

## Knowledge pass (a fresh session, not the one that built the change)

A session that did not build the change ran this pass against the working tree over `v0.8.30` (7 files). Nothing
blocks the release.

- ddd-agents: the lock moved from 0.42.0 to 0.43.0; nothing else moved. Its `## 0.43.0` changelog was read against
  every surface the sandbox imports.
- Mail attachments, forwarding, send-as and signatures: the new tools, tables, adapter ports, widgets and
  `AdminAgentConnectionMailSignaturesTrait` are not imported by the sandbox, which has no connection or mail code.
  The host DDL (two signature tables) belongs to ddd-agents; the sandbox needs no host action.
- Shared outgoing file resolver (`AgentConnectionOutgoingFilesService`): mail `files` are resolved through Core's
  `FileSourcesService` (a file source reference) or through a drive path of the call's mounts
  (`AgentDriveStoresService`). The sandbox registers no file source, so a manifest-store workspace file is not
  directly sendable. The agent copies it to a drive first, as for a Slack post. With the drive store, the workspace is
  the working copy of a ddd-clouddrive space: saved files are drive files, and ddd-clouddrive's file source answers
  for them. The content check at send (`AgentConnectionMailFilesService::isContentAsDrafted()`) compares the sha256
  where the source states one and otherwise the size. `readFile()` fills both from the bytes read. Nothing in the
  sandbox needs to supply either.
- `ObjectSet::add()` contract (`ObjectSetElementsArePassedAsVariablesTest` in ddd-agents): the same php-parser check
  (`add`, `remove`, `replace`, `addChildren`; a variable, array element or property passes) was run over the
  sandbox's `src/` and `tests/`. It found 0 calls that pass an expression; `tests/Fakes/Drive/FakeDriveVersionsService.php:56`
  passes an array element, which is allowed. No fix needed.
- `AgentLimitSettings` (new `MAIL_MAX_FILES`, `MAIL_FILES_MAX_BYTES`, mail signature derivation count): the sandbox
  does not read `AgentLimitSettings`.
- Web: the sandbox web part does not depend on `@mgamadeus/ddd-agents` (only `@mgamadeus/ddd-admin-ui`). The new text
  keys and hooks do not affect it.
- Stale ranges: `git grep` for `0.17 to 0.42`, `0.17.x to 0.42.x`, `>=0.43.0`, `^0.42.0"` and `0.8.30` outside the
  CHANGELOG, the lock and this file found nothing. `0.42` appears only in the suggest list, which is intended.
- Version fields: `composer.json`, `SandboxRunnerContract::CONTRACT_VERSION`, `web/package.json`,
  `web/i18n-keys.json` and the skill's `metadata.version` all read 0.8.31. `MINIMUM_CONTRACT_VERSION` stays 0.8.0
  (same minor, no runner change).
- Public surface: no host, persona or application name, and no local path.

## Trigger questions

- "Can a host install the sandbox beside ddd-agents 0.43?" → `ddd-module-agent-sandbox-specialist` (the drive store
  row and the long-commands line name 0.17 to 0.43).
- "Can the agent mail a file it made in the sandbox workspace?" → `ddd-module-agent-sandbox-specialist` (drive store:
  the workspace is the drive working copy) together with `ddd-module-agents-tools-specialist` (mail attachments).

## Runs

- `composer update mgamadeus/ddd-agents -W`: ddd-agents 0.42.0 → 0.43.0 (nothing else moved).
- `vendor/bin/phpunit`: 267 tests OK, 1253 assertions, against the installed ddd-agents 0.43.0.
- web: `npm run typecheck` OK; `npm test` 12 tests, 12 pass; `npm run i18n:check` OK (138 keys).
- `ddd-knowledge-check release --since v0.8.30`: OK; coverage 0 new symbols; consistency 183 symbols, 0 findings.

## Open points

- Still open from 0.8.29: `viewWorkspaceImages` could show a workspace SVG through Core's `SvgRasterizer`, as
  `viewImages` does. This is a decision for the maintainer.
- Still open from 0.8.28: `minReasoningEffort: medium` for `Agent.Sandbox.Documents`.
- Possible follow-up, not a defect: a file source for manifest-store workspace files would let mail and Slack `files`
  name a workspace file directly. Today such a file goes through a drive copy.

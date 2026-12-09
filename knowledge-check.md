# Knowledge check 0.8.33

Version: 0.8.33
Since: v0.8.32

## Changelog entries

- **Works beside ddd-agents 0.45 (storage facts)**: Composer `conflict` `<0.17.0 || >=0.46.0`, require-dev `^0.45.0`,
  suggest gains `^0.45.0`. — README (agent part: 0.17.x to 0.45.x) and the module skill
  (`ddd-module-agent-sandbox-specialist`: drive store row "ddd-agents 0.17 to 0.45", long commands "conflict outside
  0.17.x to 0.45.x", `metadata.version` 0.8.33).
- **feat(storage): the sandbox states its zones for `describeStorage`** (`SandboxStorageFactsProviderService`: drive
  workspace zones live as the own drive keeps that folder, manifest workspace zones the lifetimes of
  `SandboxWorkspaceZones`, unsaved paths live with the session). — module skill, new row "Storage facts" (port and tag,
  the namespace gate `AgentSandboxModule::STORAGE_FACTS_PROVIDER_CLASS` and that the class is neither a service nor
  loaded before ddd-agents 0.45.0, drive vs manifest workspace, `lifetimeFromDrivePath`, switched off = no places;
  added in this pass); description trigger "file lifetimes" (added in this pass).
- **docs(skill): `Agent.Sandbox.Shell` no longer names fixed lifetimes**; `describeStorage` names them when offered. —
  the agent skill text itself (config/app/AI/Skills/Agent/Sandbox/Shell.md, pointer in an `ifToolOffered` block); the
  module skill's "Skills" row already tells a host override to copy the wording of the skill file.

## New symbols

- `SandboxStorageFactsProviderService` — module skill, row "Storage facts".
- `AgentSandboxModule::STORAGE_FACTS_PROVIDER_CLASS` — module skill, row "Storage facts".

## Knowledge pass (a fresh session, not the one that built the change)

Done by a session that did not build the change, over the working tree against `v0.8.32` and `## Unreleased`.

- **Developer skill:** did not name the provider, its gate or when it registers; row "Storage facts" added in this pass.
- **Skill description:** "storage facts" did not fit; the trigger "file lifetimes" was added (1,024 characters, the
  limit; no `#`). No new skill.
- **Stale knowledge removed:** the module skill said "`work/<conversation>/` and the root 7 days after the last
  activity, `out/` and `inbox/` 30 days" for every workspace. That holds only for a manifest workspace;
  `expireWorkspaces()` skips a live (drive) workspace, whose folders live as the drive keeps them. Rewritten to name the
  constants (`SCRATCH_DAYS`, `RESULT_DAYS`, `HANDED_OUT_DAYS`), the drive case and `describeStorage`, no number. No
  other fixed lifetime in README, the agent skill texts or the module skill (`git grep` for day counts outside
  CHANGELOG, PHP and the lock: none).
- **Ranges:** README and module skill say 0.17 to 0.45; `git grep` for `0.44.x`, `0.17 to 0.44`, `>=0.45.0` outside the
  CHANGELOG, the lock and this file: none.
- **Version fields:** `composer.json`, `SandboxRunnerContract::CONTRACT_VERSION`, `web/package.json`,
  `web/i18n-keys.json` and the skill's `metadata.version` read 0.8.33; `MINIMUM_CONTRACT_VERSION` stays 0.8.0 (no
  runner change).
- **ddd-standards check:** no token, link, secret or env variable added; the switch is the existing
  `AI.Sandbox.runner.enabled` setting via `SandboxRunnerClientService::isSandboxEnabled()`; the lifetimes are the
  constants of `SandboxWorkspaceZones` or the drive's live settings.
- **Public surface:** no host, persona or application name, no local path.

## Trigger questions

- "Our agent says results in `out/` are kept 30 days, but the workspace is the agent space's drive. Which is right?" →
  `ddd-module-agent-sandbox-specialist` (row "Storage facts" and the lifetimes bullet: a drive workspace is not
  expired by the sandbox; the drive's folders decide; `describeStorage`).
- "Can a host install the sandbox beside ddd-agents 0.45?" → `ddd-module-agent-sandbox-specialist` (drive store row and
  long-commands line name 0.17 to 0.45).

## Runs

- `vendor/bin/phpunit`: 270 tests OK, 1286 assertions, against the installed ddd-agents 0.45.0; the provider's 3 tests
  run.
- `vendor/bin/ddd-knowledge-check release --since v0.8.32 --dir .`: 2 new symbols, 2 named, 187 symbols checked,
  0 findings, OK.

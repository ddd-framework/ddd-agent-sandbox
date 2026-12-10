# Knowledge check 0.8.39

Version: 0.8.39
Since: v0.8.38

## Changelog entries

- **Works beside ddd-agents 0.50** (Composer `conflict` `<0.46.0 || >=0.51.0`, require-dev `^0.50.0`). — README
  "Agent part" and "Long commands as background jobs" (0.46.x to 0.50.x); SKILL.md › row "Drive store" (ddd-agents
  0.46 to 0.50) and note "ddd-agents range" (0.46.x to 0.50.x since 0.8.39, the rule "every ddd-agents minor needs a
  sandbox release"); composer.json `suggest` `^0.46.0 || ^0.47.0 || ^0.48.0 || ^0.49.0 || ^0.50.0`. Suite green
  against ddd-agents 0.50.1.

## New symbols

None (below `src/` only the value of `SandboxRunnerContract::CONTRACT_VERSION` changes since v0.8.38).

## Knowledge pass (a fresh session, not the one that built the change)

Done by a session that did not build the change, over `git diff v0.8.38` (working tree) and the `## 0.8.39` entry.

- **Developer skill:** range note and "Drive store" row updated by the change. No new skill; description unchanged
  (it names no ddd-agents range).
- **Stale ranges:** `git grep` over the whole repository (`web/` included) for "0.49.x", "0.46 to 0.49",
  ">=0.50.0", "0.46.x to 0.49" outside the changelog and this file: none left; "0.8.38" appears nowhere outside them.
- **ddd-agents 0.50.0 / 0.50.1 against this package:** the eval drive and picture checks after a run
  (`AgentEvalDriveAfterRunCheck`, `AgentEvalImagesAfterRunCheck`), a case's FAKE connection world and the
  `AgentDriveFile` own-web-download states and task-plan removal hint are additive. The sandbox's eval participant
  `SandboxAgentEvalWorkspaceParticipantService` implements `AgentEvalWorkspaceParticipant`, whose
  `prepareWorkspaceOfCase()` / `cleanUpWorkspaceOfCase()` keep their signatures; the new `scratchFiles[].contentFile`
  is read into `AgentEvalScratchFile::$content` when the fixture is parsed, so the participant (which writes `content`)
  gets those bytes without a change. The drive store `SandboxDriveWorkspaceStoreService` is a sandbox store port, not an
  agent drive store; nothing in PHP or `web/` uses the new symbols. Nothing to adopt.
- **Version fields:** `composer.json`, `SandboxRunnerContract::CONTRACT_VERSION` (0.8.38 → 0.8.39;
  `SandboxRunnerContractTest` checks it against `composer.json`), `web/package.json`, `web/i18n-keys.json`, SKILL.md
  `metadata.version` all say 0.8.39; `MINIMUM_CONTRACT_VERSION` stays 0.8.0 (no runner change).
- **ddd-standards / untrusted input:** no code change; no token, link, secret, setting or env variable.
- **Trigger questions** (fresh-session choice: `ddd-module-agent-sandbox-specialist`, note "ddd-agents range"):
  - "After moving to ddd-agents 0.51 Composer refuses ddd-agent-sandbox; why?" (range 0.46.x to 0.50.x; a sandbox
    release widens it)
  - "Which ddd-agents versions does ddd-agent-sandbox 0.8.39 install beside?" (0.46.x to 0.50.x)

## Review findings

None blocking. Carried over (non-blocking): `SandboxShellMCPPackage::buildCallOutcome()` takes `array $syncResults`
(`SandboxWorkspaceSyncResult[]`), a list of objects on public surface.

## Release version

0.8.39, a patch: the ddd-agents range moves as for every earlier ddd-agents minor; the runner contract stays (a 0.x
minor would refuse every deployed 0.8.x runner).

## Runs

- `php -d memory_limit=1G vendor/bin/phpunit` (ddd-agents 0.50.1, ddd-clouddrive 0.18.1 in vendor): 276 tests OK,
  1325 assertions.
- `web/`: `npm run typecheck` OK, `npm test` 12 tests pass, `npm run i18n:check` OK (138 keys).
- `vendor/bin/ddd-knowledge-check release --since v0.8.38 --dir .`: 0 new symbols, 193 symbols and 0 links checked,
  0 findings, OK.

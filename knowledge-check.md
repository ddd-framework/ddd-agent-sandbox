# Knowledge check 0.8.38

Version: 0.8.38
Since: v0.8.37

## Changelog entries

- **Works beside ddd-agents 0.49** (Composer `conflict` `<0.46.0 || >=0.50.0`, require-dev `^0.49.0`). — README
  "Agent part" and "Long commands as background jobs" (0.46.x to 0.49.x); SKILL.md › row "Drive store" (ddd-agents
  0.46 to 0.49) and note "ddd-agents range" (0.46.x to 0.49.x since 0.8.38, the rule "every ddd-agents minor needs a
  sandbox release"); composer.json `suggest` `^0.46.0 || ^0.47.0 || ^0.48.0 || ^0.49.0`. Suite green against
  ddd-agents 0.49.0.

## New symbols

None (no change below `src/` since v0.8.37).

## Knowledge pass (a fresh session, not the one that built the change)

Done by a session that did not build the change, over `git diff v0.8.37` (working tree) and the `## 0.8.38` entry.

- **Developer skill:** range note and "Drive store" row updated by the change. No new skill; description unchanged
  (it names no ddd-agents range).
- **Stale ranges:** grep for "0.48.x", ">=0.49.0", "0.46 to 0.48", `^0.48.0`, "0.46.x to 0.48" outside the changelog
  and this file: none left (only the intended `suggest` line, which now also lists `^0.49.0`).
- **ddd-agents 0.49.0 against this package:** the eval drift check (case key `drift`, `AgentEvalDriftCheck`, reason
  `sourceDrifted`) and the harness-only tool packages (`AgentEvalHarnessPackagesProvider`, tag
  `ai.agent_eval_harness_packages_provider`, `AgentEvalHarnessPackagesService`) are additive. The sandbox's eval
  participant `SandboxAgentEvalWorkspaceParticipantService` implements `AgentEvalWorkspaceParticipant`, whose
  `prepareWorkspaceOfCase()` / `cleanUpWorkspaceOfCase()` are unchanged against 0.48.1; the drive store's
  `removeDriveTracesOfEvalKey()` uses no changed API. The package offers no harness-only package and calls neither the
  drift check nor the provider (PHP or `web/`); nothing to adopt.
- **Version fields (for the release, not changed in this pass):** `composer.json`,
  `SandboxRunnerContract::CONTRACT_VERSION` (0.8.37 → 0.8.38; `SandboxRunnerContractTest` checks it against
  `composer.json`), `web/package.json`, `web/i18n-keys.json`, SKILL.md `metadata.version`; `MINIMUM_CONTRACT_VERSION`
  stays 0.8.0 (no runner change).
- **ddd-standards / untrusted input:** no code change; no token, link, secret, setting or env variable.
- **Trigger questions** (fresh-session choice: `ddd-module-agent-sandbox-specialist`, note "ddd-agents range"):
  - "After moving to ddd-agents 0.50 Composer refuses ddd-agent-sandbox; why?" (range 0.46.x to 0.49.x; a sandbox
    release widens it)
  - "Which ddd-agents versions does ddd-agent-sandbox 0.8.38 install beside?" (0.46.x to 0.49.x)

## Review findings

None blocking. Carried over (non-blocking): `SandboxShellMCPPackage::buildCallOutcome()` takes `array $syncResults`
(`SandboxWorkspaceSyncResult[]`), a list of objects on public surface.

## Release version

0.8.38, a patch: the ddd-agents range moves as for every earlier ddd-agents minor; the runner contract stays (a 0.x
minor would refuse every deployed 0.8.x runner).

## Runs

- `vendor/bin/phpunit` (ddd-agents 0.49.0 in vendor): 276 tests OK, 1325 assertions.
- `vendor/bin/ddd-knowledge-check release --since v0.8.37 --dir .` (composer.json version set to 0.8.38 for the run,
  restored after): 0 new symbols, 193 symbols and 0 links checked, 0 findings, OK.

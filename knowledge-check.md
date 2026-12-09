# Knowledge check 0.8.36

Version: 0.8.36
Since: v0.8.35

## Changelog entries

- **Works beside ddd-agents 0.47** (Composer `conflict` `<0.46.0 || >=0.48.0`, require-dev `^0.47.0`). — README
  "Agent part" and "Long commands as background jobs" (0.46.x and 0.47.x); SKILL.md › row "Drive store" (ddd-agents
  0.46 to 0.47) and note "ddd-agents range" (0.46.x and 0.47.x since 0.8.36, the rule "every ddd-agents minor needs a
  sandbox release"); composer.json `suggest` `^0.46.0 || ^0.47.0`. Suite green against ddd-agents 0.47.0.

## New symbols

None (no change below `src/` since v0.8.35).

## Knowledge pass (a fresh session, not the one that built the change)

Done by a session that did not build the change, over `git diff v0.8.35` (working tree) and `## Unreleased`.

- **Developer skill:** range note and "Drive store" row updated by the change; row "Outcomes of the workspace tools"
  keeps "ddd-agents 0.46.x since 0.8.35" (when the outcomes came, still true). No new skill; description unchanged
  (it names no ddd-agents range).
- **Stale ranges:** grep for "0.46.x only", ">=0.47.0", "0.46 and", `^0.46.0"` outside the changelog: none left.
- **ddd-agents 0.47.0 against this package:** the breaking items (connection purposes and permissions, wire sets of
  the permission views, `AgentConnectionInboundService::injectReadAlongSignal()` now protected) touch no sandbox code;
  the package calls none of them.
- **Version fields (for the release, not changed in this pass):** `composer.json`,
  `SandboxRunnerContract::CONTRACT_VERSION` (0.8.35 → 0.8.36; `SandboxRunnerContractTest` checks it against
  `composer.json`), `web/package.json`, `web/i18n-keys.json`, SKILL.md `metadata.version`; `MINIMUM_CONTRACT_VERSION`
  stays 0.8.0 (no runner change).
- **ddd-standards / untrusted input:** no code change; no token, link, secret, setting or env variable.
- **Trigger questions** (fresh-session choice: `ddd-module-agent-sandbox-specialist`, note "ddd-agents range"):
  - "After moving to ddd-agents 0.48 Composer refuses ddd-agent-sandbox; why?" (range 0.46.x to 0.47.x; a sandbox
    release widens it)
  - "Which ddd-agents versions does ddd-agent-sandbox 0.8.36 install beside?" (0.46.x and 0.47.x)

## Review findings

None blocking. Carried over (non-blocking): `SandboxShellMCPPackage::buildCallOutcome()` takes `array $syncResults`
(`SandboxWorkspaceSyncResult[]`), a list of objects on public surface.

## Release version

0.8.36, a patch: the ddd-agents range moves as for every earlier ddd-agents minor; the runner contract stays (a 0.x
minor would refuse every deployed 0.8.x runner).

## Runs

- `vendor/bin/phpunit` (ddd-agents 0.47.0 in vendor): 276 tests OK, 1325 assertions.
- `vendor/bin/ddd-knowledge-check release --since v0.8.35 --dir .` (composer.json version set to 0.8.36 for the run,
  restored after): 0 new symbols, 193 symbols and 0 links checked, 0 findings, OK.

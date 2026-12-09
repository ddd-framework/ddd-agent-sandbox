# Knowledge check 0.8.34

Version: 0.8.34
Since: v0.8.33

## Changelog entries

- **docs(skills): `Agent.Sandbox.Shell`: the agent may `rm` its own intermediate files of the conversation without
  asking** once nothing depends on them, says so in one line, and never removes a file it did not make unless asked. —
  the agent skill text itself (config/app/AI/Skills/Agent/Sandbox/Shell.md, "Rules"); the module skill
  `ddd-module-agent-sandbox-specialist` row "Skills" names the rule (added in this pass), so a host overriding the
  skill file copies it.

## New symbols

None (a skill text only; no PHP, no runner, no web change).

## Knowledge pass (a fresh session, not the one that built the change)

Done by a session that did not build the change, over `git diff v0.8.33..HEAD` and `## Unreleased`.

- **Developer skill:** row "Skills" of `ddd-module-agent-sandbox-specialist` now names the own-scratch rule;
  `metadata.version` 0.8.34. Description unchanged (1,024 characters, no `#`): the change is model-facing text, the
  existing trigger on the skill files (a host override copies the package's wording) routes it. No new skill.
- **Stale knowledge removed:** no text in README, the module skill or the other agent skill texts says the agent may
  never remove files; the ddd-agents side (`Agent.Storage`, `BULK_WORK_RULES`, 0.45.1) and ddd-clouddrive
  (`CloudDrive.Management`, 0.17.6) say the same rule.
- **Version fields (not changed in this pass, for the release):** `composer.json`,
  `SandboxRunnerContract::CONTRACT_VERSION` (still 0.8.33), `web/package.json`, `web/i18n-keys.json`;
  `MINIMUM_CONTRACT_VERSION` stays 0.8.0 (no runner change).
- **ddd-standards check:** no token, link, secret, setting or env variable.
- **Public surface:** no host, persona or application name, no local path.

## Trigger questions

- "The agent left 30 helper scripts and test renders in `work/<conversation>/`; may it delete them on its own, and
  where is that told?" → `ddd-module-agent-sandbox-specialist` (row "Skills": `Agent.Sandbox.Shell` lets it `rm` its
  own intermediate files once nothing depends on them, never others' files unasked).

## Runs

- `vendor/bin/phpunit`: 270 tests OK, 1286 assertions.
- `vendor/bin/ddd-knowledge-check release --since v0.8.33 --dir .` (composer.json version set to 0.8.34 for the run,
  restored after): 0 new symbols, 187 symbols checked, 0 findings, OK.

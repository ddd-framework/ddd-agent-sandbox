# Knowledge check 0.8.35

Version: 0.8.35
Since: v0.8.34

## Changelog entries

- **Breaking (hosts): works beside ddd-agents 0.46.x only** (Composer `conflict` `<0.46.0 || >=0.47.0`). — README
  "Agent part" (changed by the feature commit) and "Long commands as background jobs" (was "ddd-agents 0.16 or
  later", corrected in this pass); SKILL.md › note "ddd-agents range" (added in this pass, replaces "Long commands
  0.8: need ddd-agents 0.16 or later (Composer conflict outside 0.46.x)", which contradicted itself); composer.json
  `suggest` `^0.46.0`.
- **Feature (agent): outcomes of the workspace tools for the conversation view.** — SKILL.md › row "Outcomes of the
  workspace tools" (added by the feature commit; this pass sets the version to 0.46.x, names the command label and the
  unit constant): `sandbox.commandRan` (target COMMAND, fact `sandbox.exitCode`), `sandbox.jobStarted` (note
  `sandbox.detached`), `sandbox.jobChecked` / `sandbox.jobStopped`, `sandbox.fileWritten` / `sandbox.fileEdited`,
  saved files counted and referenced, `TOO_LARGE` issue, read tools none. The changelog's "after 0.45.0 … the
  conflict has to allow that release" is reworded to "Needs ddd-agents 0.46.0" (the conflict now allows it).

- **fix(outcomes): an address in a shell command's outcome label keeps host and path only.** — SKILL.md › row
  "Outcomes of the workspace tools" (`buildCommandLabel()` shortens addresses with `ToolCallOutcomeText::shortenAddress()`).
- **Works beside ddd-clouddrive 0.18** (`conflict` `<0.11.0 || >=0.19.0`). — README "Drive store" (both lines), SKILL.md
  › row "Drive store" (0.11 to 0.18), composer.json `suggest`; suite green against ddd-clouddrive 0.18.0.

## New symbols

- `SandboxShellMCPPackage::buildCallOutcome()` — SKILL.md row "Outcomes of the workspace tools".
- `SandboxShellMCPPackage::buildCommandLabel()` — same row (added in this pass).
- `SandboxShellMCPPackage::OUTCOME_UNIT_FILES` — same row (added in this pass).

## Knowledge pass (a fresh session, not the one that built the change)

Done by a session that did not build the change, over `git diff v0.8.34..HEAD` and `## Unreleased`.

- **Developer skill:** row "Outcomes …" said "ddd-agents after 0.44.0" → 0.46.x since 0.8.35; command label and unit
  constant named; the ddd-agents range stated once with the rule "every ddd-agents minor needs a sandbox release".
  `metadata.version` 0.8.35.
- **Skill description:** "tool outcomes" and the trigger "a shell call shows no outcome" added; room made by dropping
  the clouddrive range "0.11-0.17" (the body states it), "configures", "in the background or". 1,020 characters, no
  `#`. No new skill.
- **Stale floors removed:** README "ddd-agents 0.16 or later" (long commands); SKILL.md "ddd-agents 0.16 or later";
  "after 0.44.0". No "0.17 to 0.45" / "0.17.x to 0.45.x" left.
- **Version fields (for the release, not changed in this pass):** `composer.json`,
  `SandboxRunnerContract::CONTRACT_VERSION` (0.8.34 → 0.8.35; `SandboxRunnerContractTest` checks it against
  `composer.json`), `web/package.json`, `web/i18n-keys.json`; `MINIMUM_CONTRACT_VERSION` stays 0.8.0 (no runner
  change).
- **ddd-standards / untrusted input:** no token, link, secret, setting or env variable. The command target is the
  command on one line cut to ddd-agents' label length; it is not run through `ToolCallOutcomeText::shortenAddress()`,
  so a URL with a query (or a header value) inside a command reaches the outcome label (see findings). File targets
  are workspace paths; drive node ids only where the save went to the call's own drive.
- **Trigger questions** (fresh-session choice: `ddd-module-agent-sandbox-specialist`, row "Outcomes of the workspace
  tools"):
  - "The conversation view lists the `shell` call as failed although the agent says the build ran; what decides the
    status?" (exit code: 0 DONE, other FAILED, none STOPPED; a job is `sandbox.jobStarted`)
  - "After moving to ddd-agents 0.47 Composer refuses ddd-agent-sandbox; why?" (range 0.46.x only; a sandbox
    release widens it)

## Review findings

Blocking for the release run (resolved before the tag: range widened, suite green against ddd-clouddrive 0.18.0):

- `composer.json` `conflict` `mgamadeus/ddd-clouddrive` `<0.11.0 || >=0.18.0` (and `suggest` up to `^0.17.0`, skill
  row "Drive store" 0.11 to 0.17): ddd-clouddrive 0.18.0 is released in the same run (also adopting ddd-agents
  0.46); with this cap a host on sandbox 0.8.35 stays on clouddrive 0.17.x and cannot adopt 0.18.0. Widen to `>=0.19.0` (and `suggest`, README "Drive store" lines 25 and 91, the skill row) after running the
  suite against clouddrive 0.18.0.

Non-blocking (for the builder):

- `SandboxShellMCPPackage::buildCallOutcome()` takes `array $syncResults` (`SandboxWorkspaceSyncResult[]`), a list of
  objects on public surface (AGENTS.md "Arrays Are Not a Substitute for ValueObjects / ObjectSets").
- (resolved before the tag) `buildCommandLabel()` kept a URL query or credential written into a command (e.g. `curl …?token=…`) in the
  outcome's target label; the tool call's arguments hold it anyway, but the view shows it to every reader. Consider
  shortening address-like tokens with `ToolCallOutcomeText::shortenAddress()`.

## Release version

Released as 0.8.35, not 0.9.0: a 0.x minor of this package is a new runner contract minor
(`SandboxRunnerContract::MINIMUM_CONTRACT_VERSION`) and would refuse every deployed 0.8.x runner, while the runner did not
change. The ddd-agents and ddd-clouddrive ranges move as a patch, as for every earlier ddd-agents minor.

## Runs

- `vendor/bin/phpunit`: 276 tests OK, 1325 assertions.
- `vendor/bin/ddd-knowledge-check release --since v0.8.34 --dir .` (composer.json version set to 0.8.35 for the run,
  restored after): 3 new symbols (members of classes the tag had), 3 named, 192 symbols checked, 0 findings, OK.

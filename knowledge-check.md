# Knowledge check 3.6.3

Version: 3.6.3
Since: v3.6.2

## Changelog entries

- **fix: `check-runner --isolation` works on a host without a manifest store.** The probe claimed its throwaway session through the workspace store; on a host whose workspaces live in the drive, the probe key is no drive workspace, so the claim fell through to the manifest store and failed with "The object store "sandbox-workspaces" of the sandbox workspaces is not configured", and the check then printed "does not fit this package or project" with exit 1 although service and pool were fine. The probe now claims an empty session without the workspace store (`SandboxWorkspacesService::claimThrowawaySession()`, `runCommandInThrowawaySession()`, `releaseThrowawaySession()`): no restore, no preload, no save, the session is released afterwards. "does not fit" is printed only for a contract, API, image or capability problem of a pod; a session that reaches the network says so ("the network isolation does not hold as configured", exit 1); a probe that cannot run (no free slot, no answer) is `isolation: UNAVAILABLE, the probe session could not run: <reason>` without exit 1 (JSON `isolationUnavailableReason`). Host: nothing to change. — `ddd-module-agent-sandbox-specialist` › rule "Network is off by default" (the probe runs in an empty throwaway session without the workspace store, the three `SandboxWorkspacesService` methods), › commands table row `app:agent-sandbox:check-runner` (what "does not fit", `isolation: a session reached …` and `isolation: UNAVAILABLE …` mean, exit codes, JSON `isolationUnavailableReason`), › troubleshooting row `The object store "sandbox-workspaces" … is not configured` (on a drive-backed host from `check-runner --isolation`: a package before 3.6.3; this pass); README.md › "Network" (same, JSON field and "no answer" added in this pass); the class docblock of `SandboxCheckRunner` and the docblocks of the three new methods; `tests/Symfony/Commands/SandboxCheckRunnerIsolationTest.php`

## New symbols

| Symbol | Declared in | Knowledge |
|---|---|---|
| `SandboxWorkspacesService::claimThrowawaySession()` | src/Domain/AI/Services/Sandboxes/SandboxWorkspacesService.php | .claude/skills/ddd-module-agent-sandbox-specialist/SKILL.md |
| `SandboxWorkspacesService::releaseThrowawaySession()` | src/Domain/AI/Services/Sandboxes/SandboxWorkspacesService.php | .claude/skills/ddd-module-agent-sandbox-specialist/SKILL.md |
| `SandboxWorkspacesService::runCommandInThrowawaySession()` | src/Domain/AI/Services/Sandboxes/SandboxWorkspacesService.php | .claude/skills/ddd-module-agent-sandbox-specialist/SKILL.md |

## Knowledge pass (a fresh session, not the one that built the change)

- Checked by: a fresh session that did not build the change. `git log v3.6.2..HEAD`: `3c2487e` fix (command, service
  methods, test fakes, test, skill, README, CHANGELOG). Read the `## Unreleased` entry and the net diff.
- Verified against code: `probeIsolation()` claims through `SandboxWorkspacesService::claimThrowawaySession()` (rules
  of the key, `claimOnAnyRunner()` without preload, `ConflictException` with `ALL_SLOTS_BUSY_MESSAGE` when no runner has
  room), runs each probe in the files shell and releases the session in `finally`; nothing reads or writes the
  workspace store. A failure before any probe reached is rethrown and becomes `isolationUnavailableReason` (warning,
  exit 0); a failure after a probe reached keeps the reached finding (exit 1). The "does not fit" line now depends on
  the pod checks only; an isolation finding prints its own line. `getSandboxRunnerClientService()` is a protected hook
  (the tests override it), not public surface.
- Skills new or updated, their `description` triggers: `ddd-module-agent-sandbox-specialist` updated with the change
  (network rule, commands row); this pass widened the commands row to "no free slot, no answer" (the code also
  reports a probe without an answer as UNAVAILABLE) and added the old-package cause to the troubleshooting row of the
  "sandbox-workspaces … is not configured" error. The description already carries "check-runner fails" and "network";
  it is at about 1,020 characters, so nothing was added.
- References and READMEs updated: README.md › "Network" (with the change; this pass added "no answer" and the JSON
  field `isolationUnavailableReason`).
- Stale knowledge removed (renamed or removed symbols, contradictions, packages that link here): no text left that
  says the probe goes through the workspace store or deletes a probe workspace (`deleteWorkspace` of the probe key is
  gone from the command; the old line "the probe session failed: …" as an isolation problem is gone from code and
  docs). docs/operations.md and runner/README.md name `check-runner` only for contract checks, which still hold.
  No other package documents the probe. CHANGELOG heading of the previous release checked: `## 3.6.2 (2026-12-16)`.
- Standards (`ddd-standards`): no token, signed link, secret, setting or env variable added.
- Convention note (not a knowledge gap): `SandboxWorkspacesService::runCommandInThrowawaySession()` returns the
  runner's exec answer as `array<string, mixed>`, the same shape `SandboxCommandRun::$execAnswer` already carries; a
  typed value object for the exec answer would be a separate change.

## Trigger questions

A session given only the skill descriptions; the skill it picked:

| Question | Picked | Expected |
|---|---|---|
| `app:agent-sandbox:check-runner --isolation` prints "does not fit this package or project" on a host whose workspaces live in the drive, although service and pools are fine; what is wrong? | ddd-module-agent-sandbox-specialist | ddd-module-agent-sandbox-specialist |
| The deploy check shows `isolation: UNAVAILABLE, the probe session could not run` and exits 0; is the sandbox network open? | ddd-module-agent-sandbox-specialist | ddd-module-agent-sandbox-specialist |

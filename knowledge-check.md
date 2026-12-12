# Knowledge check 3.0.1

Version: 3.0.1
Since: v3.0.0

## Changelog entries

- **fix(admin): a drive outage under ddd-clouddrive 2.x lists no stored workspaces instead of failing the screen**
  (`SandboxAdministrationService` catches `InternalErrorException|ServiceUnavailableException`; warning through the new
  protected hook `SandboxAdministrationService::logStoredKeysListingFailure()`) — skill
  `ddd-module-agent-sandbox-specialist` rule "ddd-agents and ddd-clouddrive range" (outage class per clouddrive major,
  the empty list, the hook); CHANGELOG entry names the hook.
- **chore(deps): ddd-clouddrive `^1.0 || ^2.0` (`conflict` `<1.0.0 || >=3.0.0`), `mgamadeus/ddd` `^4.3.1`** — README
  "Drive store" (1.x or 2.x); skill table row "Drive store" and rule "ddd-agents and ddd-clouddrive range";
  `composer.json` `suggest`.

## New symbols

None: no public symbol is new since v3.0.0. The one new method, `SandboxAdministrationService::logStoredKeysListingFailure()`,
is protected (an override point) and named by the skill and the changelog.

## Knowledge pass (a fresh session, not the one that built the change)

Checked by a session that did not build the change, over `git diff v3.0.0..HEAD`, `## Unreleased`, README and the
skill.

- **Code against docs (checked):** `findStoredWorkspaceKeys()` catches `InternalErrorException|ServiceUnavailableException`
  (Core 4.3.0 brought `ServiceUnavailableException`; ddd-clouddrive 1.x's `DriveServiceUnavailableException` is an
  `InternalErrorException`, 2.x's a `ServiceUnavailableException`): both answer `[]` before the cache write, so a
  failure is not cached. No import of a clouddrive class. Test `SandboxAdministrationStoredKeysTest` covers both
  classes; unit suite green (290 tests).
- **Fixed in this pass:** the skill and the changelog did not name the new protected hook; both name it now.
- **Skill description:** unchanged (1,020 characters, no unquoted `#`); it already routes "the drive store on
  ddd-clouddrive" and "upgrading"; a compatibility patch needs no new trigger.
- **ddd-standards:** no own token, HMAC format, secret, setting or env variable. The warning stays on the PSR logger as
  before (an outage of a dependency shown as an empty list, not an error of this code).
- **Runner contract:** `SandboxRunnerContract::CONTRACT_VERSION` follows the package version (the release workflow
  refuses a tag whose constant differs), so it becomes 3.0.1; `MINIMUM_CONTRACT_VERSION` stays 0.8.0 (no runner or
  broker change).
- Version fields of the release: `composer.json`, `web/package.json`, `web/i18n-keys.json`, SKILL.md
  `metadata.version`, `SandboxRunnerContract::CONTRACT_VERSION`, `deploy/k8s/base/kustomization.yaml` and
  `deploy/k8s/broker/kustomization.yaml` `newTag`.
- Skills new or updated, their `description` triggers: `ddd-module-agent-sandbox-specialist` (table row "Drive store",
  rule "ddd-agents and ddd-clouddrive range"). No new skill.
- References and READMEs updated: README.md "Drive store", CHANGELOG.md.
- Stale knowledge removed: "ddd-clouddrive 1.x" only and `conflict` `<1.0.0 || >=2.0.0` replaced in README and skill.

## Trigger questions

| Question | Skill picked |
|---|---|
| "Composer refuses ddd-clouddrive 2.0 because of ddd-agent-sandbox's conflict. Which sandbox version takes it?" | `ddd-module-agent-sandbox-specialist` (rule "ddd-agents and ddd-clouddrive range") |
| "When the drive service is down, the sandbox admin screen used to show only live sessions; since ddd-clouddrive 2.0 it fails with a 503. What catches the outage, and can we log it elsewhere?" | `ddd-module-agent-sandbox-specialist` (same rule: both exception classes, `SandboxAdministrationService::logStoredKeysListingFailure()`) |

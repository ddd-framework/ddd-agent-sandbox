# Knowledge check 1.0.0

Version: 1.0.0
Since: v0.8.38

## Changelog entries

- **BREAKING: env variables renamed, no fallback** (`AGENT_SANDBOX_SERVICE_URL` / `_API_KEY` / `_EXTRA_HEADERS`,
  `AGENT_SANDBOX_RUNNER_HOST` / `_PORT` → `AI_SANDBOX_*`). Taught by: CHANGELOG `## Unreleased` (table, host steps),
  `renames.json` (five `envVar` entries, version 1.0.0, for `vendor/bin/ddd-renames`), README (service mode, settings),
  SKILL.md, the comments of `config/app/AI/Sandbox/runner.php`, `SandboxRunnerClientService::DEFAULT_ENV_NAMES`.
- **Settings only** (`enabled`, `transport`, `service.pool`, `service.waitSeconds`, `service.tokenTtlSeconds`; their
  `*Env` keys gone, a host file naming one is ignored): CHANGELOG (with the old variable of each), README, SKILL.md,
  `config/app/AI/Sandbox/runner.php`, docblocks of `SandboxRunnerClientService::readSettingWithEnvOverride()` /
  `findEnvNameOfSetting()` (null for a setting). Removed variables are no renames: `ddd-renames` does not list them,
  the CHANGELOG host step 3 does.
- **Runner contract 1.0** (`CONTRACT_VERSION` `1.0.0`, `MINIMUM_CONTRACT_VERSION` `0.8.0`; same major from 1.0, plus the 0.8.x
  runners of the same protocol; same minor while 0.x): README › "Runner contract", `SandboxRunnerContract` docblock,
  `SandboxCheckRunner` docblock; SKILL.md › "Runner contract" row and the `contract … does not serve this package`
  symptom row (both updated in this pass). Tested: `SandboxRunnerContractTest` (1.x: later minor accepted, next major
  and `0.8.38` refused; a 0.x subclass: same minor only, `1.0.0` refused; minimum shares the major; contract equals the
  package version or the next major's x.0.0).
- **Object-store messages name `PLATFORM_STORAGE_<STORE>_*`** (`ObjectStorageSettings::getEnvName()` of Core 4.0):
  CHANGELOG; Core's object-storage knowledge.
- **Requires ddd 4.0; Composer `conflict` `<1.0.0 || >=2.0.0` for ddd-agents and ddd-clouddrive**: CHANGELOG; README
  (agent part, drive store, background jobs) and SKILL.md (drive store row, range rule) still named the 0.x ranges —
  updated in this pass.

## New symbols

None since v0.8.38 (`ddd-knowledge-check`: 0 new symbols).

## Trigger questions

| Question | Skill picked |
|---|---|
| "After the update to ddd-agent-sandbox 1.0 `AGENT_SANDBOX_ENABLED=1` no longer turns the sandbox on — where does it go?" | `ddd-module-agent-sandbox-specialist` (settings only: `AI.Sandbox.runner.enabled` in config or a stage file) |
| "`check-runner` says contract 0.8.38 does not serve this package after the PHP update" | `ddd-module-agent-sandbox-specialist` (symptom row: deploy the 1.0 runner image first) |

## Knowledge pass (a fresh session, not the one that built the change)

- Status: `12d30e4` since v0.8.38 reviewed against the code and `## Unreleased` by a session that did not build it.
  No blocking finding.
- Old names: none read anywhere (PHP, config, runner and broker Go code, Dockerfiles, deploy k8s/compose, web); only
  CHANGELOG and `renames.json` name them. The runner and broker read only their own variables (`BROKER_POLL_INTERVAL`,
  `DRIVE_SOCKET`, `RUNNER_ALLOW_UNPRIVILEGED`, `TMPDIR`) and are unchanged since v0.8.38.
- No reader chains two env names: `readSettingWithEnvOverride()` reads one variable, then the configuration;
  `SandboxServiceRunnerTransportService` reads the one `extraHeaders` variable, then the configuration.
- `renames.json`: `ddd-renames validate` passes (5 renames, 0 problems; the version warnings vanish with the bump); it
  covers every renamed variable. The runner's own env is unchanged, so no service-side rename.
- Skill description: 1,020 characters, quoted, no problem.
- Tests: PHP 277 OK; web typecheck, 12 tests, `i18n:check` OK.
- `ddd-standards`: settings moved to config files, only platform values and secrets stay env — matches
  settings-and-secrets.
- Non-blocking: a runner built without the `CONTRACT_VERSION` build argument reports `0.7.0-dev`
  (`runner/version.go`, `runner/Dockerfile`), which a 1.0 package refuses; the release workflow always passes it.
  The SKILL.md symptom row now says so.

## Merge of main

`main`'s releases up to v0.8.39 were merged into this branch; its knowledge pass is in its own release commit. The merged code was checked for the env names this release renames or removes.

## Merged from main

The 1.0.0 line contains the releases of main up to v0.8.40 (merged into env-cut; their own knowledge passes are in their release commits).

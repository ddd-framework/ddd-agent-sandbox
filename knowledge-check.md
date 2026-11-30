# Knowledge check 0.5.1

Version: 0.5.1
Since: v0.5.0

## Changelog entries

- Fix: the runner contract check (`SandboxRunnerContract::isCompatibleContractVersion()`, `app:agent-sandbox:check-runner`)
  compares the runner's major and, while 0.x, its minor with `CONTRACT_VERSION` instead of `MINIMUM_CONTRACT_VERSION`;
  `MINIMUM_CONTRACT_VERSION` is 0.5.0; a runner below 0.5.0 is now reported as not serving. — README › "Runner
  contract"; skill `ddd-module-agent-sandbox-specialist`: row "Runner contract" and the Troubleshooting row
  "`contract … does not serve this package`"; the class docblock of `SandboxRunnerContract`; the problem text of
  `check-runner`

## New symbols

None (no class, constant or console command added below `src/`; `MINIMUM_CONTRACT_VERSION` changed its value only).

## Knowledge pass (a fresh session, not the one that built the change)

- Checked by: a fresh session that did not build the fix; read `git diff v0.5.0..HEAD` and verified the statements of
  README.md (§ Runner contract, § A project's sandbox), `runner/README.md`, the skill `ddd-module-agent-sandbox-specialist`
  and the CHANGELOG Unreleased entry against `SandboxRunnerContract` (`CONTRACT_VERSION`, `MINIMUM_CONTRACT_VERSION`,
  `isCompatibleContractVersion()`, `extractCoreVersion()`), `SandboxCheckRunner` (problem text, JSON keys
  `packageContractVersion` / `minimumContractVersion`), `SandboxImageConfigService::buildImageTag()` /
  `renderDockerfile()`, `runner/version.go` (`contractVersion` set by `-X main.contractVersion`, default `0.0.0-dev`)
  and `.github/workflows/release.yml` (tags `X.Y.Z` and `X.Y.Z-full`), and the tests in
  `tests/Domain/Sandboxes/SandboxRunnerContractTest.php`.
- Skills new or updated, their `description` triggers: no new skill. `ddd-module-agent-sandbox-specialist` already names
  "contract in /healthz", "check-runner fails" and "choosing the runner image tag"; no description change needed.
- References and READMEs updated: README › "A project's sandbox" (the project image tag carries the first 12
  characters of the config hash, not the full hash); `runner/README.md` needed no change (it states only that the
  contract version is the package version and that `check-runner` compares it).
- Stale knowledge removed: the Troubleshooting row "runner image tag = package version (same minor while 0.x)" now
  states the rule against `CONTRACT_VERSION` and the minimum, and that an older patch of the same minor still serves.
- Findings and fixes of this pass:
  1. The CHANGELOG entry did not say what an operator must do: a runner below 0.5.0 (a 0.2.x runner passed the old
     check) is now refused. Added: deploy the runner image of the package version.
  2. README said the project image tag is `<module version>-<config hash>`; `buildImageTag()` uses
     `SandboxImageConfig::getShortHash()` (12 characters). Corrected.
  3. The skill frontmatter `metadata.version` still reads 0.5.0; it is set at release with the other version fields.
- Trigger questions (1–2 per feature, a fresh session picks the right skill):
  1. "`check-runner` says `contract 0.5.0 does not serve this package` although the runner works" →
     `ddd-module-agent-sandbox-specialist` (description: "check-runner fails"); Troubleshooting row and row "Runner
     contract": update the package to ≥ 0.5.1, deploy the runner image of the package version.
  2. "Can I keep the 0.5.0 runner image when the package moves to 0.5.1?" → same skill (description: "choosing the
     runner image tag"); row "Runner contract" and the Troubleshooting row (same minor, at least the minimum).

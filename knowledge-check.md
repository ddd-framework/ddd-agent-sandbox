# Knowledge check 3.0.2

Version: 3.0.2
Since: v3.0.1

## Changelog entries

- **fix(runner): `drive commit -m "…" <path>` takes a new file that `drive status` lists as added** (a relative path
  that names no change from the shell's folder is taken from `/workspace`; a path takes added, modified, deleted
  files and renames by new or old path at or below it, a folder all below it; a path without changes is named,
  `no changes under <path>`, with the count of the other uncommitted changes when nothing is committed) —
  `runner/README.md` › "Drive mode", "The `drive` CLI" (path rules of `commit`); skill
  `ddd-module-agent-sandbox-specialist` troubleshooting row "`drive commit -m … <path>` answers "nothing to commit"".

## New symbols

None: no public symbol is new since v3.0.1. The change is Go code of the runner (`selectCommitChanges()`,
`changeUnder()`, type `commitSelection` in `runner/drive_pause.go`), which the knowledge check does not index.

## Knowledge pass (a fresh session, not the one that built the change)

Checked by a session that did not build the change, over `git diff v3.0.1..HEAD`, `## Unreleased`, `runner/README.md`
and the skill.

- **Code against docs (checked):** `handleCLI` (verb `commit`) still refuses an argument outside the own drive before
  staging; `selectCommitChanges()` resolves each argument from the cwd and, only for a relative argument (not
  absolute, not `drive/<nodeId>`) that names no staged change there, from the workspace; `changeUnder()` matches a
  change at or below the path, a rename by `Path` or `From`. No change matched and staged changes exist: stdout
  `nothing to commit: no changes under <paths> (<n> other uncommitted changes; drive status --all)`, exit 0; no staged
  changes at all: `nothing to commit`. Some paths matched: the commit goes ahead and each unmatched path is prefixed
  to stderr (`drive commit: no changes under <path>`). Changelog and README agree with this. Runner tests
  (`runner/drive_cli_commit_paths_test.go` and the other CLI tests) pass under Linux (`go test -run 'Commit|CLI'` in a
  golang container; the runner does not build on macOS).
- **Fixed in this pass:** the skill did not describe the commit path rules; a troubleshooting row now names the
  symptom, the cause before 3.0.2, the workaround (an absolute `/workspace/…` path) and the rules, pointing at
  `runner/README.md`.
- **Skill description:** unchanged (about 1,018 characters, no room for a new phrase; no unquoted `#`); it already
  routes "the drive store on ddd-clouddrive (working copy …)", which covers a `drive` CLI question.
- **ddd-standards:** no own token, HMAC format, secret, setting or env variable.
- **Runner contract:** no protocol change (the CLI request and the payload to the agent host keep their fields;
  `paths` now carries the workspace-resolved path): `SandboxRunnerContract::MINIMUM_CONTRACT_VERSION` stays 0.8.0;
  `SandboxRunnerContract::CONTRACT_VERSION` follows the package version (3.0.2) at the release.
- Version fields of the release: `composer.json`, `web/package.json`, `web/i18n-keys.json`, SKILL.md
  `metadata.version`, `SandboxRunnerContract::CONTRACT_VERSION`, `deploy/k8s/base/kustomization.yaml` and
  `deploy/k8s/broker/kustomization.yaml` `newTag`.
- Skills new or updated, their `description` triggers: `ddd-module-agent-sandbox-specialist` (troubleshooting row).
  No new skill.
- References and READMEs updated: `runner/README.md` "The `drive` CLI", CHANGELOG.md.
- Stale knowledge removed: none found; no doc said a relative path resolves only from the cwd beyond the README
  sentence the change extended ("Paths are relative to the cwd …" now continues with the workspace fallback for
  `commit`). `pull`, `get`, `pin`, `unpin` and `diff` keep cwd-relative paths, as the README says.

## Trigger questions

| Question | Skill picked |
|---|---|
| "`drive commit -m 'add report' reports/q4.md` says nothing to commit, but `drive status` lists `reports/q4.md` as added. Why?" | `ddd-module-agent-sandbox-specialist` (troubleshooting row "`drive commit -m … <path>` answers "nothing to commit"", then `runner/README.md` › "The `drive` CLI") |
| "Does `drive commit <folder>` also take deleted files and renames below the folder?" | `ddd-module-agent-sandbox-specialist` (same row: added, modified, deleted, renames by new or old path, a folder all below it) |

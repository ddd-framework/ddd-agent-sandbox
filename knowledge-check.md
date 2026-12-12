# Knowledge check 3.0.0

Version: 3.0.0
Since: v2.0.3

## Changelog entries

- **BREAKING: a drive credential file shared by two tenants stops the broker** (every role at start, reload refused,
  the file in force stays; `transfer` also refuses two files holding one credential) — operator step
  `docs/operations.md` "Upgrade to 3.0" (new); `broker/README.md` "Drive credential"; skill
  `ddd-module-agent-sandbox-specialist` rule "Drive credential of the transfer role" and the troubleshooting row
  `tenant file not reloaded` … `the same drive credential`.
- **feat(broker): the transfer role's drive credential is the tenant's own; `BROKER_TENANT_SECRETS_ROOT`**
  (`<root>/<tenant id>/` beside a `tenant-id` file, read through one directory handle, a refused file's credential and
  marker files count for the reload; limit without the root: swapped paths pass) — `broker/README.md` environment
  table and "Drive credential"; `docs/operations.md` "Adding a tenant" step 2 and 3; skill rule (as above).
- **fix(broker): start digest taken before the credentials are read** — internal ordering, no operator change; covered
  by "Drive credential" ("A changed credential or `tenant-id` file reloads").
- **fix(broker): a relative `BROKER_TENANT_SECRETS_ROOT` is made absolute** — `broker/README.md` environment table.
- **docs(broker): roles check different things; rotations freeze in `transfer` while a file is refused** —
  `docs/operations.md` "Adding a tenant" step 3.
- **docs: `TRANSFER` credential on a multi-tenant drive (clouddrive-server 3.0)** — `broker/README.md` "Drive
  credential" and the transfer forwarding paragraph; `docs/operations.md` "Adding a tenant" step 2 and 3 (example
  `drive:` block), "Several applications on one service", "Limits of 2.0"; skill troubleshooting row "restores or
  uploads answer `403` of the drive after the move to a multi-tenant drive" (`503 TENANT_UNAVAILABLE`).

## New symbols

None: no PHP or TypeScript symbol changed since v2.0.3 (Go broker code under `broker/`, Markdown and the changelog
only). The broker's new environment variable `BROKER_TENANT_SECRETS_ROOT` (flag `-tenant-secrets-root`) is named in
`broker/README.md`.

## Knowledge pass

Session that did not build the change, over `git diff v2.0.3..HEAD`, `## Unreleased`, `broker/README.md`,
`docs/operations.md`, README and the skill.

- **Code against docs (checked):** the shared-file check lives in the tenant file validation (`broker/tenants.go`, every
  role); the same-content check, the secrets root and the `tenant-id` marker in the credential load of the `transfer`
  role (`broker/main.go`). The error texts the skill and changelog quote (`drive.credentialFile is the one of tenant`,
  `name the same drive credential`, `is not in the secret directory of the tenant`, `tenant-id`) match the code.
- **Operator step:** the changelog named it, but `docs/operations.md` had no section for the 3.0 upgrade (only
  "Adding a tenant" for a new tenant). Added "Upgrade to 3.0" (what to change before the rollout, when nothing
  changes, rollback); the changelog entry and the skill rule point to it.
- **Skill description:** still routed the drive and tenant-file reload, but no question about a refused tenant file
  or a move to a multi-tenant drive. Added "drive credentials" to the capabilities and the triggers "moving to a
  multi-tenant drive" and "the broker refuses a tenant file"; to stay under 1,024 characters (1,018) the description
  no longer lists `images base/-full`, `drive get/pin`, `RUNNER_API_MODE`, `compose test` and `(sandbox.exec)`; the
  body still names each.
- **Version fields of the release:** `composer.json`, `web/package.json`, `web/i18n-keys.json`, SKILL.md
  `metadata.version`, `SandboxRunnerContract::CONTRACT_VERSION`, `deploy/k8s/base/kustomization.yaml` and
  `deploy/k8s/broker/kustomization.yaml` `newTag`; `MINIMUM_CONTRACT_VERSION` stays 0.8.0 (runner HTTP contract
  unchanged).
- **Standards:** no own token or HMAC format; the drive credential is an opaque bearer secret read from a mounted
  secret file (not an env value), one per tenant: in line with "settings vs secrets". `BROKER_TENANT_SECRETS_ROOT` is a
  setting of the Go broker (not a DDD PHP application), configured like its other `BROKER_*` variables.
- Skills updated: `ddd-module-agent-sandbox-specialist` (description, rule "Drive credential of the transfer role",
  two troubleshooting rows).
- References and READMEs updated: `broker/README.md`, `docs/operations.md`, CHANGELOG.md.
- Stale knowledge removed: "No `TRANSFER` credential kind towards the drive" in "Limits of 2.0", and the `TRANSFER`
  credential as a missing piece for shared pools in "Several applications on one service".

## Trigger questions

| Question | Skill picked |
|---|---|
| "We are moving two applications onto one multi-tenant drive service. What drive credential does each tenant of the sandbox broker need?" | `ddd-module-agent-sandbox-specialist` (rule "Drive credential of the transfer role" → `docs/operations.md` "Upgrade to 3.0", "Adding a tenant") |
| "After updating the sandbox broker it will not start: `drive.credentialFile is the one of tenant …`. What do I change?" | `ddd-module-agent-sandbox-specialist` (troubleshooting row `tenant file not reloaded` … → "Upgrade to 3.0") |
| "Uploads from the sandbox get `403` from the drive since we switched to the shared drive service." | `ddd-module-agent-sandbox-specialist` (troubleshooting row "restores or uploads answer `403` of the drive …") |

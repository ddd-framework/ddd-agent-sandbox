# Knowledge check 0.8.16

Version: 0.8.16
Since: v0.8.15

## Changelog entries

- **Fixed: a file of a connected drive gets the route into the own drive** — the module skill
  (`ddd-module-agent-sandbox-specialist`, the drive store and the file tools), the agent skills Agent.Sandbox.Shell and
  Agent.Sandbox.Pptx. The agents side (pictures of a connected drive in `viewImages`, the copyFiles hint) is in
  ddd-agents 0.30.0; this release also moves the ddd-agents conflict to `>=0.31.0` (release step).

## New symbols

- `SandboxWorkspaceZones::CONNECTED_DRIVE_REFERENCE_PATTERN`, `SandboxWorkspaceZones::findConnectedDriveReference()`,
  `SandboxWorkspaceZones::buildConnectedDriveRouteText()`.
- `SandboxDriveWorkspaceStoreService::buildExternalDrivesStateLine()`.

## Knowledge pass (a fresh session, not the one that built the change)

Done by a session that did not build the change, against `git diff v0.8.15..HEAD` (10 files), as an adversarial
review. Nothing blocks.

- CHANGELOG `## Unreleased` against the net diff: matches. The file tools refuse a path naming `external/<id>`
  (also `/workspace/external/<id>` and below it) in the shared path check, before any runner call, with the copyFiles
  route; the cwd hint gives the same route for a missing `external/<id>` whatever the cwd (before, only inside
  `/workspace/…`); the state note names the call's connected drives (at most five titles, then "and N more").
- Security: the change only adds refusals and texts; nothing reaches a connected drive from the sandbox, and no path
  that was refused before is let through (the `..`, backslash and NUL checks still run after the new one). The route
  text carries only references matched by `[0-9]+`. `UntrustedSinkScanTest` passes; nothing was added to the
  allow-list.
- The skills Agent.Sandbox.Shell and Agent.Sandbox.Pptx and the module skill name the route; the agents side is in
  ddd-agents 0.30.0. Public surface: no host, persona or application name, no local path.
- Version fields: composer.json still names the ddd-agents conflict `<0.17.0 || >=0.30.0` and require-dev
  `^0.29.0`; the release moves them to `>=0.31.0` and `^0.30.0` (after ddd-agents 0.30.0 is on Packagist), together
  with the contract version, `web/package.json`, `web/i18n-keys.json` and the skill's `metadata.version`.

## Runs

- `vendor/bin/phpunit`: 267 tests OK, 1253 assertions (against the installed ddd-agents 0.29; the change uses no
  0.30 symbol); `tests/UntrustedSinkScanTest.php` OK.
- `ddd-knowledge-check release --since v0.8.15`: coverage 4 new symbols, 4 named, 0 not named; consistency 183
  symbols, 0 findings; only the version check fails until the release bumps `composer.json` to 0.8.16.

## Open points

- A workspace folder the agent itself names `external/<digits>/…` is now refused by the file tools as a connected
  drive path. Unlikely and the text says what to do; a rename of the folder avoids it.
- The connected drive titles in the state note come from the mounts (connection labels or the provider's names);
  they are shown as quoted data, as the other mount lines already are.

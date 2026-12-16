# Knowledge check 3.6.2

Version: 3.6.2
Since: v3.6.1

## Changelog entries

- **fix: the "drive commit … did not confirm it" server message fits a translation key.** It was 266 characters long and held `<path>`, so a host could not store it as an app translation key (the key column holds 255; markup is stripped on import). It now reads "… It may still list the changes as uncommitted and the CLI may say nothing changed; check `drive status` and `drive diff PATH` before you commit them again." (244 characters, same meaning). A host that translated the old key translates the new one. A test keeps every server message of the module at 255 characters or less and free of markup; `ddd-server-messages build --check` of mgamadeus/ddd 4.7.2 refuses the old text as well, so the module's CI stays green on that Core version only with this fix. — README.md › "Server messages (text export)" (a message holds at most 255 characters and no markup, the Core check and the module's test; this pass); the docblock of `SandboxDriveWorkspaceStoreService::COMMIT_NOT_CONFIRMED_MESSAGE` (a server message, at most 255 characters, no markup); `tests/Config/ServerMessagesStorableAsTranslationKeysTest.php`; `i18n/server-messages.json` (key, text and hint of the new message)

## New symbols

None: no public symbol is new since v3.6.1 (`COMMIT_NOT_CONFIRMED_MESSAGE` existed; only its text changed).

## Knowledge pass (a fresh session, not the one that built the change)

- Checked by: a fresh session that did not build the change. `git log v3.6.1..HEAD`: `8bce155` fix (message, manifest,
  test, CHANGELOG). Read the `## Unreleased` entry and the net diff.
- Verified against code: the new text is 244 characters, holds no markup (`PATH` instead of `<path>`), keeps every part
  the old one had (stored in the drive, not confirmed with the code `%s`, may list as uncommitted, CLI may say nothing
  changed, `drive status` / `drive diff`); the existing test in `SandboxDriveWorkspaceStoreTest` still matches its
  first sentence. Other texts with `<path>` (`CONFLICT_HINT`, refused lines) are model-facing, not in the server-message
  manifest, and stay.
- Skills new or updated, their `description` triggers: none needed; `ddd-module-agent-sandbox-specialist` never quoted
  the message, and its troubleshooting rows for `drive commit` still hold. A session whose CI fails on the check is
  routed by Core's `ddd-composer-update-version` (trigger "the knowledge or server-messages check fails").
- References and READMEs updated: README › "Server messages (text export)" (the 255-character and markup limits, which
  Core version refuses them, the module's test; gap fixed in this pass).
- Stale knowledge removed (renamed or removed symbols, contradictions, packages that link here): the old 266-character
  text is gone from source, manifest and tests; no skill, README or runner doc quoted it. CHANGELOG heading of the
  previous release checked: `## 3.6.1 (2026-12-16)` on main (the tag v3.6.1 itself carries the placeholder heading
  `## x (2026-12-16)`; tags are not moved, main is correct).
- Standards (`ddd-standards`): no token, signed link, secret, setting or env variable added.

## Trigger questions

A session given only the skill descriptions; the skill it picked:

| Question | Picked | Expected |
|---|---|---|
| The host's text export drops the sandbox's "drive commit … did not confirm it" message because the key is too long; which sandbox version fixes it? | ddd-module-agent-sandbox-specialist | ddd-module-agent-sandbox-specialist |
| `ddd-server-messages build --check` fails in the sandbox CI with "markup in a message"; what do I change? | ddd-composer-update-version | ddd-composer-update-version |

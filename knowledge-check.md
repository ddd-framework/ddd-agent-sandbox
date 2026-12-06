# Knowledge check 0.8.8

Version: 0.8.8
Since: v0.8.7

## Changelog entries

- **Changed (Composer): works beside ddd-agents 0.23** (`conflict` `<0.17.0 || >=0.24.0`, was `>=0.23.0`; `suggest`
  `^0.17.0` to `^0.23.0`; require-dev ddd-agents `^0.23.0`, was `^0.22.0`). No code change; the sandbox maps no web
  icon names, so the new icon name `folder` of ddd-agents 0.23.0 changes nothing here. — CHANGELOG.md;
  `composer.json`; README.md (Agent part: 0.17.x to 0.23.x); SKILL.md (row Drive store: ddd-agents 0.17 to 0.23;
  Long commands 0.8: conflict outside 0.17.x to 0.23.x).

## New symbols

None.

## Knowledge pass (a session that did not build the change)

- Checked by: a session that did not build the change, reading `git diff` against v0.8.7 (composer.json,
  CHANGELOG.md, SKILL.md) and grepping the repository outside vendor/ (README.md, AGENTS.md, broker/ runner/ web/,
  `.claude/skills/` with its references, the agent skill files under `config/app/AI/Skills/`, docblocks) for the
  former range ("0.22", ">=0.23", "0.17 to", "0.17.x").
- CHANGELOG against composer.json: matches (conflict, suggest, require-dev).
- Stale knowledge: two fixed — README.md › Agent part named ddd-agents "0.17.x to 0.22.x" and the SKILL.md line "Long
  commands 0.8" named the conflict "outside 0.17.x to 0.22.x"; both now say 0.23.x (docs only). Left as is on
  purpose: the CHANGELOG history.
- Verified: ddd-agents 0.23.0 adds `AttachedFile.isFolder` (folder references attached to a message) and the web icon
  name `folder` in `AGENTS_ICON_NAMES` / `AgentsIconName` (breaking only for a host `Icon` replacement that maps every
  name exhaustively). The sandbox's `web/` has no dependency on `@mgamadeus/ddd-agents` (package.json names only
  `@mgamadeus/ddd-admin-ui` and `@mgamadeus/ddd-web`) and no `AgentsIconName`, `AGENTS_ICON_NAMES` or `Icon`
  replacement in `web/src`; the PHP side reads no `AttachedFile` and calls no `readAttachedFiles`. The suite passes
  against the installed vendor (ddd-agents 0.23.0).
- Skills new or updated, their `description` triggers: no new skill; the description names no ddd-agents range,
  triggers unchanged.
- Findings: none. Version: 0.8.8 (a widened dependency range, no code and no runner change;
  `MINIMUM_CONTRACT_VERSION` stays 0.8.0).
- Trigger questions:
  1. "Composer refuses ddd-agents 0.23 beside ddd-agent-sandbox" → `ddd-module-agent-sandbox-specialist`; fixed in
     0.8.8, which allows 0.17 to 0.23.
  2. "Does the sandbox admin screen break on the new `folder` icon of ddd-agents 0.23?" →
     `ddd-module-agent-sandbox-specialist` (CHANGELOG 0.8.8); no, the sandbox maps no agents icon names.

## Open points

None.

# Knowledge check 0.8.3

Version: 0.8.3
Since: v0.8.2

## Changelog entries

- **Changed (Composer): works beside `mgamadeus/ddd-agents` 0.18 and 0.19 too** (`conflict` `<0.17.0 || >=0.20.0`,
  was `>=0.18.0`; require-dev `^0.19.0`; `suggest` `^0.17.0 || ^0.18.0 || ^0.19.0`). No code change. — CHANGELOG.md;
  `composer.json`; README.md (Agent part: 0.17.x to 0.19.x; background jobs: 0.16 or later); SKILL.md (row Drive
  store: ddd-agents 0.17 to 0.19; long commands: 0.16 or later, conflict outside 0.17.x to 0.19.x).

## New symbols

None.

## Knowledge pass (a session that did not build the change)

- Checked by: the maintainer session, reading `git diff v0.8.2` (composer.json, CHANGELOG.md, version fields) and
  grepping README.md, SKILL.md and its references for ddd-agents version statements.
- CHANGELOG against composer.json: matches (conflict, require-dev, suggest).
- Stale knowledge removed: README.md said the agent part works only beside ddd-agents 0.16.x (stale since 0.8.1);
  SKILL.md said long commands need 0.16 with a conflict outside 0.16.x. Both now name the range of this release.
- Verified: the full suite (264 tests) passes against ddd-agents 0.19.0; ddd-agents 0.18.0 and 0.19.0 only add
  optional trailing parameters to methods the sandbox does not override (`injectSignal`, step confirmations) and
  new MCP attributes it does not use.
- Skills new or updated, their `description` triggers: no new skill; triggers unchanged.
- Findings: none. Version: 0.8.3 (a widened dependency range, no code and no runner change).
- Trigger questions:
  1. "Composer refuses ddd-agents 0.18 beside ddd-agent-sandbox" → `ddd-module-agent-sandbox-specialist`; fixed in
     0.8.3, which allows 0.17 to 0.19.

## Open points

None.

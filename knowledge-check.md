# Knowledge check 0.8.5

Version: 0.8.5
Since: v0.8.4

## Changelog entries

- **Changed (Composer): works beside `mgamadeus/ddd-agents` 0.21 too** (`conflict` `<0.17.0 || >=0.22.0`,
  was `>=0.21.0`; require-dev `^0.21.0`; `suggest` `^0.17.0 || ^0.18.0 || ^0.19.0 || ^0.20.0 || ^0.21.0`). No code
  change. — CHANGELOG.md; `composer.json`; README.md (Agent part: 0.17.x to 0.21.x); SKILL.md (row Drive store:
  ddd-agents 0.17 to 0.21; long commands: 0.16 or later, conflict outside 0.17.x to 0.21.x).

## New symbols

None.

## Knowledge pass (a session that did not build the change)

- Checked by: a session that did not build the change, reading `git diff v0.8.4` (composer.json, CHANGELOG.md,
  README.md, SKILL.md) and grepping the repository (README.md, AGENTS.md, `.claude/skills/` with its references,
  docs, docblocks) for the former range ("0.17 to 0.20", "0.20.x", ">=0.21.0").
- CHANGELOG against composer.json: matches (conflict, require-dev, suggest).
- Stale knowledge: none left; every statement of the supported ddd-agents range names 0.17 to 0.21.
- Verified: the full suite (264 tests) passes against ddd-agents 0.21.0. ddd-agents 0.21.0 changes connection
  releases and shares, capability level ceilings, the connection route seams, membership in bulk, the `findFiles`
  platform note, the `viewImages` pixel cap and the skill `Agent.Files`; the sandbox calls none of these (only a
  docblock mentions connections).
- Skills new or updated, their `description` triggers: no new skill; triggers unchanged.
- Findings: none. Version: 0.8.5 (a widened dependency range, no code and no runner change;
  `MINIMUM_CONTRACT_VERSION` stays 0.8.0).
- Trigger questions:
  1. "Composer refuses ddd-agents 0.21 beside ddd-agent-sandbox" → `ddd-module-agent-sandbox-specialist`; fixed in
     0.8.5, which allows 0.17 to 0.21.

## Open points

None.

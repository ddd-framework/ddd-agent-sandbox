# Knowledge check 0.8.2

Version: 0.8.2
Since: v0.8.1

## Changelog entries

- **Changed (Composer): works beside `mgamadeus/ddd-clouddrive` 0.12 too** (`conflict` `<0.11.0 || >=0.13.0`, was
  `>=0.12.0`; require-dev `^0.12.0`; `suggest` `^0.11.0 || ^0.12.0`). No code change. — CHANGELOG.md; `composer.json`;
  README.md (overview "Drive store" and section "Drive store": ^0.11 or ^0.12); SKILL.md (description and the row
  Drive store: ddd-clouddrive 0.11 or 0.12).

## New symbols

None.

## Knowledge pass (a session that did not build the change)

- Checked by: the maintainer session, which did not build the change; read `git diff v0.8.1` (composer.json,
  CHANGELOG.md) and grepped README.md, SKILL.md and its references for ddd-clouddrive version statements.
- CHANGELOG against composer.json: matches (conflict, require-dev, suggest).
- Stale knowledge removed: README.md named only ddd-clouddrive ^0.11 (twice), SKILL.md only 0.11 (description, row
  Drive store); all now name 0.11 and 0.12. The row Drive store named ddd-agents 0.16, now 0.17 (the 0.8.1 floor). The
  description dropped "ddd-agents 0.16" after background jobs to stay within 1,024 characters. The Troubleshooting row
  "after the move to ddd-clouddrive 0.11" describes the move to the drive store and stays.
- Skills new or updated, their `description` triggers: no new skill; triggers unchanged.
- Findings: none. Version: 0.8.2 (a widened dependency range, no code and no runner change).
- Trigger questions:
  1. "Composer refuses to install ddd-agent-sandbox beside ddd-clouddrive 0.12" → `ddd-module-agent-sandbox-specialist`
     (drive store on ddd-clouddrive 0.11-0.12); fixed in 0.8.2, which allows 0.11 and 0.12.

## Open points

None.

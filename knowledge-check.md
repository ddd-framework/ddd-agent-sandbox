# Knowledge check 3.4.3

Version: 3.4.3
Since: v3.4.2

## Changelog entries

- **feat(skills): figures from data come from a script.** The skill `Agent.Sandbox.Shell` gains a rule above the CSV line: a sum, a count, a mean, and which rows a rule keeps or drops (a limit, a time window, a cap, a merge of two rows) come from a script, also for a dozen rows; the script prints every row with its verdict and reason and the totals, and the answer reports what it printed. On a rules-over-rows evaluation a model that added the rows up by reading got the totals wrong; with the rule every model computed by script and almost every run passed, at about one extra model call per run (`config/app/AI/Skills/Agent/Sandbox/Shell.md`). — `config/app/AI/Skills/Agent/Sandbox/Shell.md` (the model-facing skill `Agent.Sandbox.Shell`, the bullet above the CSV line); `ddd-module-agent-sandbox-specialist` SKILL.md "Skills" row (the rule, added in this pass)
- **Host override of the skill:** a host that overrides the skill file `Agent.Sandbox.Shell` (its own `config/app/AI/Skills/Agent/Sandbox/Shell.md` replaces the package's file) does not get the rule automatically: copy the new bullet into the host's file. No setting, no schema step, no image. — `ddd-module-agent-sandbox-specialist` SKILL.md "Skills" row (a host with its own `Shell.md` copies the bullet, added in this pass); CHANGELOG › Host / operator
- **No public or protected signature changed** since 3.4.2: only the skill text; the PHP package, the runner and the broker images are unchanged. — checked with `git diff v3.4.2..HEAD` in this pass (only `Shell.md` and the changelog changed); entry added in this pass

## New symbols

None: no public symbol is new since v3.4.2.

## Knowledge pass (a fresh session, not the one that built the change)

Checked by a session that did not build the change, over `git diff v3.4.2..HEAD` (6d7ac0d), `## Unreleased`, the
whole `config/app/AI/Skills/Agent/Sandbox/Shell.md` and the developer skill.

- **Version:** 3.4.3, a patch: one rule in a model-facing skill text, no code.
- **No breaking change (checked with `git diff v3.4.2..HEAD`):** only `Shell.md` and the changelog changed; no
  symbol, setting, schema or image. Entry added to the changelog.
- Skills new or updated, their `description` triggers: no new skill. The model-facing skill `Agent.Sandbox.Shell`
  carries the rule (with the change). `ddd-module-agent-sandbox-specialist` SKILL.md "Skills" row names it and the
  host override step (this pass); its description already routes "skills" and sandbox shell work, not extended.
- References and READMEs updated: no README or reference describes the Shell rules one by one; CHANGELOG Host /
  operator (override note with the change, signature entry this pass).
- Stale knowledge removed: none found; the new bullet agrees with the CSV line below it ("compute in one script")
  and with "Check what you made".
- Trigger questions (1–2 per feature, a fresh session picks the right skill):
  - "The sandbox agent added up the rows of a table by reading and got the totals wrong; what does its skill say?" →
    `ddd-module-agent-sandbox-specialist` ("Skills" row → `Shell.md`).
  - "We override Shell.md in our host; what do we copy for 3.4.3?" → `ddd-module-agent-sandbox-specialist` ("Skills"
    row; CHANGELOG › Host / operator).
- Review findings of this pass (reported to the maintainer, not changed here):
  - **Large tables (low):** "print every row with its verdict and reason" has no bound; on a table of thousands of
    rows the command's output is long and the model reads only its start and end. A bound such as "past about 50 rows,
    print the dropped or changed rows and the totals" would keep the rule cheap; the totals are printed last, so they
    stay visible. Fixed before release: the rule now prints past about 50 rows only the dropped or changed ones, the
    totals last.
  - Tests of this pass: `vendor/bin/phpunit --testsuite unit` 310 tests OK. `ddd-knowledge-check release` and
    `ddd-server-messages build --check` 31 server messages, 0 problems;
    `ddd-knowledge-check release` OK except the version name (3.4.2 until the release bump).

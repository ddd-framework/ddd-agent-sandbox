# Knowledge check 3.6.1

Version: 3.6.1
Since: v3.6.0

## Changelog entries

- **fix: works beside ddd-agents 3.x.** The Composer `conflict` on `mgamadeus/ddd-agents` is now `<1.0.0 || >=4.0.0` (was `>=3.0.0`); `require-dev` and `suggest` name `^3.0` too. ddd-agents 3.0.0 removes the optimisation goals; the sandbox used none of what it removes, its suite passes against it. Host: nothing to change; update ddd-agents and the sandbox in one step. — composer.json (`conflict`, `require-dev`, `suggest`); `ddd-module-agent-sandbox-specialist` SKILL.md, the bullet "ddd-agents and ddd-clouddrive range" and the row "Drive store"; README.md › "Agent part", "Drive store" (list and section), "Long commands as background jobs" (ranges 1.x, 2.x or 3.x)
- **docs: the PDF skill asks the advisor only when unsure.** `Agent.Sandbox.Pdf` no longer sends the final look of a run on a cheap model to `consultAdvisor` by routine: the model checks the result itself and asks the advisor (rendered pages in `files`) when it is unsure the result is right, as the skill Agent.Advisor of ddd-agents 3.0.0 says. A host override of the skill copies the new sentence. — config/app/AI/Skills/Agent/Sandbox/Pdf.md (the check before done; `consultAdvisor` only when unsure, rendered pages in `files`); the rule itself is the skill Agent.Advisor of ddd-agents 3.0.0
- **docs: "file widget" instead of "file card" in the skill `Agent.Sandbox.Documents`.** The tool that shows files to the user is named a file widget, as in the agents package's tools and skills; the rule (show early, never show the check renders) is unchanged. — config/app/AI/Skills/Agent/Sandbox/Documents.md ("Show early": a file widget)

## New symbols

None: no public symbol is new since v3.6.0.

## Knowledge pass (a fresh session, not the one that built the change)

Checked over `git diff v3.6.0..HEAD`, `## Unreleased`, the skill `ddd-module-agent-sandbox-specialist`, README.md,
docs/operations.md and the skill files under `config/app/AI/Skills/Agent/Sandbox/`, against ddd-agents `main` (3.0.0:
optimisation goals removed, the advisor only when unsure).

- **Version:** 3.6.1, a patch: the Composer range admits ddd-agents 3.x and two skill texts change; no code and no
  public symbol change, no breaking change for a host.
- **Compatibility checked:** the suite (321 unit tests) passes with ddd-agents `main` in `vendor/`; the package names
  no symbol ddd-agents 3.0.0 removes (`git grep` for the goal classes, the right, the trait, the cost resolver,
  `FINAL_CHECK_FACT`: no hit). The web package has no peer on `@mgamadeus/ddd-agents`.
- **Skills new or updated, their `description` triggers:** no new skill; the description of
  `ddd-module-agent-sandbox-specialist` names no version range and stays valid. Updated: the range bullet and the
  "Drive store" row of its SKILL.md; the agent skills Agent.Sandbox.Pdf (advisor only when unsure) and
  Agent.Sandbox.Documents (file widget).
- **References and READMEs updated:** README.md (the four places that name the ddd-agents range). docs/operations.md
  keeps its history of earlier ranges (it describes what each older release admitted) and needs no change.
- **Stale knowledge removed:** no text of the package names ddd-agents "1.x or 2.x" as the whole range any more
  (outside the changelog), none names a routine final check by the advisor or an optimisation goal.
- **Standards (`ddd-standards`):** no token, secret or setting change.
- **Trigger questions (1–2 per feature, a fresh session picks the right skill):**
  - "Can we update to ddd-agents 3.0 with the sandbox installed, or does Composer refuse?" →
    `ddd-module-agent-sandbox-specialist` (range bullet: 1.x, 2.x or 3.x; a new major needs a sandbox release).
  - "When does the agent ask the advisor to look at a PDF it built in the sandbox?" → `ddd-module-agent-sandbox-specialist`
    (the skill files, Agent.Sandbox.Pdf) and, for the rule, `ddd-module-agents-autonomy-specialist` of ddd-agents.

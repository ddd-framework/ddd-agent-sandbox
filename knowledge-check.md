# Knowledge check 3.2.1

Version: 3.2.1
Since: v3.2.0

## Changelog entries

- **No step needed, no breaking change.** No new setting, right, console option, schema step or floor. — CHANGELOG › Unreleased › "Host / operator"
- **`consultAdvisor` needs mgamadeus/ddd-agents 2.12+** (skill Agent.Advisor, offered when an advisor model is configured: `AI.advisor.modelName` or the STRONG tier of `AI.delegation.modelTiers`). `Agent.Sandbox.Pdf` names it for the final look "when it is offered"; without it (older ddd-agents, no advisor model) the skill falls back to the check it always had: looking at every rendered page before saying done. — CHANGELOG › Unreleased › "Host / operator"; the agent skill text `config/app/AI/Skills/Agent/Sandbox/Pdf.md`; ddd-agents skill `ddd-module-agents-autonomy-specialist` › delegation-and-sub-agents.md › The advisor
- The `locked:` line of `drive commit` needs a ddd-clouddrive whose commit result carries locked lines; with an older one the save line is unchanged. — skill `ddd-module-agent-sandbox-specialist` › Troubleshooting (`drive commit` answers `locked:`, row added in this pass)
- feat(drive): **`drive commit` names a version above the drive's scan limit at once** (`locked: <path> vN: 66.6 MB is above the scan limit of 25 MB: …`), from ddd-clouddrive's `DriveCommitResult::$lockedLines` when installed (older versions: unchanged). The turn-end save line carries it through `buildSummaryLine()`. — skill `ddd-module-agent-sandbox-specialist` › Troubleshooting (`drive commit` answers `locked:`, row added in this pass)
- docs(documents): `Agent.Sandbox.Documents`: a picture goes into the document downscaled to its printed size; a PDF of a few pages above about 10 MB shows full-size pictures went in. — the agent skill text itself (`config/app/AI/Skills/Agent/Sandbox/Documents.md`)
- docs(documents): **a missing input ends a build with an error, never a placeholder.** `Agent.Sandbox.Documents` no longer tells the build script to skip a missing picture of a set with a placeholder (a cheap run drew grey placeholders on all 24 cards and called the PDF done after viewing the pages): the script stops and names every missing picture, a failed picture is made again or named to the user; the check before handing over counts a placeholder or grey box, and fewer items than asked for, as not done. `Agent.Sandbox.Pdf` says the same for every input (picture, font, data file) and points to `consultAdvisor` (ddd-agents, skill Agent.Advisor) for the final look. — the agent skill text itself (`config/app/AI/Skills/Agent/Sandbox/Documents.md`) and `config/app/AI/Skills/Agent/Sandbox/Pdf.md`
- docs(shell): `Agent.Sandbox.Shell` says that a file of a mount or a lazy file is fetched with `drive get <path>` before a program reads it (fonts, typst, LaTeX may fall back silently), and where a picture set's `folder` lands. — the agent skill text itself (`config/app/AI/Skills/Agent/Sandbox/Shell.md`); `drive get` in `ddd-module-agent-sandbox-specialist` › SKILL.md (files of the drive)

## New symbols

None: no public symbol is new since v3.2.0.

## Knowledge pass (a fresh session, not the one that built the change)

Checked by a session that did not build the change, over `git diff v3.2.0..HEAD` (59eeb30), `## Unreleased`, the
developer skill and README.md. The release is the agent's skill texts (Documents, Pdf, Shell) and one save line.

- **Code against docs (checked):** `SandboxDriveWorkspaceStoreService` appends `locked: <line>` for each locked line
  of ddd-clouddrive's commit result, read with `property_exists()`, so an older ddd-clouddrive (no such property)
  changes nothing; the turn-end save line carries it. The Pdf text names `consultAdvisor` only "when it is offered";
  without it the existing check (every rendered page, the check of Agent.Sandbox.Documents) stays the step before
  "done".
- **ddd-standards:** no token, secret, setting or env variable added.
- **Code rules:** no `private` / `final`, `declare(strict_types=1)` kept.
- Skills new or updated, their `description` triggers: `ddd-module-agent-sandbox-specialist` — a troubleshooting row
  for the `locked:` save line (added in this pass); the description already routes "a save names failed paths" and
  "files not local (drive get)" (1,021 characters, unchanged). The agent skills Agent.Sandbox.Documents, .Pdf, .Shell
  are themselves the changed knowledge. No new skill.
- References and READMEs updated: CHANGELOG.md (Host / operator part added in this pass); README.md needs no change
  (it documents the drive bridge, not the skill texts).
- Stale knowledge removed (renamed or removed symbols, contradictions, packages that link here): the Documents text's
  "skips a missing picture with a placeholder" replaced; nothing else names the placeholder rule.
- New symbols: none.
- Version fields of the release: `composer.json` `version`, SKILL.md `metadata.version`.
- Note for the release: 59eeb30 is a `feat(drive)`; a patch (3.2.1) is the maintainer's choice, a minor would follow
  the commit type.

## Trigger questions

| Question | Skill picked |
|---|---|
| "The agent saved a 60 MB PDF and the owner never sees it; `drive commit` printed `locked:`." | `ddd-module-agent-sandbox-specialist` ("a save names failed paths" → Troubleshooting: the version above the scan limit, downscale and commit again) |
| "A cheap run drew grey placeholders for the missing pictures and called the PDF done — which text tells the agent not to?" | `ddd-module-agent-sandbox-specialist` (the agent skills Agent.Sandbox.Documents / Agent.Sandbox.Pdf it ships; the final look via ddd-agents' `consultAdvisor` when offered) |

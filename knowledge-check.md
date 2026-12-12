# Knowledge check 3.1.1

Version: 3.1.1
Since: v3.1.0

## Changelog entries

- docs(skills): `Agent.Sandbox.Shell` says `out/` holds only what the owner gets; working copies and the pictures a document is built from stay in `work/`, because every file of `out/` lands on the turn-end card. Its Logos part follows suit: downloaded originals, test renders, the element renders and overviews stay in `work/` (only the results and `sources.json` go to `out/<task>/`). — agent skill `config/app/AI/Skills/Agent/Sandbox/Shell.md` (Rules, Logos); skill `ddd-module-agent-sandbox-specialist` › table row "Skills" and description trigger "the turn-end card has wrong files".

## New symbols

None: no public symbol is new since v3.1.0.

## Knowledge pass (a fresh session, not the one that built the change)

Checked by a session that did not build the change, over `git diff v3.1.0..HEAD`, `## Unreleased` and the skills.

- **Docs against docs (checked):** the sub-skills agree with the new rule: `Pdf.md` writes chart PNGs to `work/` and
  only the PDF to `out/reports/`; `Pptx.md` builds charts from `work/`, saves only the deck (and its PDF twin, a
  deliverable) to `out/decks/`, drive photos go to `inbox/<task>/`; `Documents.md` renders the check pages
  (`soffice --outdir work`, `pdftoppm … work/page`) into `work/`; `Excel.md` names no intermediate path. The turn-end
  card code (3.1.0, `SandboxDriveWorkspaceStoreService::findResultFileReferencesOfCommit()`) takes every committed file
  of zone `out`, so the rule is the only guard against working files on the card.
- **Fixed in this pass:** the Logos part of `Shell.md` left the place of downloaded originals, test renders and the
  per-element renders of "only the mark" open (an agent could write dozens of PNGs to `out/<task>/`): they now stay in
  `work/`. The skill row "Skills" of `ddd-module-agent-sandbox-specialist` names the rule; its description trigger
  "out/ files get no card" became "the turn-end card has wrong files" (covers too few and too many; 1,024
  characters, no unquoted `#`). `sources.json` stays beside the results in `out/<task>/`: it is the provenance the
  owner gets with a prepared logo.
- **ddd-standards:** no code change; no token, secret, setting or env variable.
- **Runner contract:** no runner or protocol change: `SandboxRunnerContract::MINIMUM_CONTRACT_VERSION` stays 0.8.0;
  `SandboxRunnerContract::CONTRACT_VERSION` follows the package version (3.1.1) at the release.
- Version fields of the release: `composer.json`, `web/package.json`, `web/i18n-keys.json`, SKILL.md
  `metadata.version`, `SandboxRunnerContract::CONTRACT_VERSION`, `deploy/k8s/base/kustomization.yaml` and
  `deploy/k8s/broker/kustomization.yaml` `newTag`.
- Skills new or updated, their `description` triggers: agent skill `Agent.Sandbox.Shell` (Rules, Logos; its
  frontmatter unchanged), `ddd-module-agent-sandbox-specialist` (row "Skills", trigger "the turn-end card has wrong
  files"). No new skill.
- References and READMEs updated: CHANGELOG.md. No README names intermediate paths.
- Stale knowledge removed: none left; no recipe writes intermediate pictures or downloads to `out/`.

## Trigger questions

| Question | Skill picked |
|---|---|
| "The turn-end card lists 39 working files" | `ddd-module-agent-sandbox-specialist` (trigger "the turn-end card has wrong files"; paragraph "Deliverables at the turn end": every committed file of `out/` gets a card; row "Skills": `Agent.Sandbox.Shell` keeps working copies and source pictures in `work/`) |
| "Where does the agent put the PNG charts it builds a PDF report from?" | `Agent.Sandbox.Shell` with `Agent.Sandbox.Documents` / `Pdf` (charts in `work/`, only the PDF in `out/reports/`) |

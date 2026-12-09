# Knowledge check 0.8.28

Version: 0.8.28
Since: v0.8.27

## Changelog entries

- **Changed (Composer): works beside ddd-agents 0.40** — the README (agent part: 0.17.x to 0.40.x), the module skill
  (`ddd-module-agent-sandbox-specialist`: drive store row "ddd-agents 0.17 to 0.40", long commands "conflict outside
  0.17.x to 0.40.x", `metadata.version` 0.8.28) name the new range; `composer.json` conflict
  `<0.17.0 || >=0.41.0`, suggest gains `^0.40.0`, require-dev `^0.40.0`. No code change, so no other skill or
  reference changes.

## New symbols

- None (compatibility patch; no new class, command, export or public member).

## Knowledge pass (a fresh session, not the one that built the change)

Done by a session that did not build the change, against the working tree over `v0.8.27` (7 files). Nothing blocks.

- ddd-agents: the lock moved from 0.39.0 to 0.40.0, so the range `v0.39.0..v0.40.0` was read (17 commits, 21 files
  below `src/` and `config/`). The changes: `showImages` and the `ImageGallery` layout `large`
  (`AgentFilesMCPPackage`, `AgentDriveImagesShowRequestDto`, `ImageGalleryConversationWidget`), the `viewImages`
  wording and its SVG refusal (`AgentFilePicturesService`), the `load_skills` answers and the unproductive-load guard
  (`LoadSkillsTool`, `LoadSkillsSubSkillTools`, `AgentRepeatedToolCallCheck`, `AgentStepToolRestriction`,
  `AIConversationMessage`, `AIConversationTurnMessages`, `ToolCall::$loadSkillsCallRefusedASkill`), the skill key
  `minReasoningEffort` (`AISkill`, `AISkills`, `AISkillsService`, `AISkillFilesLintService`,
  `AgentReasoningEffortDecisionsService`, `AgentReasoningEffortLimits`) and the drive file states
  (`AgentDriveFile::STATE_*`, `FileSourcesAgentDriveStoreService::STATE_THIRD_PARTY` deprecated). All additive.
- Surfaces the sandbox uses: `MCPPackage`, `MCPController`, the tool attributes, `ToolResult` /
  `ToolResultUntrustedSegments`, the eval participant (`AgentEvalWorkspaceParticipant`), background jobs
  (`AgentBackgroundJob*`, `AgentBackgroundJobProviderInterface`), the settled-turn listener and the trace classes are
  unchanged. `ToolCall` and `AIConversationMessage` (imported by the sandbox's background-job test and trace reader)
  only gained members.
- Skills: `Agent.Sandbox.Shell` (sub-skills Documents, Pptx, Excel) and `Agent.Sandbox.Documents` (sub-skills Pptx,
  Pdf, Excel; `turnMinimumSteps: 30`) parse and pass the lint of 0.40.0 (the lint test runs in the suite). The new
  "Already loaded" answer names the tools of loaded sub-skills and the sub-skills still to load; Documents' line
  "load the format skill in the same `load_skills` call" stays right (that call loads something, so it is no
  unproductive load). No sandbox skill declares `minReasoningEffort`; optional, see Open points.
- Drive store: the sandbox's drive store sets no `AgentDriveFile` state; it reads `DriveBlob` states of
  ddd-clouddrive (unchanged). The agent-facing `AgentDriveFile` objects come from ddd-clouddrive's
  `CloudDriveAgentDriveStoreService`, not from the sandbox.
- SVG: `viewImages` now refuses an SVG with a reason; the sandbox's `viewWorkspaceImages` decodes through
  `RasterImageDecoder` (raster only), and `Agent.Sandbox.Shell` already teaches SVG to PNG with CairoSVG. No change.
- Stale ranges: `git grep` for `0.17 to 0.39`, `0.17.x to 0.39.x`, `0.39.x`, `>=0.40.0`, `^0.39.0"` and `0.8.27` outside
  the CHANGELOG, the lock and this file found nothing; `0.39` appears only in the suggest list (`^0.39.0 || ^0.40.0`,
  intended).
- Version fields: `composer.json`, `SandboxRunnerContract::CONTRACT_VERSION`, `web/package.json`,
  `web/i18n-keys.json` and the skill's `metadata.version` all read 0.8.28; `MINIMUM_CONTRACT_VERSION` stays 0.8.0
  (same minor, no runner change).
- Public surface: no host, persona or application name, no local path.

## Trigger questions

- "Can a host install the sandbox beside ddd-agents 0.40?" → `ddd-module-agent-sandbox-specialist` (drive store row
  and long-commands line name 0.17 to 0.40).
- "Should the sandbox's document skills raise the model's reasoning effort?" → `ddd-module-agents-skills-and-purposes-specialist`
  (frontmatter key `minReasoningEffort`); the sandbox skills themselves: `ddd-module-agent-sandbox-specialist`.

## Runs

- `composer update mgamadeus/ddd-agents -W`: ddd-agents 0.39.0 → 0.40.0, nothing else moved.
- `vendor/bin/phpunit`: 267 tests OK, 1253 assertions (against the installed ddd-agents 0.40.0).
- web: `npm run typecheck` OK; `npm test` 12 tests, 12 pass; `npm run i18n:check` OK (138 keys).
- `ddd-knowledge-check release --since v0.8.27`: OK; coverage 0 new symbols; consistency 183 symbols, 0 findings.

## Open points

- Recommendation, not built: `Agent.Sandbox.Documents` could declare `minReasoningEffort: medium` (multi-step document
  builds with a visual check of every page, already `turnMinimumSteps: 30`); `Agent.Sandbox.Shell` and the format
  sub-skills stay without one (quick calculations and reads should not pay the higher effort). A decision for the
  maintainer.

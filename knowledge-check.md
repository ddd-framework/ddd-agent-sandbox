# Knowledge check 0.8.9

Version: 0.8.9
Since: v0.8.8

## Changelog entries

- **Changed (Composer): works beside ddd-clouddrive 0.15** (`conflict` `<0.11.0 || >=0.16.0`, was `>=0.15.0`;
  `suggest` `^0.11.0` to `^0.15.0`; require-dev ddd-clouddrive `^0.15.0`, was `^0.14.0`). No code change; the drive
  store uses the working copy, `findNodeByPath()` and the change feed, none of which changed with ddd-clouddrive
  0.15.0. — CHANGELOG.md; `composer.json`; README.md (Drive store: ^0.11 to ^0.15, two places); SKILL.md (description
  and row Drive store: ddd-clouddrive 0.11 to 0.15); class docblock of `SandboxDriveWorkspaceStoreService` (0.11 to
  0.15).

## New symbols

None.

## Knowledge pass (a session that did not build the change)

- Checked by: a session that did not build the change, reading `git diff` against v0.8.8 (composer.json,
  CHANGELOG.md, SKILL.md, version fields) and grepping the repository outside vendor/ and node_modules/ (README.md,
  AGENTS.md, broker/ runner/ web/, `.claude/skills/` with its references, the agent skill files under
  `config/app/AI/Skills/`, docblocks) for the former range ("0.14", ">=0.15", "0.11 to").
- CHANGELOG against composer.json: matches (conflict, suggest, require-dev).
- Stale knowledge: three fixed — README.md named ddd-clouddrive "^0.11, ^0.12, ^0.13 or ^0.14" in the feature list and
  in the section Drive store, and the class docblock of `SandboxDriveWorkspaceStoreService` named "0.11 to 0.14"; all
  now name 0.15 (docs only). Left as is on purpose: the CHANGELOG history.
- Verified against the ddd-clouddrive 0.15.0 changes (system folders `work/` and `.agent/` hidden by default):
  - `DriveNodesService::findChildren()` (default `$includeSystem` now false), `searchNodesByName()`,
    `DriveSearchRequest` / `DriveSearchService` and the list calls (`findNodeListPage()`, `findFoldersOfSpace()`,
    `findFolderItemsOfSpace()`, `findUploaders()`): the sandbox calls none of them.
  - The sandbox's drive calls: `DriveNodesService::findNodeByPath()` (library seed, folder existence check of the
    store) resolves one path through the service's resolve route and takes no `includeSystem`; the working copy
    (`DriveWorkingCopiesService`, incl. `findChangesSince()` of the pull), the change feed
    (`DriveChangesService::findChangesOfWorkingCopy()`, `findNewestChangeId()`), versions, blobs, content grants,
    spaces, mount resolution and `CloudDriveAgentDriveStoreService::findMountsOfCall()` carry no system-folder filter
    in 0.15.0.
  - The scratch in `work/` reaches the runner through the working copy and its change feed, never through a listing or
    a search, so the new defaults do not hide it from the sandbox.
  - The browser sink's refusal of unscanned system folders (`CloudDriveBrowserFileSinkService`) concerns the browser's
    downloads; the sandbox does not call the sink.
  - The suite passes against the installed vendor (ddd-clouddrive 0.15.0, ddd-agents 0.23.2).
- Skills new or updated, their `description` triggers: no new skill; the description names ddd-clouddrive 0.11-0.15,
  triggers unchanged.
- Findings: none. Version: 0.8.9 (a widened dependency range, no code and no runner change;
  `MINIMUM_CONTRACT_VERSION` stays 0.8.0).
- Trigger questions:
  1. "Composer refuses ddd-clouddrive 0.15 beside ddd-agent-sandbox" → `ddd-module-agent-sandbox-specialist`; fixed in
     0.8.9, which allows 0.11 to 0.15.
  2. "Does the sandbox still see its `work/` scratch now that ddd-clouddrive 0.15 hides system folders?" →
     `ddd-module-agent-sandbox-specialist` (CHANGELOG 0.8.9); yes, the drive store reads it through the working copy
     and the change feed, which hide nothing.

## Open points

None.

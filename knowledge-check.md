# Knowledge check 0.8.6

Version: 0.8.6
Since: v0.8.5

## Changelog entries

- **Changed (Composer): works beside `mgamadeus/ddd-agents` 0.22 and `mgamadeus/ddd-clouddrive` 0.13 too**
  (`conflict` `<0.17.0 || >=0.23.0` and `<0.11.0 || >=0.14.0`, were `>=0.22.0` and `>=0.13.0`; require-dev
  ddd-agents `^0.22.0`, ddd-clouddrive stays `^0.12.0` until 0.13.0 is released; `suggest` `^0.17.0 || … || ^0.22.0`
  and `^0.11.0 || ^0.12.0 || ^0.13.0`). No code change. — CHANGELOG.md; `composer.json`; README.md (Agent part:
  0.17.x to 0.22.x; Drive store: ^0.11, ^0.12 or ^0.13, twice); SKILL.md (description: drive store on ddd-clouddrive
  0.11-0.13; row Drive store: ddd-agents 0.17 to 0.22 and ddd-clouddrive 0.11 to 0.13; long commands: conflict
  outside 0.17.x to 0.22.x); docblock of `SandboxDriveWorkspaceStoreService` (ddd-clouddrive 0.11 to 0.13).

## New symbols

None.

## Knowledge pass (a session that did not build the change)

- Checked by: a session that did not build the change, reading `git diff` against v0.8.5 (composer.json,
  CHANGELOG.md, README.md, SKILL.md) and grepping the repository (README.md, AGENTS.md, broker/ runner/ web/ READMEs,
  `.claude/skills/` with its references, the agent skill files under `config/app/AI/Skills/`, docblocks) for the
  former ranges ("0.21", "0.12", ">=0.22.0", ">=0.13.0", "clouddrive 0.11").
- CHANGELOG against composer.json: matches (conflict, suggest); require-dev ddd-agents `^0.22.0` is set by the
  release commit, ddd-clouddrive stays `^0.12.0`.
- Stale knowledge: one fixed — the class docblock of `SandboxDriveWorkspaceStoreService` named ddd-clouddrive 0.11
  only, now 0.11 to 0.13 (comment only). Every statement of the supported ranges now names ddd-agents 0.17 to 0.22 and
  ddd-clouddrive 0.11 to 0.13. Left as is on purpose: "ddd-agents 0.16 or later" (minimum for long commands),
  "ddd-agents 0.5.0 or later" (installation check), "a class of ddd-clouddrive 0.2" (the class's origin) and the
  troubleshooting row "after the move to ddd-clouddrive 0.11" (an upgrade step).
- Verified: the sandbox neither uses nor overrides what ddd-agents 0.22.0 changes — no `AgentDriveNamedMountFinder`,
  no `AgentDriveStoresService::resolveDrivePath()` (new optional third parameter), no
  `ToolDefinitions::forPackages()` (new optional ceiling parameter), no `#[AgentConnectionToolOperation]` or connection
  tools (hidden above the application ceiling), no `<!-- ifToolOffered -->` markers in its skill files (rendered
  unchanged), no eval requirement `usableAgentConnection`; `AgentEvalWorkspaceParticipant` is unchanged. Of
  ddd-clouddrive 0.13.0 it calls only `CloudDriveAgentDriveStoreService::findMountsOfCall()` (signature unchanged) and
  extends nothing; `addSpaceMountsOfCall()` now delegates to `buildSpaceMountOfCall()` with the same mode rules (eval
  scratch read-only, audience write lock, shared space with consent), so the sandbox's mirror
  `buildEffectiveMountMode()` still matches. A space opened by name (`findNamedMountOfCall()`) reaches the drive tools
  only, not the shell's `drivespaces/`. The suite passes against the installed vendor (ddd-agents 0.21, ddd-clouddrive
  0.12); an earlier run passed against the ddd-agents 0.22.0 and ddd-clouddrive HEADs.
- Skills new or updated, their `description` triggers: no new skill; the description names ddd-clouddrive 0.11-0.13,
  triggers unchanged.
- Findings: none. Version: 0.8.6 (a widened dependency range, no code and no runner change;
  `MINIMUM_CONTRACT_VERSION` stays 0.8.0).
- Trigger questions:
  1. "Composer refuses ddd-agents 0.22 beside ddd-agent-sandbox" → `ddd-module-agent-sandbox-specialist`; fixed in
     0.8.6, which allows 0.17 to 0.22.
  2. "Can the sandbox's drive store run on ddd-clouddrive 0.13?" → `ddd-module-agent-sandbox-specialist` (row Drive
     store); yes from 0.8.6, 0.11 to 0.13.
  3. "The agent opened a space by `drivespaces/<name>/` but the shell does not see it" →
     `ddd-module-agent-sandbox-specialist`; named mounts reach the drive tools only, the shell's `drivespaces/` holds
     the mounts of `findMountsOfCall()` (CHANGELOG 0.8.6).

## Open points

None.

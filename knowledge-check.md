# Knowledge check 0.8.29

Version: 0.8.29
Since: v0.8.28

## Changelog entries

- **Works beside ddd-agents 0.41 (configurable limits)** — the README (agent part: 0.17.x to 0.41.x), the module skill
  (`ddd-module-agent-sandbox-specialist`: drive store row "ddd-agents 0.17 to 0.41", long commands "conflict outside
  0.17.x to 0.41.x", `metadata.version` 0.8.29) name the new range; `composer.json` conflict
  `<0.17.0 || >=0.42.0`, suggest gains `^0.41.0`, require-dev `^0.41.0`. No code change, so no other skill or
  reference changes.

## New symbols

- None (compatibility patch; no new class, command, export or public member).

## Knowledge pass (a fresh session, not the one that built the change)

Done by a session that did not build the change, against the working tree over `v0.8.28` (7 files). Nothing blocks.

- ddd-agents: the lock moved from 0.40.0 to 0.41.0 (Core 3.63.2 → 3.64.0 with it); its `## 0.41.0` changelog was read
  against every surface the sandbox imports.
- Host limit settings (`AgentLimitSettings`, the `AI.*` limit keys, constants that now hold defaults): the sandbox
  reads none of the changed constants or getters (`RunSettings`, `AgentGoal`, `AgentUIMCPPackage`,
  `WebSearchHitListFilters`). Its own limits (`viewWorkspaceImages` up to 4 pictures, runner and session limits) are
  its own settings and unchanged; `Agent.Sandbox.Documents` ("up to 4") names `viewWorkspaceImages`, not
  `viewImages`, so it stays right. The new `viewImages` default of 8 and `copyFiles` of 200 are not quoted in any
  sandbox skill (`Pptx.md` names both tools without a number).
- Removed `FilesAgentConnectionAdapter::readFile()` / the Google implementation: no caller in the sandbox.
- `viewImages` SVG: `AgentFilePicturesService::requireNoSvgPicture()` (replaced) is not used by the sandbox. The
  sandbox's `viewWorkspaceImages` still decodes through `RasterImageDecoder` (PNG, JPEG, WebP only), and
  `Agent.Sandbox.Shell` keeps teaching SVG to PNG with CairoSVG for logos; a workspace SVG is not shown by the
  sandbox tool. Optional, see Open points.
- `EveryPackageToolDeclaresAnEffectTest`: it scans only ddd-agents' own `src/` (`findPackageClasses()`), so it does
  not cover the sandbox. Checked by hand: all 6 tools of `SandboxShellMCPPackage` declare `MCPToolEffect`
  (`shell`, `writeWorkspaceFile`, `editWorkspaceFile`: WORKSPACE; `readWorkspaceFile`, `searchWorkspaceFiles`,
  `viewWorkspaceImages`: READ). No change needed.
- Slack, web canvas bodies, team-share exports: not used by the sandbox (its web part imports none of them).
- Stale ranges: `git grep` for `0.17 to 0.40`, `0.17.x to 0.40.x`, `>=0.41.0`, `^0.40.0"` and `0.8.28` outside the
  CHANGELOG, the lock and this file found nothing; `0.40` appears only in the suggest list (intended).
- Version fields: `composer.json`, `SandboxRunnerContract::CONTRACT_VERSION`, `web/package.json`,
  `web/i18n-keys.json` and the skill's `metadata.version` all read 0.8.29; `MINIMUM_CONTRACT_VERSION` stays 0.8.0
  (same minor, no runner change).
- Public surface: no host, persona or application name, no local path.

## Trigger questions

- "Can a host install the sandbox beside ddd-agents 0.41?" → `ddd-module-agent-sandbox-specialist` (drive store row
  and long-commands line name 0.17 to 0.41).
- "How many pictures does the agent see per call, and can a host raise it?" → `ddd-module-agents-specialist`
  (host limit settings, `AI.fileSources.viewImages.maxPerCall`); the sandbox's own `viewWorkspaceImages` cap:
  `ddd-module-agent-sandbox-specialist`.

## Runs

- `composer update mgamadeus/ddd-agents -W`: ddd-agents 0.40.0 → 0.41.0, mgamadeus/ddd 3.63.2 → 3.64.0.
- `vendor/bin/phpunit`: 267 tests OK, 1253 assertions (against the installed ddd-agents 0.41.0).
- web: `npm run typecheck` OK; `npm test` 12 tests, 12 pass; `npm run i18n:check` OK (138 keys).
- `ddd-knowledge-check release --since v0.8.28`: OK; coverage 0 new symbols; consistency 183 symbols, 0 findings.

## Open points

- Recommendation, not built: `viewWorkspaceImages` could show a workspace SVG through Core 3.64's `SvgRasterizer`
  like `viewImages` does (needs `rsvg-convert` in the worker image; today the agent converts with CairoSVG in the
  shell). A decision for the maintainer.
- Still open from 0.8.28: `minReasoningEffort: medium` for `Agent.Sandbox.Documents`.

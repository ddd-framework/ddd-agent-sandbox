# Knowledge check 0.8.7

Version: 0.8.7
Since: v0.8.6

## Changelog entries

- **Changed: works beside ddd-clouddrive 0.14** (`conflict` `<0.11.0 || >=0.15.0`, was `>=0.14.0`; `suggest`
  `^0.11.0 || ^0.12.0 || ^0.13.0 || ^0.14.0`; require-dev ddd-clouddrive `^0.14.0`, was `^0.12.0`). No code change;
  the sandbox reads no clouddrive content token. — CHANGELOG.md; `composer.json`; README.md (Drive store: ^0.11,
  ^0.12, ^0.13 or ^0.14, twice); SKILL.md (description: drive store on ddd-clouddrive 0.11-0.14; row Drive store:
  ddd-clouddrive 0.11 to 0.14); docblock of `SandboxDriveWorkspaceStoreService` (ddd-clouddrive 0.11 to 0.14).

## New symbols

None.

## Knowledge pass (a session that did not build the change)

- Checked by: a session that did not build the change, reading `git diff` against v0.8.6 (composer.json,
  CHANGELOG.md, SKILL.md) and grepping the repository outside vendor/ (README.md, AGENTS.md, broker/ runner/ web/
  READMEs, `.claude/skills/` with its references, the agent skill files under `config/app/AI/Skills/`, docblocks) for
  the former range ("0.13", ">=0.14.0", "0.11 to", "0.11-").
- CHANGELOG against composer.json: matches (conflict, suggest, require-dev).
- Stale knowledge: three fixed — README.md named ddd-clouddrive "^0.11, ^0.12 or ^0.13" twice (feature list and
  "Drive store"), the SKILL.md row Drive store and the class docblock of `SandboxDriveWorkspaceStoreService` named
  "0.11 to 0.13"; all now include 0.14 (docs and a comment only). Left as is on purpose: the troubleshooting row "after
  the move to ddd-clouddrive 0.11" (an upgrade step), the `@mgamadeus/ddd-web` `^0.13.0` ranges of `web/package.json`
  (another package) and the CHANGELOG history.
- Verified: ddd-clouddrive 0.14.0 changes only `DriveContentTokensService` and `CloudDriveContentControllerTrait`
  (`git diff --stat v0.13.1 v0.14.0 -- src`): content URLs become purpose JWTs of Core's `JWTPayload`, minted from
  `JWT_HASH_KEY`. The sandbox uses neither (no `DriveContentTokensService`, `contentToken`,
  `CLOUDDRIVE_CONTENT_TOKEN_SECRET` or `JWTPayload` in src/, config/, tests/, broker/, runner/, web/src); its
  `DriveContentGrantsService`, `DriveWorkingCopiesService`, `CloudDriveAgentDriveStoreService` and
  `DriveSpaceMountResolverService` calls are untouched. ddd-clouddrive 0.14.0 requires `mgamadeus/ddd` `^3.59.0`; the
  sandbox's floor `^3.42.0` admits it, so a host moving to 0.14 updates Core with it (clouddrive's own host steps). The
  suite passes against the installed vendor (ddd-clouddrive 0.14.0, ddd 3.59.0).
- Skills new or updated, their `description` triggers: no new skill; the description names ddd-clouddrive 0.11-0.14,
  triggers unchanged.
- Findings: none. Version: 0.8.7 (a widened dependency range, no code and no runner change;
  `MINIMUM_CONTRACT_VERSION` stays 0.8.0).
- Trigger questions:
  1. "Composer refuses ddd-clouddrive 0.14 beside ddd-agent-sandbox" → `ddd-module-agent-sandbox-specialist`; fixed in
     0.8.7, which allows 0.11 to 0.14.
  2. "Does the sandbox need `JWT_HASH_KEY` or `CLOUDDRIVE_CONTENT_TOKEN_SECRET` after the clouddrive 0.14 update?" →
     `ddd-module-agent-sandbox-specialist` (row Drive store, CHANGELOG 0.8.7); the sandbox reads no content token, the
     key is a host step of ddd-clouddrive 0.14.0 for its content URLs.
  3. "Can the sandbox's drive store run on ddd-clouddrive 0.14?" → `ddd-module-agent-sandbox-specialist` (row Drive
     store); yes from 0.8.7.

## Open points

None.

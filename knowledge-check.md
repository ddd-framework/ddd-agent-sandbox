# Knowledge check 3.8.0

Version: 3.8.0
Since: v3.7.0

## Changelog entries

- **feat: `nodeProjects` in `image.yaml`.** A project folder's locked dependencies (`package.json` with `pnpm-lock.yaml` or `package-lock.json`) are installed into a folder `/opt/<name>` of the project's image (`SandboxImageNodeProject`, `SandboxImageNodeProjects`, `SandboxImageConfig::$nodeProjects`), so a session without network can type-check and test the project's own sources. The lockfile counts for the image's hash; install scripts do not run; a `.npmrc` is never copied. — README.md › "A project's sandbox" (`nodeProjects` with `{source, target, pnpm}`, the lockfile choice, no install scripts, no `.npmrc`, `node_modules` link of a session); `ddd-module-agent-sandbox-specialist` › "Images" row (keys, target rule, exact pnpm version, lockfile constants, the value object and set, hash); the example in the class docblock of `SandboxImageConfigService`; `tests/Domain/Sandboxes/SandboxImageConfigServiceTest.php`
- **fix: `npm` in `image.yaml` no longer calls npm in the runner image**, which has the node binary only. Node packages are installed in a stage of their own (`SandboxImageConfigService::NODE_BUILD_IMAGE`) below `SandboxImageConfigService::NPM_PACKAGES_DIRECTORY` and copied; their programs are linked into `/usr/local/bin`, their libraries are found by `require()` (`NODE_PATH`). Install scripts of these packages no longer run. — README.md › "A project's sandbox" (`npm`: below `/opt/npm-packages`, programs in `/usr/local/bin`, libraries on `NODE_PATH`); `ddd-module-agent-sandbox-specialist` › "Images" row (build stage, `NPM_PACKAGES_DIRECTORY`, `NODE_PATH`); `SandboxImageConfigServiceTest`

## New symbols

| Symbol | Declared in | Knowledge |
|---|---|---|
| `SandboxImageConfig::$nodeProjects` | src/Domain/AI/Entities/Sandboxes/SandboxImageConfig.php | .claude/skills/ddd-module-agent-sandbox-specialist/SKILL.md |
| `SandboxImageConfigService::EXACT_VERSION_PATTERN` | src/Domain/AI/Services/Sandboxes/SandboxImageConfigService.php | .claude/skills/ddd-module-agent-sandbox-specialist/SKILL.md |
| `SandboxImageConfigService::NODE_BUILD_IMAGE` | src/Domain/AI/Services/Sandboxes/SandboxImageConfigService.php | .claude/skills/ddd-module-agent-sandbox-specialist/SKILL.md |
| `SandboxImageConfigService::NODE_PROJECT_KEYS` | src/Domain/AI/Services/Sandboxes/SandboxImageConfigService.php | .claude/skills/ddd-module-agent-sandbox-specialist/SKILL.md |
| `SandboxImageConfigService::NODE_PROJECT_TARGET_PATTERN` | src/Domain/AI/Services/Sandboxes/SandboxImageConfigService.php | .claude/skills/ddd-module-agent-sandbox-specialist/SKILL.md |
| `SandboxImageConfigService::NPM_PACKAGES_DIRECTORY` | src/Domain/AI/Services/Sandboxes/SandboxImageConfigService.php | .claude/skills/ddd-module-agent-sandbox-specialist/SKILL.md |
| `SandboxImageNodeProject` | src/Domain/AI/Entities/Sandboxes/SandboxImageNodeProject.php | .claude/skills/ddd-module-agent-sandbox-specialist/SKILL.md |
| `SandboxImageNodeProjects` | src/Domain/AI/Entities/Sandboxes/SandboxImageNodeProjects.php | .claude/skills/ddd-module-agent-sandbox-specialist/SKILL.md |

## Knowledge pass (a fresh session, not the one that built the change)

- Checked by: a fresh session that did not build the change. `git log v3.7.0..HEAD`: `e554bae` (value object and set,
  `SandboxImageConfig`, `SandboxImageConfigService`, its test, README, specialist skill, CHANGELOG). Read the
  `## Unreleased` entries and the net diff.
- Verified against code: `nodeProjects` and `npm` are refused without `base: full`; an entry takes only
  `source`, `target`, `pnpm`; `source` must be a safe relative path and hold `package.json` and the lockfile;
  `target` matches `/opt/<name>`, is not `/opt/node`, `/opt/pw-browsers` or `/opt/npm-packages` and is unique
  (`findByTargetDirectory()`); `pnpm` is an exact `x.y.z`, with it `pnpm-lock.yaml` (plus `pnpm-workspace.yaml` when
  present) is taken, without it `package-lock.json`; only those files reach the build context (`node-projects/<n>/`),
  never a `.npmrc`; the build stage runs `pnpm install --frozen-lockfile --ignore-scripts` or
  `npm ci --ignore-scripts`, and `npm -g --prefix /opt/npm-packages --ignore-scripts`; the final image only copies
  from the stage. The lockfile bytes and the entries enter the configuration hash.
- Skills new or updated, their `description` triggers: `ddd-module-agent-sandbox-specialist` "Images" row now names
  `NODE_PROJECT_KEYS`, `NODE_PROJECT_TARGET_PATTERN`, `EXACT_VERSION_PATTERN`, the `LOCKFILE_*` constants,
  `SandboxImageConfig::$nodeProjects` and `findByTargetDirectory()` beside what the change already added. The
  description already routes `image.yaml` and `build-image` here; it is at its length limit, so no trigger was added.
- References and READMEs updated: none in this pass; README.md › "A project's sandbox" (from the change) covers both
  entries. runner/README.md says project software comes through `image.yaml`, still true.
- Stale knowledge removed (renamed or removed symbols, contradictions, packages that link here): no text left saying
  `npm` packages are installed with `npm install -g` in the runner image or that a project image only adds
  apt/python/npm. The docblock of `SandboxBuildImage` listed the build context as `fonts/, files/`: now with
  `node-projects/`. `runner/Dockerfile` named a command `app:agent-sandbox:render-image` that does not exist: now
  `app:agent-sandbox:build-image`. CHANGELOG heading of the previous release checked: `## 3.7.0 (2026-12-21)`.
- Open, not a defect: the runner image's own `/node_modules` link (to `/opt/node/node_modules`) and `NODE_PATH`
  (`/opt/npm-packages/lib/node_modules`) both resolve; a library in both is taken from the nearer `node_modules`.
- Standards (`ddd-standards`): no token, signed link, secret, setting or env variable of the application added
  (`NODE_PATH` is an image variable of Node, not a setting).

## Trigger questions

A session given only the skill descriptions; the skill it picked:

| Question | Picked | Expected |
|---|---|---|
| The agent's sandbox has no network, so `tsc` on our web app's sources fails for missing dependencies; how do I put the project's locked `node_modules` into the sandbox image? | ddd-module-agent-sandbox-specialist | ddd-module-agent-sandbox-specialist |
| Building our project sandbox image from image.yaml fails with "npm: not found" on the `npm` packages; which version fixes it and where do the packages land? | ddd-module-agent-sandbox-specialist | ddd-module-agent-sandbox-specialist |

# Knowledge check 2.0.3

Version: 2.0.3
Since: v2.0.2

## Changelog entries

- **Compatibility: works beside `mgamadeus/ddd-agents` 2.0** (Composer `require-dev` `^1.0 || ^2.0`, `conflict`
  `<1.0.0 || >=3.0.0`; ddd-clouddrive stays `<1.0.0 || >=2.0.0`) — `README.md` "Agent part", "Drive store" (list and
  section), "Long commands as background jobs"; `ddd-module-agent-sandbox-specialist` SKILL.md row "Drive store" and
  rule "ddd-agents and ddd-clouddrive range"; `docs/operations.md` "Upgrade to 2.0" step 1; `composer.json` `suggest`
  text of ddd-agents.
- **docs(runner): `ipcs` under gVisor** (lists no SysV objects even while they exist; check by `/dev/mqueue` and a
  fresh session) — `runner/README.md` "Session namespaces" › **Release** (the probe paragraph, after the SysV counting).
- **docs: the ddd-agents range in the knowledge** — the same places as the compatibility entry.

## New symbols

None: no PHP or TypeScript symbol changed since v2.0.2 (only `composer.json`, `CHANGELOG.md` and Markdown).

## Knowledge pass

Session that did not build the change, over `git diff v2.0.2..HEAD`, `## Unreleased`, README, `runner/README.md`,
`docs/operations.md` and the skill.

- **Compatibility (checked):** `conflict` and `require-dev` agree (1.x or 2.x of ddd-agents). The knowledge still said
  "ddd-agents 1.x" in four README places, two skill places and `docs/operations.md`, and the skill rule named the
  conflict `<1.0.0 || >=2.0.0` for both packages: all now name 1.x or 2.x, the rule names both conflicts separately.
  The Composer `suggest` text of ddd-agents said `^1.0.0`; now `^1.0.0 || ^2.0.0`. The claim that nothing in the sandbox
  uses what ddd-agents 2.0 removed is the changelog's; this pass did not re-run the suite against 2.0.
- **Runner doc (checked):** consistent with the surrounding text (SysV counted by `shmctl`/`msgctl`/`semctl` where
  `/proc/sysvipc` is missing); no code change.
- **Version fields of the release:** `composer.json`, `web/package.json`, `web/i18n-keys.json`, SKILL.md
  `metadata.version`, `SandboxRunnerContract::CONTRACT_VERSION`, `deploy/k8s/base/kustomization.yaml` and
  `deploy/k8s/broker/kustomization.yaml` `newTag`; `MINIMUM_CONTRACT_VERSION` stays 0.8.0.
- **Standards:** no token, secret, setting or foreign-input path touched.
- Skills updated: `ddd-module-agent-sandbox-specialist` (row "Drive store", range rule); description unchanged (it
  routes installing and upgrading beside ddd-agents).
- References and READMEs updated: `README.md`, `docs/operations.md`, `runner/README.md`, CHANGELOG.md.
- Stale knowledge removed: "ddd-agents 1.x" as the only supported range.

## Trigger questions

| Question | Skill picked |
|---|---|
| "Can we update to ddd-agents 2.0 while keeping the agent sandbox, or does Composer block it?" | `ddd-module-agent-sandbox-specialist` (rule "ddd-agents and ddd-clouddrive range") |
| "`ipcs -q` shows nothing inside the gVisor runner but the release check reports a SysV object. Who is right?" | `ddd-module-agent-sandbox-specialist` (runner contract → `runner/README.md` "Session namespaces" › Release probe) |

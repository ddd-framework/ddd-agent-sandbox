# Knowledge check 0.6.1

Version: 0.6.1
Since: v0.6.0

## Changelog entries

- **Runs beside ddd-agents 0.15 and ddd-clouddrive 0.11** (Composer dev floors `^0.15.0` / `^0.11.0`, conflict outside
  `>=0.15.0 <0.16.0` and `>=0.11.0 <0.12.0`; no change of the runner protocol, `MINIMUM_CONTRACT_VERSION` stays 0.6.0,
  `CONTRACT_VERSION` 0.6.1, runners 0.6.0 keep serving) — README › Installation / "Drive store" (intro and "Rollout
  order": a patch without protocol change needs no runner rollout) and › "Runner contract"; skill
  `ddd-module-agent-sandbox-specialist`: row "Drive store" (beside ddd-agents 0.15 and ddd-clouddrive 0.11), the
  description ("drive store on ddd-clouddrive 0.11") and Troubleshooting rows "`contract … does not serve this
  package`" and "a drive workspace stays in the manifest store after the move to ddd-clouddrive 0.11"

## New symbols

None.

## Knowledge pass (a fresh session, not the one that built the change)

- Checked by: a fresh session that did not build the change; read `git diff v0.6.0` (composer.json,
  `SandboxRunnerContract`, version fields, CHANGELOG, README, skill) and checked the statements against
  `SandboxRunnerContract` (`CONTRACT_VERSION` 0.6.1, `MINIMUM_CONTRACT_VERSION` 0.6.0).
- Skills new or updated, their `description` triggers: no new skill. `ddd-module-agent-sandbox-specialist` description
  already names the drive store on ddd-clouddrive 0.11 and the rollout-order trigger; Troubleshooting row for the
  contract mismatch now says runner 0.6.0 beside package 0.6.1 still serves.
- References and READMEs updated: README › Drive store › "Rollout order" (patch without protocol change needs no
  runner rollout). runner/README, AGENTS.md and web/ need no change (protocol unchanged; "runner first" holds for
  protocol minors).
- Stale knowledge removed: Troubleshooting row still named ddd-clouddrive 0.10 as the current drive service client.
  Statements "from 0.6.0 …" and the 0.6.0 changelog are history and stay.
- Trigger questions (1–2 per feature, a fresh session picks the right skill):
  1. "Do I have to redeploy the sandbox runner for 0.6.1?" → `ddd-module-agent-sandbox-specialist` ("choosing the
     runner image tag or rollout order"); README › Drive store › Rollout order: no, runners 0.6.0 keep serving.
  2. "Which ddd-agents and ddd-clouddrive versions does ddd-agent-sandbox 0.6.1 run with?" → same skill (description
     "drive store on ddd-clouddrive 0.11"); row "Drive store": ddd-agents 0.15, ddd-clouddrive 0.11.

# Knowledge check 3.4.2

Version: 3.4.2
Since: v3.4.1

## Changelog entries

- **fix: drive transfers are background calls.** The broker's transfer role forwarded a runner's drive transfers (saves and restores of a sandbox's files) without `X-Drive-Call-Class`, so the drive service took them as interactive: they used the interactive slots and request budget a person's calls need. The broker now sets `X-Drive-Call-Class: background` on every transfer that names no class, and keeps a class the caller sends (`broker/transfer.go`). — `ddd-module-agent-sandbox-specialist` SKILL.md (bullet "Call class of transfers"); `broker/README.md` › Transfer (`X-Drive-Call-Class: background` set when the runner sends no class); `broker/transfer.go` comments; covered by `broker/transfer_call_class_test.go`
- **Broker image:** the change is in the broker (`broker/transfer.go`); roll out the broker image of this release on the transfer deployment (`deploy/k8s/broker`, `deployment-transfer.yaml`). The runner image and the PHP package need nothing; no setting, no schema step. — CHANGELOG › Host / operator (corrected in this pass: the entry said "Nothing to do", but the change is in the broker image); `ddd-module-agent-sandbox-specialist` SKILL.md (bullet "Call class of transfers") (rollout of the broker image, added in this pass); `deploy/k8s/broker` (`deployment-transfer.yaml`, image tag in `kustomization.yaml`)
- **Takes effect with ddd-clouddrive-server 3.7.0:** a drive server 3.7.0 counts transfers against the tenant's `limits.backgroundRequestsPerMinute` (unset: a counter of its own of `requestsPerMinute`) instead of the interactive `requestsPerMinute`. A server from 3.3.0 up to 3.6.0 already puts them on its background slots but still counts them against `requestsPerMinute`; older servers ignore the header. Either rollout order works. — `ddd-module-agent-sandbox-specialist` SKILL.md (bullet "Call class of transfers") (budget from ddd-clouddrive-server 3.7.0, slots from 3.3.0; added in this pass); the server side: ddd-clouddrive-server `docs/operations.md` › Tenants › Limits and › Rollout / Upgrade › 3.7.0 step 4
- **A class the runner names is kept:** the broker sets `background` only when the transfer carries no class (or an empty one). A transfer path lies below `/drive-content/workingCopies/`, where the drive treats `preview` as interactive, so no class reaches the drive's preview lane or budget; the credential, path and host checks of the transfer role are unchanged. — `broker/README.md` › Transfer ("an explicit class is kept"); `ddd-module-agent-sandbox-specialist` SKILL.md (bullet "Call class of transfers"). Entry added in this pass after the review of the caller-named class

## New symbols

None: no public symbol is new since v3.4.1.

## Knowledge pass (a fresh session, not the one that built the change)

Checked by a session that did not build the change, over `git diff v3.4.1..HEAD` (87d40d3), `## Unreleased`,
`broker/README.md`, the developer skill, `broker/transfer.go` (`serveTransfer`, `stripHopAndForwarding()` in
`broker/edge.go`) and the runner's transfer client (`runner/drive_transfer.go`), against ddd-clouddrive-server 3.7.0
(`DriveTenantRequestRate::findBudgetOfServerParameters()`, `DriveAdmissionSlotFile`).

- **Version:** 3.4.2, a patch: one broker fix, no PHP change, no new public symbol.
- **Rollout (corrected in this pass):** the entry said "Nothing to do", but the fix lives in the broker binary: the
  broker image of 3.4.2 must reach the transfer deployment. At release, `newTag` of `deploy/k8s/broker/kustomization.yaml`
  (and `deploy/k8s/base`) is moved with the version fields. Effect needs ddd-clouddrive-server 3.7.0 for the budget
  (3.3.0+ for the slots); both orders work.
- Skills new or updated, their `description` triggers: no new skill. `ddd-module-agent-sandbox-specialist` SKILL.md
  bullet "Call class of transfers" (with the change; server versions and the broker image rollout added in this pass).
  The description already routes "broker", "transfer", "drive"; not extended.
- References and READMEs updated: `broker/README.md` › Transfer (with the change); CHANGELOG Host / operator (this pass).
- Stale knowledge removed (renamed or removed symbols, contradictions, packages that link here): no doc of this
  package said transfers are interactive. ddd-clouddrive-server said "the sandbox runner's transfers send no class"
  (its skill and changelog): corrected there in its 3.7.0 knowledge pass. No symbol renamed or removed.
- Trigger questions (1–2 per feature, a fresh session picks the right skill):
  - "Sandbox saves make the drive answer 429 REQUEST_RATE_EXCEEDED for people's calls" →
    `ddd-module-agent-sandbox-specialist` (Call class of transfers: background from 3.4.2, server 3.7.0 budget).
  - "Do I need to redeploy anything for the transfer call class fix?" → `ddd-module-agent-sandbox-specialist`
    (broker image on the transfer deployment; CHANGELOG Host / operator).
- Review findings of this pass (code; reported to the maintainer, not fixed here):
  - **Can a caller force a class that bypasses something? No.** The header is set after the hop-by-hop strip, so a
    `Connection: X-Drive-Call-Class` cannot remove the default. A runner may name `interactive` (moves its transfer
    onto the tenant's own interactive slots and budget, as before 3.4.2) or `preview`; transfer paths are restricted to
    `/drive-content/workingCopies/`, where the drive's nginx sets no preview lane and the admission counts `preview`
    as interactive, so neither the preview lane nor the preview budget is reachable. Credential replacement, path,
    host, token and admission checks of the broker are unchanged. The class only moves calls between budgets of the
    same tenant.
  - **Low:** any non-empty value is kept, also an unknown one (`foo`), which the drive then takes as interactive. A
    stricter rule (keep only `interactive` / `background`, else `background`) would make the default hold for junk
    values; the runner itself sends no class today (`runner/drive_transfer.go` sets only the drive token, the
    transfer token and the headers of the server-issued plan).
  - Tests of this pass: `go test ./...` in `broker/` OK; `vendor/bin/phpunit --testsuite unit` 310 tests OK.

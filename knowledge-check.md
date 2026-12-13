# Knowledge check 3.5.0

Version: 3.5.0
Since: v3.4.4

## Changelog entries

- **feat: every workspace call stores whether it claimed or restarted a sandbox session and how long the claim
  took.** — `ddd-module-agent-sandbox-specialist` SKILL.md, row "Session facts of a call (stored)" (the five tools,
  the three metric keys and constants, `SandboxShellMCPPackage::reportSessionMetricsOfCall()`, ddd-agents with call
  metrics or nothing, `turnEnd` `toolCallMetrics`, `app:agent:inspect <id> --no-transcript --tool-metrics`); in this
  pass the description gains the trigger "sessions are busy or claimed often"; CHANGELOG › Host / operator (metrics
  stored only beside ddd-agents ≥ 2.22.0; written in this pass)
- **fix: a shell that claimed its session answers `claimedSession: true`.** — same skill row (the facts of the whole
  call `SandboxWorkspacesService::$callClaimedSession` / `SandboxWorkspacesService::$callClaimMilliseconds`, reset by
  `startCallTimings()`, kept when a later lookup of the call finds the session it claimed; an attach is no claim);
  test `tests/Presentation/SandboxShellSessionMetricsTest.php`

## New symbols

All members of classes the tag had, each named in the skill row "Session facts of a call (stored)":

- `SandboxShellMCPPackage::METRIC_CLAIMED_SESSION`
- `SandboxShellMCPPackage::METRIC_RESTARTED_SESSION`
- `SandboxShellMCPPackage::METRIC_CLAIM_MS`
- `SandboxShellMCPPackage::reportSessionMetricsOfCall()`
- `SandboxWorkspacesService::$callClaimedSession`
- `SandboxWorkspacesService::$callClaimMilliseconds`

Not counted (protected): `SandboxWorkspacesService::noteClaimOfCall()`, `SandboxShellMCPPackage::$metricsProvenanceOfCall`,
named by the changelog's Host part.

## Knowledge pass (a fresh session, not the one that built the change)

Checked by a session that did not build the change, over `git diff v3.4.4..HEAD` (44e2dc5), `## Unreleased`,
`finishResponse()` and the five workspace tools of `SandboxShellMCPPackage`, `ensureSession()`, `claimAndRestore()`,
`claimLiveSession()` and the restart path of `SandboxWorkspacesService`, and ddd-agents `main` (unreleased 2.22.0:
`AgentToolCallProvenance::reportMetric(string, int)`, stored by `AgentToolCallExecutionService` also in a forked child).

- **Version:** 3.5.0, a minor: a new stored fact for hosts beside ddd-agents 2.22.0, plus a fix of the answer fields.
- **No breaking change (checked with `git diff v3.4.4 -- src`):** no signature removed or changed; added are the six
  public members above, one protected method and one protected property. The changelog had no Host part; written in
  this pass (metrics only with ddd-agents ≥ 2.22.0, nothing to do otherwise).
- Skills new or updated, their `description` triggers: no new skill; the developer skill's row "Session facts of a
  call (stored)" came with the change; in this pass its description names "sessions are busy or claimed often" (room
  made by dropping the vendor prefix and "session" before namespaces; 1,021 characters).
- References and READMEs updated: none needed; README and `docs/operations.md` describe neither the answer fields
  `claimedSession` / `claimMs` nor the timing lines.
- Stale knowledge removed: none found; no document names `lastCallClaimedSession` or `lastClaimMilliseconds`, which
  stay (per lookup) and are no longer read by the answer.
- Standards (`ddd-standards`): no token, link, secret or setting touched.
- Trigger questions (1–2 per feature, a fresh session picks the right skill):
  - "How often did the turns of a finished agent run claim or restart a sandbox session, and what did the claims
    cost?" → `ddd-module-agent-sandbox-specialist` (row "Session facts of a call (stored)",
    `app:agent:inspect <id> --tool-metrics`).
  - "A shell call answers `claimedSession: false` although it was the first call and took seconds to start; is the
    flag wrong?" → `ddd-module-agent-sandbox-specialist` (same row: the facts of the whole call since
    `startCallTimings()`; fixed in 3.5.0).
- Review findings of this pass (reported to the maintainer, not changed here):
  - **Parallel calls (none found):** ddd-agents runs the parallel-safe calls of one response in child processes
    (`AgentToolCallForkJoinService`, `app:agent:execute-tool-call`), each with its own container, so the per-call
    state of the service and the package is never shared; inline calls run one after another. Every reporting tool
    resets the state at its start (`startCallTimings()`) and `finishResponse()` takes and clears the provenance, so
    nothing carries into the next call or session.
  - **Method guard:** `method_exists($agentToolCallProvenance, 'reportMetric')` on the instance is right for 2.21
    (no method: nothing reported) and 2.22 (`reportMetric(string, int)`; the three values are ints, `claimMs`
    clamped at 0).
  - **Claim fix:** `noteClaimOfCall()` runs only after a claim finished (manifest restore stored, or a live claim the
    store finished); an attach to a sandbox the service held returns before it, a claim that fails throws before it.
    A call that loses its session and claims again reports claimed 1 and restarted 1 with the time of both claims
    summed, which is what happened. No false claim found.
  - **Low:** `viewWorkspaceImages` sets `$metricsProvenanceOfCall` but answers without `finishResponse()`, so it
    reports nothing and the reference stays until the next workspace call overwrites it (harmless; the skill lists
    five tools, correct). A call that throws reports no metrics, also when it claimed first (the claim time of a
    failing call is not stored).
  - Tests of this pass: `vendor/bin/phpunit` 316 tests OK, 2 skipped (the new metrics test needs ddd-agents with
    `reportMetric()`; the lock holds 2.21.0); against ddd-agents `main` (cc50b2c, the source copied into a scratch
    copy's vendor) 316 tests OK, none skipped. `ddd-knowledge-check release` OK (6 new symbols, 6 named) except the
    version name (3.4.4 until the release bump); `ddd-server-messages build --check` 31 server messages, 0 problems.

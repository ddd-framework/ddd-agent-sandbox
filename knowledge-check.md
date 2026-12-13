# Knowledge check 3.6.0

Version: 3.6.0
Since: v3.5.0

## Changelog entries

- **fix: a workspace call that times out keeps its claim facts.** — `ddd-module-agent-sandbox-specialist` SKILL.md,
  row "Session facts of a call (stored)" (reported right after a claim or a restart and again at the call's end, the
  facts of the whole call each time, a key reported again replaced; the port `SandboxCallSessionFactsListener`, set
  per call with `SandboxWorkspacesService::setCallSessionFactsListener()`, the package the listener from the start of
  a workspace call to `finishResponse()`); in this pass the row gains that keeping the facts after a throw needs a
  ddd-agents after 2.22.0; CHANGELOG › Host / operator (written in this pass); tests
  `tests/Presentation/SandboxShellSessionMetricsTest.php`

## New symbols

- `SandboxCallSessionFactsListener` (new interface) — skill row "Session facts of a call (stored)", changelog
- `SandboxWorkspacesService::setCallSessionFactsListener()` — same row, changelog

Not counted by the tool, named anyway: `SandboxShellMCPPackage::noteSessionFactsOfCall()` (the interface's method on
the package; changelog Host part). Protected, named by the changelog's Host part:
`SandboxWorkspacesService::announceSessionFactsOfCall()`, `SandboxWorkspacesService::$callSessionFactsListener`,
`SandboxShellMCPPackage::beginSessionMetricsOfCall()`.

## Knowledge pass (a fresh session, not the one that built the change)

Checked by a session that did not build the change, over `git diff v3.5.0..HEAD` (8d06c76), `## Unreleased`,
`noteClaimOfCall()`, the restart path and `announceSessionFactsOfCall()` of `SandboxWorkspacesService`, the six
workspace tools and `finishResponse()` of `SandboxShellMCPPackage`, ddd-agents 2.22.0
(`AgentToolCallProvenance::reportMetric()`, `ToolCallMetrics::setMetric()` replaces a key) and ddd-agents `main`
(unreleased: the execution applies the reported metrics in its clean-up, so a throw keeps them).

- **Version:** 3.6.0, a minor: a new port and public method for hosts.
- **No breaking change (checked with `git diff v3.5.0 -- src`):** no signature removed or changed; added are the
  interface, two public methods (one of them the interface's on the package) and three protected members. A host
  subclass of the package declaring its own `noteSessionFactsOfCall()` with another signature would clash (noted in
  the Host part).
- **Changelog Host part (written in this pass):** the entry said "2.22.0 or later" stores the facts after a throw;
  ddd-agents 2.22.0 applies the metrics only after a call that returns (`applyReportedMetrics()` after the clean-up),
  so keeping them after a throw needs the ddd-agents release after 2.22.0. Corrected in the entry, the Host part and
  the skill row.
- Skills new or updated, their `description` triggers: no new skill; the developer skill's row came with the change,
  amended here (ddd-agents version); the description already names "sessions are busy or claimed often".
- References and READMEs: none needed; README and `docs/operations.md` describe neither the metrics nor the listener.
- Stale knowledge removed: the version statement above; no other document named the old end-only report.
- Standards (`ddd-standards`): no token, link, secret or setting touched.
- Trigger questions (a fresh session picks the right skill):
  - "A shell call timed out after the sandbox claimed a session; why does its tool row still show
    `sandbox.claimedSession` and `sandbox.claimMs`, and which ddd-agents do I need for that?" →
    `ddd-module-agent-sandbox-specialist` (row "Session facts of a call (stored)").
  - "How do I hear the claim and restart facts of a workspace call as they happen, from my own code?" →
    `ddd-module-agent-sandbox-specialist` (same row: `SandboxCallSessionFactsListener`,
    `SandboxWorkspacesService::setCallSessionFactsListener()`).
- Review findings of this pass (reported to the maintainer; the first two fixed after the pass, see "Findings fixed"):
  - **Listener not removed on a throw (no try/finally):** `finishResponse()` is the only place that removes the
    listener and clears `$metricsProvenanceOfCall`. A tool that throws leaves the package as the service's listener,
    pointing at the finished call's provenance; the next workspace tool overwrites it, but a claim in the same process
    outside a workspace tool (the settled-turn flush, the picture reader, the exec job provider, the eval participant)
    reports onto the old call's provenance. ddd-agents stores the provenance's metrics object itself on the row
    (`applyReportedMetrics()` assigns it), so a later save of that row could carry the foreign claim. Not observed
    end to end; reproduced in a scratch test (a claim after the call reached the old provenance).
  - **viewWorkspaceImages (new behaviour, counts twice):** it calls `beginSessionMetricsOfCall()` but neither
    `startCallTimings()` nor `finishResponse()`. In 3.5.0 it reported nothing; now a claim inside it reports through
    the listener with the previous call's `callClaimMilliseconds` (and restart flag) still added, and the listener stays
    set after it on every path. Scratch test: a shell call, `callClaimMilliseconds` set to 777, then a view call that
    claims stored `sandbox.claimMs` 777 on the view's row; `turnEnd` sums both rows, so the earlier claim counts twice.
    The skill row lists five tools (correct for the end report, not for the listener).
  - **Listener failure non-fatal:** yes, `announceSessionFactsOfCall()` catches `Throwable` and logs a warning; the
    end report in `finishResponse()` is not wrapped, but `reportMetric()` does not throw.
  - **Twice within one call:** no; every report carries the whole call's values and `ToolCallMetrics::setMetric()`
    replaces a key (2.22.0 and `main`). Parallel calls run in forked children with their own container, so no listener
    crosses calls there.
  - Tests of this pass: `vendor/bin/phpunit` 319 tests OK, none skipped (ddd-agents 2.22.0 installed);
    `ddd-knowledge-check release` OK (2 new symbols, 2 named, 0 findings); `ddd-server-messages build --check` 31
    server messages, 0 problems.

## Findings fixed (after the pass)

- **Listener not removed on a throw:** every workspace tool ends its session metrics in a `finally`
  (`SandboxShellMCPPackage::endSessionMetricsOfCall()`: the whole call's facts once more, then the provenance and the
  service's listener are cleared). Test `SandboxShellSessionMetricsTest::testAToolThatThrowsLetsGoOfTheCallSoAForeignClaimNeverReachesIt`
  (a tool throws, a foreign claim follows, the old call keeps 0).
- **viewWorkspaceImages counts twice:** `SandboxShellMCPPackage::beginSessionMetricsOfCall()` empties the call's facts
  (`startCallTimings()`) for every tool, and the view ends in the same `finally`. Test
  `SandboxShellSessionMetricsTest::testAViewCallAfterAShellCallReportsOnlyItsOwnClaim` (777 ms left by the shell call
  never reach the view's row). The skill row now names the six tools and the start / end pair.

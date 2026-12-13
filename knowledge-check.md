# Knowledge check 3.4.4

Version: 3.4.4
Since: v3.4.3

## Changelog entries

- **fix: a sub-agent's shell calls no longer pull the drive at every switch.** The session state remembers the last
  `SandboxDriveSessionState::MAX_PULLED_TURN_MARKS` (32) pulled turns, so calls of the parent and its sub-agents that
  take turns at one workspace pull once per turn; the pull-mark consume no longer reads the working copy first. —
  README "Drive store" › **Pull** (the turn marks, every new member by name, and in this pass: a sub-agent's files are
  already in the shared workspace, another writer's change in the middle of a turn comes in with the pull mark or
  `drive pull`); `ddd-module-agent-sandbox-specialist` SKILL.md "Drive store" bullet (once per turn of the parent and
  of each sub-agent, `SandboxDriveSessionState::hasPulledTurn()`); count test
  `tests/Domain/Sandboxes/Drive/SandboxDriveSubAgentTurnPullCountTest.php`
- **Host / operator: nothing to do.** PHP only; no runner, broker or image change, no setting, no schema step; no
  public or protected signature changed. — CHANGELOG › Host / operator (with the change; checked in this pass)

## New symbols

All on `SandboxDriveSessionState` (members of a class the tag had), each named in README › **Pull**:

- `SandboxDriveSessionState::MAX_PULLED_TURN_MARKS`
- `SandboxDriveSessionState::$pulledTurnMarks`
- `SandboxDriveSessionState::hasPulledTurn()`
- `SandboxDriveSessionState::notePulledTurn()`
- `SandboxDriveSessionState::buildPulledTurnMark()`

Not counted (protected): `SandboxDriveWorkspaceStoreService::buildWorkingCopyReference()`, named by the changelog.

## Knowledge pass (a fresh session, not the one that built the change)

Checked by a session that did not build the change, over `git diff v3.4.3..HEAD` (d4bc57c), `## Unreleased`,
`prepareCall()` and the session state storage of `SandboxDriveWorkspaceStoreService`, ddd-clouddrive's
`DriveWorkingCopiesService::consumePullRequest()` (1.0.0, 1.1.0 and the 2.x in the lock) and the new test.

- **Version:** 3.4.4, a patch: fewer pulls and one drive read less per call, no new behaviour for hosts.
- **No breaking change (checked with `git diff v3.4.3 -- src`):** no signature removed or changed; added are the
  five public members above and one protected method. The changelog's Host part is correct as written.
- **Old cached state:** a state without `pulledTurnMarks` loads with an empty list; `hasPulledTurn()` still reads
  `pulledTurnsByConversation`, so the last pulled turn of an older process is kept (test
  `testAStateOfAnOlderProcessKeepsItsLastPulledTurn`). An older process that writes the state drops the marks: one
  extra pull, never a missed one.
- Skills new or updated, their `description` triggers: no new skill; the developer skill's "Drive store" bullet
  names the once-per-turn rule (with the change); its description already routes drive store and pull work.
- References and READMEs updated: README › **Pull** (with the change; in this pass the wrap fixed and one sentence on
  what a sub-agent shares and what a switch no longer brings in).
- Stale knowledge removed: none found; the class doc of `SandboxDriveWorkspaceStoreService`, `prepareCall()`'s doc,
  `SandboxLiveWorkspaceStore` and `SandboxWorkspacesService` still say "the first call of a turn", which holds.
- Standards (`ddd-standards`): no token, link, secret or setting touched.
- Trigger questions (1–2 per feature, a fresh session picks the right skill):
  - "A sub-agent's shell calls make the drive pull again every time the parent and the sub-agent alternate; is that
    expected?" → `ddd-module-agent-sandbox-specialist` ("Drive store": once per turn, `hasPulledTurn()`), README ›
    **Pull**.
  - "In the middle of a turn a file another writer stored does not show in the sandbox; when does it come in?" →
    `ddd-module-agent-sandbox-specialist` ("Drive store": the pull mark, `requestPull()`), README › **Pull**.
- Review findings of this pass (reported to the maintainer, not changed here):
  - **Stale workspace (none found):** a turn key is the message id the call answers (unique per tenant database), so
    a remembered mark never stands for a turn not yet pulled. The parent and its sub-agents work in one workspace
    (one session state per workspace key), so a sub-agent's files and its commits are already in the parent's files;
    a pull of the parent would bring nothing of the sub-agent. A sub-agent in another workspace never touched the
    parent's state, also before the change. Another writer's change in the middle of a turn was before only caught
    by chance (a switch pulled); the contract (README, skill) is the pull mark or `drive pull`, unchanged. Eviction
    past 32 marks and a lost concurrent write only add a pull.
  - **Pull noted before it runs (pre-existing, low):** `prepareCall()` stores the turn as pulled before
    `pullDrive()`; a failed pull is not retried in that turn (the call gets a note that `drive pull` tries again).
    Same as before the change, now for every turn of a delegation tree.
  - **Bounded, serialisable:** 32 strings of `<conversation key> <turn key>`, a list of strings in the cached array;
    the per-conversation map stays one entry per conversation key of the session, as before. Conversation keys carry
    no space, so the mark is unambiguous.
  - **Tenant scope:** the state's cache key carries `EntityManagerFactory::getActiveScopeCacheKeyPrefix()`; the
    marks are dropped with the session (a state of another runner session is not read).
  - **Consume by id:** ddd-clouddrive's `consumePullRequest()` uses only the id (`/workingCopies/<id>/pullRequest`)
    in 1.x and 2.x; a working copy that is gone answers 404, caught as before (no pull, a warning).
  - Tests of this pass: `vendor/bin/phpunit --testsuite unit` 314 tests OK; integration suite on MariaDB and
    PostgreSQL 2 tests OK each. `ddd-knowledge-check release` OK (5 new symbols, 5 named) except the version name
    (3.4.3 until the release bump); `ddd-server-messages build --check` 31 server messages, 0 problems.

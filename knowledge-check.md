# Knowledge check 1.0.2

Version: 1.0.2
Since: v1.0.1

## Changelog entries

- **fix(security): the runner's release no longer lets one session's leftovers reach the next account** (release
  race, wipe completeness, fail-closed, read-only root) — `runner/README.md` › "Release and wipe" (the five steps,
  the `broken` state, the writable paths under `readOnlyRootFilesystem`), the API table row of
  `DELETE /v1/sessions/{id}`; `ddd-module-agent-sandbox-specialist` SKILL.md, the session-rules bullet on the release
  and the troubleshooting row "`/healthz` `503` `state: broken` after a release"; `deploy/k8s/base/deployment.yaml`
  comments on the writable paths. The follow-up of this pass (nsenter-started processes killed directly, a kill
  before the wipe, `RUNNER_WIPE_DIRS` merged with the defaults) is in the same entry and in README steps 2 to 4.
- **docs(drive): own-drive files written after the session's first pull never arrive** — SKILL.md troubleshooting
  row "files written into the own drive after the session's first pull never arrive" (cause in
  ddd-clouddrive-server, nothing to do in this package).

## New symbols

None: no public PHP or TypeScript symbol is new since v1.0.1. The change is Go code of the runner
(`Session::startGated`, `Session::startSessionProcess`, `ipc.go`, `DefaultWipeDirs`), which the knowledge check does
not index; the README names the behaviour.

## Knowledge pass (a fresh session, not the one that built the change)

Done by a session that did not build the change, over `git diff v1.0.1..HEAD` and `## Unreleased`, with an
adversarial review of the security fix in code.

- **Verification in code:**
  - **Every start of a session process goes through the gate.** Shells and jobs (`startAdopted` →
    `startSessionProcess` → `startGated`), file read (`api.go` `readFile`), file write and every other session helper
    (`Session.helper` → `runHelperCommand` with `startGated`), spill writer (`spillOpener`), drive helpers
    (`driveHelper`), the memory watcher's `/dev/shm` removal. Ungated by design: `runner.runHelper` for `wipe`,
    `killall` and `ipcwipe` (the release itself) and the FUSE holder (its own uid, one per runner, not per session).
    `git merge-file` / `git diff` in `drive_helper.go` run inside a helper that already is the session uid.
  - **Found and fixed in this pass (separate `fix:` commit):** a shell or job in placeholder-FUSE mode starts as
    `nsenter`, the runner's own user, and switches to the session uid only after `setns`. A release in that moment
    missed it with the kill of the uid (`kill(-1)` as the session uid); the process then switched and could write
    while the wipe and its verification ran, or outlive the release (only the final kill could still catch it, and
    only if the switch had happened by then). Such processes are now recorded under the gate and killed directly
    (`os.Process.Kill`, pidfd-safe), and the release kills once more after the drain, before the wipe. Test
    `TestReleaseKillsSessionProcessesThatHaveNotSwitchedTheirUID` (fails without the fix).
  - **Found and fixed in this pass:** `RUNNER_WIPE_DIRS` replaced the default list, so a host override written for
    1.0.1 (`/tmp,/dev/shm`) silently dropped `/var/tmp`, `/run/lock` and `/dev/mqueue`. It now adds to the defaults
    (`TestWipeDirsOverrideKeepsTheDefaults`); the test runner sets its scratch list directly. CHANGELOG deploy note
    and README updated (a host with an override changes nothing).
  - **Calls admitted before the release:** counted in `inflight` (`Begin`/`observe` under the gate), drained before
    the wipe. Goroutines that outlive a call (exec and job finishers, the quota and memory watchers, upload and
    prefetch workers) start no process (gated) and transfers stop with the session's lifetime. A drive operation that
    took the drive mutex after `closeDrive` writes into the state directory only before the drain ends; `Wipe` clears
    that directory again. A paused `drive` CLI call ends when its exec ends (the shell is killed first).
  - **Read-only root:** every runner write target is below `/workspace` (`.runner`, drive index files) or `/tmp`
    (HOME `/tmp/home`, `RUNNER_DRIVE_STATE_DIR`, `RUNNER_DRIVE_SOCKET`, `RUNNER_FUSE_ROOT`, `TMPDIR` of the drive merge
    and diff scratch), plus cgroupfs (`/sys/fs/cgroup`, its own mount). Logs go to stdout, no pid files. The
    service-mode overlay and `render-deploy` build on `deploy/k8s/base`, so they inherit the setting.
  - **Fail-closed and the broker:** a failed release sets `broken`; `claim` refuses (`ErrRunnerBroken`, 503), the
    broker binds only runners its poll reports `idle` (a local `remove()` may mark it idle until the next poll; the
    bind is then refused and marked busy). `/healthz` answers 503, the liveness probe restarts the pod, the start
    wipes again (the IPC namespace and the volumes survive a container restart, the start wipe covers them).
  - **SysV IPC and the next session:** listing, removal and verification run while the state is `releasing`; no bind
    before `idle`; each session has its own uid. An object whose owner a session changed with `IPC_SET` keeps its
    creator uid and is removed as the creator.
  - **Open, not fixed (availability, not isolation):** a call that streams a large drive blob (`PUT`/`GET
    /drive/blobs/{sha256}`) from or to a slow client is not ended by the release; past the 15-s drain bound the pod
    leaves service. Worth a context on the blob copy in a later patch.
- **Gates:** runner `gofmt`, `go vet`, `go test -count=1 ./...` as root in `golang:1.27.4-trixie` (as CI) green;
  broker `go vet`, `go test -race` green; `ddd-knowledge-check release --since v1.0.1` green with every version field
  set to 1.0.2 for the run.
- **Skills new or updated, their `description` triggers:** `ddd-module-agent-sandbox-specialist` — body only (the
  release bullet, the `broken` troubleshooting row, the drive cursor row). The description (1,020 of 1,024
  characters) already names `/healthz` and session rules; no room and no need for a new trigger. No new skill.
- **References and READMEs updated:** `runner/README.md` › "Release and wipe" (steps 2–4 extended in this pass), the
  `DELETE` row; CHANGELOG entry.
- **Stale knowledge removed:** the CHANGELOG deploy note asking hosts to extend `RUNNER_WIPE_DIRS` (no longer needed);
  the older "wipes `/tmp` and `/dev/shm`" wording was already replaced in the build. `runner/test/integration.sh`
  still checks `/tmp` and `/dev/shm` only — a narrower test, not a wrong statement.
- **ddd-standards:** no own token, link or secret format; no setting moved into the environment (`RUNNER_*` are the
  runner image's own variables, unchanged in kind).
- **Trigger questions:**
  - "After a sandbox release the runner pod answers `/healthz` 503 with `state: broken` — what happened and what do I
    do?" → `ddd-module-agent-sandbox-specialist` (troubleshooting row "`state: broken` after a release",
    `runner/README.md` › "Release and wipe").
  - "Our runner manifest sets `RUNNER_WIPE_DIRS`; what do we change for `readOnlyRootFilesystem` and the new wipe
    directories?" → `ddd-module-agent-sandbox-specialist` (release bullet; CHANGELOG 1.0.2 deploy note).
  - "Files the agent saved to its own drive after the first pull never show up in `drive pull`" →
    `ddd-module-agent-sandbox-specialist` (troubleshooting row on the drive service's cursor).

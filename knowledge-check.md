# Knowledge check 2.0.1

Version: 2.0.1
Since: v2.0.0

## Changelog entries

- **fix(runner): loopback by netlink, minimum runsc release-20261102.0** (the start check no longer fails with
  `loopback: inappropriate ioctl for device` on that release; links read over netlink, a down `lo` brought up by
  `RTM_NEWLINK` with a bounded acknowledgement wait, the ioctl as fallback; `lo` read back and required to be the only
  link, a loopback device and up; a netlink answer that cannot be parsed fails the init; the error names the capability
  and the minimum release; `GVISOR_RELEASE` in the test script) — `runner/README.md` "Session namespaces" (network
  row, "gVisor releases", Tests); `docs/operations.md` "gVisor releases" and "Tests of a release";
  `ddd-module-agent-sandbox-specialist` SKILL.md rule "Session namespaces 2.0" and the troubleshooting row "the runner
  exits with code 2, `start check: … session init: loopback: inappropriate ioctl for device`"; `runner/loopback.go`
  header comment; `runner/test/gvisor-namespaces.sh` header.

The i18n translator hint (`60d65b8`) is not part of 2.0.1: the tag `v2.0.0` points at that commit, so it shipped with
2.0.0; its stray `## Unreleased` entry was removed.

## New symbols

None in PHP. The change is Go code of the runner (`runner/loopback.go`, not indexed); `runner/README.md` names its
behaviour, the error text and the supported runsc releases.

## Knowledge pass (a fresh session, not the one that built the change)

Over `git diff v2.0.0..HEAD`, `## Unreleased`, `runner/README.md`, `docs/operations.md` and the skill.

- **Review of `runner/loopback.go`** (correctness and security):
  - Namespace: `loopbackUp()` runs in the session init, a process started with `CLONE_NEWNET` (`sandbox.go`), so every
    thread and every socket it opens is in the session's new network namespace, never the runner's.
  - Dump: `syscall.NetlinkRIB` checks sequence and port id and stops at `NLMSG_DONE`; an `NLMSG_ERROR` there is an
    error. `parseLinkMessages` refuses short messages and short `ifinfomsg`.
  - Fixed: the attribute walk used `syscall.ParseNetlinkRouteAttr`, which panics on an unpadded last attribute; now
    an own bounds-checked walk (`linkNameOf`) that always advances (`rta_len >= 4`) and errors on any truncation.
  - Fixed: `RTM_NEWLINK` waited for the acknowledgement without a bound (the init then hung until the runner's 30-s
    start deadline with no reason); now `SO_RCVTIMEO` plus a 2-s deadline, `EINTR` retried, answers only from the
    kernel (sender port id 0) and with the request's sequence counted.
  - Fixed (fail closed): a second `lo`, or an `lo` without `IFF_LOOPBACK`, counted as the loopback; both now count as
    another link and fail the init.
  - Extra links fail the init; a missing `lo` (`--network=host`) fails it with its own message; an `lo` that stays down
    after a call without error fails it. File descriptors: both sockets are closed by `defer`, `SOCK_CLOEXEC` set.
  - Tests: crafted dumps (message longer than the dump, shorter than a header, without `ifinfomsg`, attribute length 0,
    below the header, past the message, link without a name, `NLMSG_ERROR` inside the dump), an unpadded last
    attribute, a multipart dump with `NLMSG_NOOP` and messages after `NLMSG_DONE`, second and fake `lo`.
- **Verified:** `go vet ./...` and `go test ./...` in `runner/` (golang:1.27.4-trixie); the loopback, start-up and W-S
  tests under runsc with `GVISOR_RELEASE=20261102.0` and the default release-20261207.3
  (`runner/test/gvisor-namespaces.sh`).
- **Version fields of the release:** `composer.json`, `web/package.json`, `web/i18n-keys.json`, SKILL.md
  `metadata.version`, `SandboxRunnerContract::CONTRACT_VERSION`, `deploy/k8s/base/kustomization.yaml` and
  `deploy/k8s/broker/kustomization.yaml` `newTag`; `MINIMUM_CONTRACT_VERSION` stays 0.8.0 (the HTTP contract did not
  change).
- **Compatibility ranges:** unchanged.
- **Standards:** no new token, secret, setting or foreign-input path; the netlink answers come from the sandbox kernel
  and are parsed with bounds anyway.
- Skills updated: `ddd-module-agent-sandbox-specialist` (rule "Session namespaces 2.0", troubleshooting row); its
  description already names "the runner exits at start or goes broken" (at the 1,024-character limit).
- References and READMEs updated: `runner/README.md` (network row and "gVisor releases" now describe the read-first
  order, the bounded wait and the `IFF_LOOPBACK` check), `docs/operations.md`, CHANGELOG.md.
- Stale knowledge removed: the Unreleased i18n entry (shipped in 2.0.0); nothing else contradicts.
- Host step: none; deploy the 2.0.1 runner image, no runsc upgrade.
- Trigger questions:
  - "Our sandbox runner exits with code 2: loopback: inappropriate ioctl for device" → `ddd-module-agent-sandbox-specialist`
    (troubleshooting row → deploy runner 2.0.1)
  - "Which gVisor runsc release does the sandbox runner need?" → `ddd-module-agent-sandbox-specialist`
    (→ `docs/operations.md` "gVisor releases": minimum release-20261102.0)
  - "The runner start fails with `session network namespaces need gVisor runsc …`" → `ddd-module-agent-sandbox-specialist`
    (troubleshooting row: older runsc or `--network=host`)

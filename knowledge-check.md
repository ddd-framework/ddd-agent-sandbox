# Knowledge check 2.0.1

Version: 2.0.1
Since: v2.0.0

## Changelog entries

- **fix(runner): loopback by netlink, minimum runsc release-20261102.0** (the start check no longer fails with
  `loopback: inappropriate ioctl for device` on that release; `lo` read back and required to be the only link and up;
  the error names the capability and the minimum release; `GVISOR_RELEASE` in the test script) — `runner/README.md`
  "Session namespaces" (network row, "gVisor releases", Tests); `docs/operations.md` "gVisor releases" and "Tests of a
  release"; `ddd-module-agent-sandbox-specialist` SKILL.md rule "Session namespaces 2.0" and the troubleshooting row
  "the runner exits with code 2, `start check: … session init: loopback: inappropriate ioctl for device`";
  `runner/loopback.go` header comment; `runner/test/gvisor-namespaces.sh` header.
- **fix(i18n): translator hint for the 2.0 public keys refusal** — `i18n/server-messages.json` only (the hint is the
  knowledge).

## New symbols

None in PHP. The change is Go code of the runner (`runner/loopback.go`, not indexed); `runner/README.md` names its
behaviour, the error text and the supported runsc releases.

## Knowledge pass (a fresh session, not the one that built the change)

Over `git diff v2.0.0..HEAD`, `## Unreleased`, `runner/README.md`, `docs/operations.md` and the skill.

- **Measured** (arm64, privileged helper container, runner core as in the pod: root with `SETUID`, `SETGID`, `KILL`,
  `no_new_privs`): release-20261102.0 makes `lo` of a new network namespace up (flags `0x49`), `SIOCSIFFLAGS` answers
  `ENOTTY`, `RTM_NEWLINK` is accepted; release-20261207.3 makes it down, both paths bring it up. On both a listener of
  the parent namespace is unreachable from the new one. `--network=host` gives a nested namespace no IP stack (refused
  with a precise message).
- **Verified:** W-S1, W-S4, W-S6, W-S7, W-S8, W-S9, the start-up tests and the loopback unit tests pass on both
  releases (`GVISOR_RELEASE=20261102.0|20261207.3 runner/test/gvisor-namespaces.sh`); the runner image built (in-image
  `go vet` and `go test`) logs `session namespaces ready` and `runner started` under both releases; runner 2.0.0 code
  reproduced the host's failure on release-20261102.0. The namespace is never given up: a link other than `lo`, a
  missing `lo` or an `lo` that stays down fails the init.
- **Version fields of the release:** `composer.json`, `web/package.json`, `web/i18n-keys.json`, SKILL.md
  `metadata.version`, `SandboxRunnerContract::CONTRACT_VERSION`, `deploy/k8s/base/kustomization.yaml` and
  `deploy/k8s/broker/kustomization.yaml` `newTag`; `MINIMUM_CONTRACT_VERSION` stays 0.8.0 (the HTTP contract did not
  change).
- **Compatibility ranges:** unchanged.
- **Standards:** no new token, secret, setting or foreign-input path.
- Skills updated: `ddd-module-agent-sandbox-specialist` (rule "Session namespaces 2.0", troubleshooting row); its
  description already names "the runner exits at start or goes broken" (at the 1,024-character limit).
- References and READMEs updated: `runner/README.md`, `docs/operations.md`, CHANGELOG.md.
- Stale knowledge removed: none contradicts (the README network row now says how `lo` comes up).
- Host step: none; deploy the 2.0.1 runner image, no runsc upgrade.
- Trigger questions:
  - "Our sandbox runner exits with code 2: loopback: inappropriate ioctl for device" → `ddd-module-agent-sandbox-specialist`
  - "Which gVisor runsc release does the sandbox runner need?" → `ddd-module-agent-sandbox-specialist`
    (→ `docs/operations.md` "gVisor releases")

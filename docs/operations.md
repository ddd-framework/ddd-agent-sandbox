# Operations

Deploy and upgrade steps of the sandbox service and the runner pool, and what the hardening of 1.1 measured. The
references are `runner/README.md` (runner, session namespaces, service mode) and `broker/README.md` (broker, keys,
ledger, transfer).

## Upgrade to 1.1 (single-tenant hardening)

1.1 changes the deployment: it is a breaking release for operators. A pool in **direct mode** (no broker) needs step 1
only. A pool in **service mode** needs every step, in this order.

1. **Runner image** of the release, rolled out first. Session namespaces are on by default: the pod runs under gVisor
   (`runtimeClassName: gvisor`) with `SETUID`, `SETGID`, `KILL`, a writable `/tmp` volume (session root mount point,
   session sockets) and a memory limit that leaves room for one session tmpfs (`RUNNER_SESSION_TMPFS_BYTES`, 256 MiB,
   beside `RUNNER_SESSION_MEMORY_LIMIT_BYTES`). The base `deploy/k8s/base/deployment.yaml` already does; a host's own
   manifest checks these. A runner that cannot create user namespaces exits with code 2 (`session namespaces
   unavailable`); `RUNNER_SESSION_NAMESPACES=0` is for development only. In service mode the runners get, beside the
   old `RUNNER_AUTH_PUBLIC_KEYS_FILE`, the public key files per audience (`RUNNER_DATA_PUBLIC_KEYS_FILE`,
   `RUNNER_INTERNAL_PUBLIC_KEYS_FILE`, `RUNNER_RECEIPT_PUBLIC_KEYS_FILE`, `RUNNER_STATUS_PUBLIC_KEYS_FILE`) and
   `RUNNER_REQUIRE_BOUND_TOKENS=0` for the switch-over (the shipped `service-mode/runner-patch.yaml` sets `1`: the
   overlay sets `0` until step 5). With `app:agent-sandbox:render-deploy`: set `publicKeysDirectory` (step 2's public
   key files) and `legacyPublicKeysFile` (the 1.0 `public-keys.json`) in `AI.Sandbox.runner.deploy.service`; the
   overlay then renders both. `publicKeysFile` alone is refused since 1.1.
2. **Keys per audience** (service mode): `broker keygen -audiences -kid <key id> -out <dir>` writes one signing key per audience (data,
   internal, receipt, transfer, status). Create the Secret `sandbox-signing-keys` (`<audience>-signing-key.pem`,
   `<audience>-key-id`; replaces `sandbox-signing-key`) and the ConfigMap `sandbox-auth-public-keys`
   (`<audience>-public-keys.json`). The broker no longer reads `BROKER_SIGNING_KEY_FILE`, `BROKER_SIGNING_KEY_ID`,
   `BROKER_PUBLIC_KEYS_FILE`; a start with only these is refused and names the new variables.
3. **Ledger state** (service mode): `kubectl apply -k deploy/k8s/broker-state`, or the rendered
   `<overlay>/broker-state` (`ledgerNamespace`, `kubernetesApiCidrs`) (namespace `sandbox-broker-state`, Role
   and RoleBinding `sandbox-ledger-writer` for the ServiceAccount `sandbox-broker-api`: get, list, create, update on
   ConfigMaps). The broker's NetworkPolicy lets it reach the API server (443/6443): narrow the CIDR in the overlay.
   Plan the etcd write budget: a 64 KiB shard write costs about 2× its size in WAL per etcd member (measured below), so
   the sum of `limits.ledgerWriteBytesPerMinute` (default 4 MiB) over the tenants × 2 must fit what the cluster grants.
4. **Broker** (service mode), right after step 1: api+edge with `BROKER_LEDGER=configmap` and
   `BROKER_LEDGER_NAMESPACE=sandbox-broker-state` and the audience keys, then transfer with `BROKER_API_URL` (it reads
   the api's bindings feed). Sandboxes bound by the old broker are not in the ledger: the new broker releases them at
   its first poll (fail closed); the PHP side creates and restores anew on the next call.
5. **Bound tokens** (service mode): set `RUNNER_REQUIRE_BOUND_TOKENS=1` and drop `RUNNER_AUTH_PUBLIC_KEYS_FILE` (with
   the renderer: remove `legacyPublicKeysFile`, render and apply the runner overlay again).
6. **PHP package** of the release (`composer update mgamadeus/ddd-agent-sandbox -W`; needs `mgamadeus/ddd` ^4.1.0).
   The cache keys keep their bytes in a process without an active database scope: no cache flush, no host step.

Rollback: the previous runner and broker images with their previous keys and manifests; the ledger namespace can
stay (an older broker does not read it).

## Tests of a release

| What | How |
|---|---|
| runner and broker unit tests | `go test ./...` in `runner/` and `broker/` (the image builds run them) |
| session namespaces on gVisor | `runner/test/gvisor-namespaces.sh` (W-S1, W-S4, W-S6, W-S7, W-S8, W-S9 must pass, not skip) |
| runner image under runc | `runner/test/integration.sh <image>` (namespaces off: runc's default seccomp refuses them) |
| sandbox service | `runner/test/service-e2e.sh` (compose, own project name with `SBX_IT_PROJECT`) |
| PHP | `vendor/bin/phpunit` |

## Measurements of the hardening (S0)

Measured on gVisor `runsc` release-20261207.3 (arm64, systrap) in a privileged helper container, the program running
as the runner core runs (root with only `SETUID`, `SETGID`, `KILL`):

| Question | Result | Consequence |
|---|---|---|
| namespaces the core can create | user, mount, PID, IPC, UTS, network with `CLONE_NEWUSER`; `CLONE_NEWCGROUP` answers `EINVAL` | no cgroup namespace; the session has no `/sys` and no cgroupfs at all |
| entering the set | `nsenter` keeps a full bounding set; `nsenter … setpriv --reuid --regid --clear-groups --bounding-set=-all --inh-caps=-all --no-new-privs` gives `CapBnd 0` | every session process enters through `setpriv` |
| isolation | abstract sockets and loopback listeners of a session are not reachable from outside; no outside network | — |
| tmpfs limits | size and inode limits enforced (8 MiB, then `ENOSPC`; 999 files with `nr_inodes=1000`) | one tmpfs per session bounds `/tmp`, `/var/tmp`, `/dev/shm`, `/run/lock` together |
| SysV IPC listing | `/proc/sysvipc` is missing under gVisor | counts from `shmctl(SHM_INFO)`, `msgctl(MSG_INFO)`, `semctl(SEM_INFO)`; a count that cannot be read fails |
| teardown | no process left 7–11 ms after the init's kill, `setsid` children included | the release waits up to 15 s, then breaks the runner |
| cost | first set 41–62 ms, then 4.7–11.4 ms per setup and teardown | — |
| `/proc/<init>/fd` | gVisor keeps it owned by the init's outer uid (mode 0500) whatever its dumpable flag | the runner reads it as the namespace root |
| pod start / idle memory | 56–65 ms from `runsc run` to "runner started"; ≈ 86 MiB idle (Sentry ≈ 32, runner ≈ 11, gofer ≈ 4.5) | a pod per tenant change costs a pod start and a warm spare |
| etcd write volume (k3s, one member) | 16 KiB ConfigMap update ≈ 34 KB WAL; 64 KiB ≈ 132 KB; 0.8 MiB ≈ 842 KB | ledger shards of at most 64 KiB, a write budget per tenant |

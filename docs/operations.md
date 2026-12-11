# Operations

Deploy and upgrade steps of the sandbox service and the runner pool, and what the hardening of 2.0 measured. The
references are `runner/README.md` (runner, session namespaces, service mode) and `broker/README.md` (broker, keys,
ledger, transfer).

## Upgrade to 2.0 (single-tenant hardening)

2.0 changes the deployment: it is a breaking release for operators (the runner's HTTP contract and the PHP API are
unchanged). A pool in **direct mode** (no broker) needs steps 2 and 7 only. A pool in **service mode** needs every
step, in this order: keys, runners, ledger state, broker, bound tokens, PHP.

1. **Keys per audience** (service mode), before anything is rolled out: `broker keygen -audiences -kid <key id> -out
   <dir>` writes one signing key per audience (data, internal, receipt, transfer, status). Create the Secret
   `sandbox-signing-keys` (`<audience>-signing-key.pem`, `<audience>-key-id`; it replaces `sandbox-signing-key`, keep
   the old Secret until step 4 is done) and the ConfigMap `sandbox-auth-public-keys` (`<audience>-public-keys.json`).
   Use a key id other than the one of the 1.0 key: a runner refuses to start when one key id names two keys.
2. **Runner image** of the release, rolled out first. Session namespaces are on by default: the pod runs under gVisor
   (`runtimeClassName: gvisor`) with `SETUID`, `SETGID`, `KILL`, a writable `/tmp` volume (session root mount point,
   session sockets) and a memory limit that leaves room for one session tmpfs (`RUNNER_SESSION_TMPFS_BYTES`, 256 MiB,
   beside `RUNNER_SESSION_MEMORY_LIMIT_BYTES`). The base `deploy/k8s/base/deployment.yaml` already does; a host's own
   manifest checks these. A runner that cannot create user namespaces exits with code 2 (`session namespaces
   unavailable`); `RUNNER_SESSION_NAMESPACES=0` is for development only. In service mode the runners get the public key
   files per audience of step 1 (`RUNNER_DATA_PUBLIC_KEYS_FILE`, `RUNNER_INTERNAL_PUBLIC_KEYS_FILE`,
   `RUNNER_RECEIPT_PUBLIC_KEYS_FILE`, `RUNNER_STATUS_PUBLIC_KEYS_FILE`) **and** the old `RUNNER_AUTH_PUBLIC_KEYS_FILE`
   with `RUNNER_REQUIRE_BOUND_TOKENS=0`: the 1.0 broker that still runs signs every audience with its single key, and
   while binding is not required each audience also accepts that key. The shipped `service-mode/runner-patch.yaml`
   sets `1`; the overlay sets `0` until step 5. With `app:agent-sandbox:render-deploy`: set `publicKeysDirectory`
   (step 1's public key files) and `legacyPublicKeysFile` (the 1.0 `public-keys.json`) in
   `AI.Sandbox.runner.deploy.service`; the overlay then renders both and `0`. `publicKeysFile` alone is refused since
   2.0. In direct mode, `app:agent-sandbox:check-runner` of a 1.0.x PHP package reports a 2.0 runner as `contract …
   does not serve this package` (it checks the major only; the calls work): run step 7 right after, or before.
3. **Ledger state** (service mode): `kubectl apply -k deploy/k8s/broker-state`, or the rendered
   `<overlay>/broker-state` (`ledgerNamespace`, `kubernetesApiCidrs`) (namespace `sandbox-broker-state`, Role
   and RoleBinding `sandbox-ledger-writer` for the ServiceAccount `sandbox-broker-api`: get, list, create, update on
   ConfigMaps). The broker's NetworkPolicy lets it reach the API server (443/6443): narrow the CIDR in the overlay.
   Plan the etcd write budget: a 64 KiB shard write costs about 2× its size in WAL per etcd member (measured below), so
   the sum of `limits.ledgerWriteBytesPerMinute` (default 4 MiB) over the tenants × 2 must fit what the cluster grants.
4. **Broker** (service mode), once every runner of step 2 is ready (a 2.0 broker binds only runners that sign their
   status; a 1.0 runner stays `unverified` and takes no sandbox): api+edge with `BROKER_LEDGER=configmap`,
   `BROKER_LEDGER_NAMESPACE=sandbox-broker-state` and the audience keys, then transfer with `BROKER_API_URL` (it reads
   the api's bindings feed). Sandboxes bound by the old broker are not in the ledger: the new broker releases them at
   its first poll (fail closed); the PHP side creates and restores anew on the next call (files written since the last
   save of such a sandbox are lost, as at any pod loss: run `app:agent-sandbox:sessions --offload` before this step).
5. **Bound tokens** (service mode): set `RUNNER_REQUIRE_BOUND_TOKENS=1` and drop `RUNNER_AUTH_PUBLIC_KEYS_FILE` (with
   the renderer: remove `legacyPublicKeysFile`, render and apply the runner overlay again); delete the old Secret
   `sandbox-signing-key`. **Do not leave `0` in production:** the runner logs a warning at every start while it is
   `0`, its status says `requireBoundTokens: false`, and the broker logs each such runner once and counts it in
   `sandbox_runner_accepts_unbound_tokens{pool}` (alert when it stays above 0 after the upgrade).
6. (nothing to do for the cache) The PHP cache keys keep their bytes in a process without an active database scope:
   no cache flush, no host step.
7. **PHP package** of the release (`composer update mgamadeus/ddd-agent-sandbox -W`; needs `mgamadeus/ddd` ^4.1.0;
   beside `mgamadeus/ddd-agents` 1.x and `mgamadeus/ddd-clouddrive` 1.x as before). Its `check-runner` accepts runners
   from 0.8.0 up to 2.x.

**Rollback**, in the reverse order, each step on its own:

- PHP: the previous package version (the PHP API and the wire did not change).
- Bound tokens: before a broker rollback, set `RUNNER_REQUIRE_BOUND_TOKENS=0` and give the runners
  `RUNNER_AUTH_PUBLIC_KEYS_FILE` with the 1.0 public key again (a runner with `1` refuses every 1.0 token).
- Broker: the 1.0.x broker image with its previous manifests and the Secret `sandbox-signing-key` (keep it until the
  upgrade is done). A 1.0 broker rebuilds its table from the runners' status; sandboxes bound by the 2.0 broker are
  taken over. The ledger namespace can stay (an older broker does not read it). Its entries name runners that no
  longer exist; a later upgrade to 2.0 tombstones them within `lostRunnerSeconds` (60 s), or delete them before:
  `kubectl -n sandbox-broker-state delete configmap -l app.kubernetes.io/component=sandbox-ledger`.
- Runners: the 1.0.x runner image only after the broker is 1.0 again (a 2.0 broker never binds a runner that does not
  sign its status). Keep `RUNNER_AUTH_PUBLIC_KEYS_FILE`; a 1.0 runner ignores the files per audience.

## Limits of 2.0

What the plan's sandbox items S0–S3 asked and 2.0 does not do yet (later releases):

- **Privilege separation (S1-a) is not done.** The drive socket server and the FUSE request parsing still run in the
  runner's core process (as in 1.0): the core parses bytes a session controls. Only the FUSE holder moved into the
  session's namespaces. The plan's test W-S10 (malformed frames against a core-side tripwire) is therefore not met;
  sessions are kept from the core by gVisor, the uid switch, the namespaces and the seccomp filter.
- **No cgroup namespace** (gVisor answers `EINVAL`, S0): the session sees no `/sys` and no cgroupfs at all instead.
- **W-S2 and W-S3 are not built:** a failed release leaves the runner `broken` (it takes no sandbox; the liveness probe
  restarts the pod), but no reaper deletes a suspect or broken pod, and the broker does not refuse a runner whose status
  says it is unprivileged. Recycling by cause, the broker-counted tenant changes, soft and hard retirement and the epoch
  stamp follow with the multi-tenant release.
- **The `measurement`** (binary SHA-256, session namespaces, allowlist digest) is reported in the signed status but not
  compared with expected values by the broker.
- **No `TRANSFER` credential kind** towards the drive: the transfer role still forwards with the tenant's host
  credential (restricted to `/drive-content/workingCopies/`).
- **Cluster runs are open:** the namespace tests ran under gVisor `runsc` in a helper container
  (`runner/test/gvisor-namespaces.sh`), the broker suites with fake runners and a fake Kubernetes store; the plan's
  W-S*, X-S*, T-S* suites have not yet run with gVisor in a real cluster.
- One `api,edge` replica (no lease or fencing).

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

# Operations

Deploy and upgrade steps of the sandbox service and the runner pool, and what the hardening of 2.0 measured. The
references are `runner/README.md` (runner, session namespaces, service mode) and `broker/README.md` (broker, keys,
ledger, transfer).

## Upgrade to 3.0 (a drive credential per tenant)

3.0 changes only the broker's tenant file checks; runner, PHP and the runner contract are unchanged. **Before the
new broker image rolls out:** if two tenants of the tenant file name the same `drive.credentialFile`, give each its
own file with its own credential, else every role refuses the file at start (`drive.credentialFile is the one of
tenant …`) and `transfer` also refuses two files holding one credential (`… name the same drive credential`). On a
multi-tenant drive service the credential is a `TRANSFER` credential of that tenant (step 2 of "Adding a tenant");
with several tenants on one broker also set `BROKER_TENANT_SECRETS_ROOT` and put each credential beside a
`tenant-id` file in `<root>/<tenant id>/`. A file with one drive tenant, or with tenants on distinct credentials,
needs no change. Rollback: the 2.0.3 image takes the same file.

## Upgrade to 2.0 (single-tenant hardening)

2.0 changes the deployment: it is a breaking release for operators (the runner's HTTP contract and the PHP API are
unchanged). A pool in **direct mode** (no broker) needs steps 1 and 3 only. A pool in **service mode** needs every
step, in this order: PHP, keys, runners, ledger state, broker, bound tokens.

**One tenant per broker until the upgrade is complete (hard rule).** The upgrade is complete when the 2.0 broker runs
and every pool it serves has `RUNNER_REQUIRE_BOUND_TOKENS=1` (step 6 done everywhere). Until then:

- **Never serve more than one tenant through a 1.0 broker.** A 1.0 broker takes the sandboxes a runner names in its
  status without a ledger and reuses a workspace's sandbox without checking that its runner belongs to one of the
  tenant's pools: a compromised runner of tenant A can claim a sandbox of tenant B with B's workspace key, and B's
  next calls (data tokens, restored files) reach A. Separate runner pools do not prevent this.
- **Never add a second tenant to a broker before its upgrade is complete.** Runners in the window
  (`RUNNER_REQUIRE_BOUND_TOKENS=0`) still accept internal tokens that are not bound to them.
- **A tenant that is still upgrading gets a broker of its own, or waits** until the shared broker's upgrade is
  complete. An installation that already serves several tenants through a 1.0 broker splits them onto one broker
  each before step 3, or stops the tenants it does not upgrade first.

1. **PHP package** of the release first (`composer update mgamadeus/ddd-agent-sandbox -W`; needs `mgamadeus/ddd`
   ^4.1.0; beside `mgamadeus/ddd-agents` 1.x and `mgamadeus/ddd-clouddrive` 1.x as before; from 2.0.3 also beside ddd-agents 2.x). It works with the 1.0
   runners and broker (nothing on the wire changed), and its `check-runner` accepts runners from 0.8.0 up to 2.x — a
   1.0.x package's `check-runner` would report a 2.0 runner as `contract … does not serve this package` (it checks the
   major only). The PHP cache keys keep their bytes in a process without an active database scope: no cache flush.
2. **Keys per audience** (service mode), before any rollout: `broker keygen -audiences -kid <key id> -out <dir>` writes
   one signing key per audience (data, internal, receipt, transfer, status). Create the Secret `sandbox-signing-keys`
   (`<audience>-signing-key.pem`, `<audience>-key-id`; it replaces `sandbox-signing-key`, keep the old Secret until
   step 6 is done) and the ConfigMap `sandbox-auth-public-keys` (`<audience>-public-keys.json`). Use a key id other
   than the one of the 1.0 key: a runner refuses to start when one key id names two keys.
3. **Runner image** of the release. Session namespaces are on by default: the pod runs under gVisor
   (`runtimeClassName: gvisor`) with `SETUID`, `SETGID`, `KILL`, a writable `/tmp` volume (session root mount point,
   session sockets) and a memory limit that leaves room for one session tmpfs (`RUNNER_SESSION_TMPFS_BYTES`, 256 MiB,
   beside `RUNNER_SESSION_MEMORY_LIMIT_BYTES`). The base `deploy/k8s/base/deployment.yaml` already does; a host's own
   manifest checks these. A runner that cannot create user namespaces exits with code 2 (`session namespaces
   unavailable`); `RUNNER_SESSION_NAMESPACES=0` is for development only. In service mode the runners get the public key
   files per audience of step 2 (`RUNNER_DATA_PUBLIC_KEYS_FILE`, `RUNNER_INTERNAL_PUBLIC_KEYS_FILE`,
   `RUNNER_RECEIPT_PUBLIC_KEYS_FILE`, `RUNNER_STATUS_PUBLIC_KEYS_FILE`) **and** the old `RUNNER_AUTH_PUBLIC_KEYS_FILE`
   with `RUNNER_REQUIRE_BOUND_TOKENS=0`: the 1.0 broker that still runs signs every audience with its single key, and
   while binding is not required each audience also accepts that key. The shipped `service-mode/runner-patch.yaml`
   sets `1`; the overlay sets `0` until step 6. With `app:agent-sandbox:render-deploy`: set `publicKeysDirectory`
   (step 2's public key files) and `legacyPublicKeysFile` (the 1.0 `public-keys.json`) in
   `AI.Sandbox.runner.deploy.service`; the overlay then renders both and `0`. `publicKeysFile` alone is refused since
   2.0. As with every runner rollout, a replaced pod ends its sandbox (`app:agent-sandbox:sessions --offload` before).
4. **Ledger state** (service mode): `kubectl apply -k deploy/k8s/broker-state`, or the rendered
   `<overlay>/broker-state` (`ledgerNamespace`, `kubernetesApiCidrs`) (namespace `sandbox-broker-state`, Role
   and RoleBinding `sandbox-ledger-writer` for the ServiceAccount `sandbox-broker-api`: get, list, create, update on
   ConfigMaps). The broker's NetworkPolicy lets it reach the API server (443/6443): narrow the CIDR in the overlay.
   Plan the etcd write budget: a 64 KiB shard write costs about 2× its size in WAL per etcd member (measured below), so
   the sum of `limits.ledgerWriteBytesPerMinute` (default 4 MiB) over the tenants × 2 must fit what the cluster grants.
5. **Broker** (service mode), once every runner of step 3 is ready (a 2.0 broker binds only runners that sign their
   status; a 1.0 runner stays `unverified` and takes no sandbox): api+edge with `BROKER_LEDGER=configmap`,
   `BROKER_LEDGER_NAMESPACE=sandbox-broker-state` and the audience keys, then transfer with `BROKER_API_URL` (it reads
   the api's bindings feed). Sandboxes bound by the old broker are not in the ledger: the new broker releases them at
   its first poll (fail closed); the PHP side creates and restores anew on the next call (files written since the last
   save of such a sandbox are lost: run `app:agent-sandbox:sessions --offload` before this step). **Transfer defaults
   that apply now** unless the tenant file sets them: `limits.transferStreams` = 4 × `quota.liveSandboxes` (the
   runner's `RUNNER_DRIVE_TRANSFER_WORKERS` per live sandbox; 16 with the default quota), `transferBytesPerMinute` 2 GiB
   (a stream over it is throttled, a new one refused with `429 TRANSFER_BUDGET`), `transferMaxSeconds` 1800, a minimum
   rate of 16 KiB/s, `BROKER_TRANSFER_STREAMS_PER_REPLICA` 64 (raise it when the tenants' streams together exceed it;
   the role warns at load). The runner waits for `Retry-After` on a `429` (at most 30 s per wait, 120 s in all) and
   sends the transfer again. Ledger defaults: `limits.ledgerWriteBytesPerMinute` 4 MiB; a release's tombstone is kept
   10 minutes.
6. **Bound tokens** (service mode): set `RUNNER_REQUIRE_BOUND_TOKENS=1` and drop `RUNNER_AUTH_PUBLIC_KEYS_FILE` (with
   the renderer: remove `legacyPublicKeysFile`, render and apply the runner overlay again); delete the old Secret
   `sandbox-signing-key`. **Do not leave `0` in production:** the runner logs a warning at every start while it is
   `0`, its status says `requireBoundTokens: false`, and the broker logs each such runner once and counts it in
   `sandbox_runner_accepts_unbound_tokens{pool}` (alert when it stays above 0 after the upgrade).

**Outage during the upgrade.** No step needs a full stop. Each runner rollout (steps 3 and 6) ends the sandboxes of
the pods it replaces; the next call creates and restores (unsaved files are lost unless offloaded). The broker swap
(step 5, one replica, `Recreate`) is a control-plane gap of its start plus its first complete poll (at most about
15 s); data calls of sandboxes bound by the 1.0 broker end with it (released at the first poll). Calls in these
windows answer `503` / `UNAVAILABLE` and are repeated by the PHP client over its outage window (60 s).

**Rollback**, in the reverse order, each step on its own (a 1.0 broker cannot talk to a runner with
`RUNNER_REQUIRE_BOUND_TOKENS=1`, and a 2.0 broker binds no 1.0 runner, so the order matters):

1. **Runners back into the window:** `RUNNER_REQUIRE_BOUND_TOKENS=0` and `RUNNER_AUTH_PUBLIC_KEYS_FILE` with the 1.0
   public key (renderer: `legacyPublicKeysFile` again), still the 2.0 image. A runner rollout: the replaced pods'
   sandboxes end.
2. **Broker:** the 1.0.x broker image with its previous manifests and the Secret `sandbox-signing-key` (keep it until
   the upgrade is done). The control plane is gone while it starts; a 1.0 broker rebuilds its table from the runners'
   status and takes over the sandboxes bound by the 2.0 broker (their tokens, signed per audience, are refused by the
   1.0 edge once; the PHP client refreshes a token after `TOKEN_INVALID` and goes on). The ledger namespace can stay
   (an older broker does not read it). Its entries name runners that no longer exist; a later upgrade to 2.0
   tombstones them within `lostRunnerSeconds` (60 s), or delete them before:
   `kubectl -n sandbox-broker-state delete configmap -l app.kubernetes.io/component=sandbox-ledger`.
3. **Runners:** the 1.0.x runner image (a runner rollout; a 1.0 runner ignores the files per audience and keeps
   `RUNNER_AUTH_PUBLIC_KEYS_FILE`).
4. **PHP**, if wanted: the previous package version (the PHP API and the wire did not change; a 2.x package also
   works with 1.0 runners).

## Several applications on one service (a pool per tenant)

One broker can serve several applications (tenants) of a cluster, **only once its upgrade to 2.0 is complete**: a
2.0 broker and `RUNNER_REQUIRE_BOUND_TOKENS=1` on every pool it serves. Never more than one tenant on a 1.0 broker,
never a second tenant before that point; a tenant still upgrading gets its own broker or waits ("Upgrade to 2.0" ›
"One tenant per broker until the upgrade is complete"). A 2.0 broker takes a binding only from its ledger, never from
a runner's status, and binds a tenant's sandbox only on a runner of that tenant's pools. Until the multi-tenant
release, each tenant gets **its own runner pool**: no runner ever runs sandboxes of two tenants, the broker and the
nodes are the only things the tenants share. A pool shared by tenants needs what "Limits of 2.0" lists as not done (privilege separation in the
runner core, the reaper, the `measurement` comparison, the feed audience; the `TRANSFER` credential needs a
multi-tenant drive, see "Adding a tenant").

What the tenants share and what that costs:

- **The `api,edge` process** (one replica, `Recreate`): a restart is a control-plane gap of about 15 s for every
  tenant. Creates, token minting and data calls answer `503` / `UNAVAILABLE` and are repeated by the PHP client over
  its outage window (60 s); bindings come back from the ledger before the broker judges anything. Running commands and
  background jobs go on: an exec in service mode is a resource with an event log on the runner, a dropped connection
  never ends it, and the client reads the log on after the gap.
- **The `transfer` role**: it holds the drive credentials of every tenant (mounted from Secrets, reloaded on rotation)
  and forwards a transfer only to the upstream of the tenant its token's binding names, on working-copy routes only.
  Keep it reachable from runner pods only.
- **The tenant file and the `issuer`**: one file for all tenants; the `issuer` is in every token, changing it needs a
  restart of every role, so pick it once for the cluster.

### Adding a tenant

No restart and no gap for the tenants already served. **Before anything else:** the broker's upgrade is complete
(2.0 broker, `RUNNER_REQUIRE_BOUND_TOKENS=1` and no `RUNNER_AUTH_PUBLIC_KEYS_FILE` on every pool,
`sandbox_runner_accepts_unbound_tokens` at 0 for every pool); otherwise the new tenant gets a broker of its own.

1. **Pool**: the runner Deployment and headless Service of the new tenant in its own namespace (the base and
   `deploy/k8s/service-mode/` overlays, or `app:agent-sandbox:render-deploy`), runner image of the broker's release,
   `RUNNER_API_MODE=service`, the audience public key files of the service, its NetworkPolicy (only the broker reaches
   the runners; the runners reach only the transfer role).
2. **Drive path** (if the tenant uses the drive): the drive credential as a file in the transfer pod's Secret, and a
   network path from the transfer role to the tenant's drive service (egress from the broker namespace, ingress at the
   drive service for that path only). On a **multi-tenant drive service** (clouddrive-server 3.0) the credential is a
   new credential of kind `TRANSFER` of this tenant, made for the transfer role and listed under the tenant's host in
   the drive's tenant file (the drive's operators add it beside the host's own key; only its `sha256` goes there):
   never the application's own key, never another tenant's. With `BROKER_TENANT_SECRETS_ROOT` it lies in the tenant's
   secret directory `<root>/<tenant id>/` beside a `tenant-id` file holding the id (written with the secret). A
   single-tenant drive (2.x) takes the application's host credential.
3. **Tenant file**: a `pools` entry (`<pool>: {service: <runner service>.<namespace>.svc, runtimeClass: gvisor}`) and a
   `tenants` entry with its own `id`, an API key (only the key's `sha256` is in the file; `sourceRanges` narrowed to
   the application's egress), `pools: [<its pool>]`, `quota`, `limits`, `drive: {upstream, credentialFile}`, `network`,
   `audit`. For a multi-tenant drive `upstream` is the shared drive's address and `hosts` the host names the
   application's restore URLs carry (its `CLOUDDRIVE_RUNNER_URL`, else `CLOUDDRIVE_SERVER_URL`), for example:

   ```yaml
   drive:
     upstream: "http://clouddrive-server.drive-platform.svc:8080"
     credentialFile: /var/run/tenant-secrets/<tenant id>/drive/transfer-credential   # kind TRANSFER of this tenant
     hosts: [clouddrive-server.drive-platform.svc]
   ```

   The reload refuses the file (and keeps the one in force) when two tenants name one credential file or hold the
   same credential, or, with `BROKER_TENANT_SECRETS_ROOT`, when the file lies outside the tenant's directory or its
   `tenant-id` file names another tenant. After the reload: a `drive pull` of a sandbox of the tenant (the restore of
   a workspace) passes; a `403` of the drive in the runner's transfer outcome means a credential of the wrong kind or
   tenant, a `503 TENANT_UNAVAILABLE` that the drive has the tenant out for a while. Every role reloads the file within `BROKER_TENANTS_RELOAD_INTERVAL` (or on `SIGHUP`); the reload logs
   `tenant file reloaded` with the counts. An invalid file leaves the previous one in force
   (`sandbox_broker_tenant_reloads_total{result="error"}`, `sandbox_broker_tenant_file_invalid 1`): check both after
   the change.

   **The roles check different things.** The credential checks (a credential held by two tenants, the secrets root
   and its `tenant-id` file) read the credential files, which only the `transfer` role has; `api` and `edge` check the
   file itself (a credential file named by two tenants is refused in every role). So `api`/`edge` can take a file that
   `transfer` refuses: the new tenant's keys work there, but its transfers answer `403 this tenant has no drive` until
   `transfer` takes the file too. That fails closed; compare `sandbox_broker_tenant_file_invalid` of every role after a
   change. **While `transfer` refuses a file, rotations freeze there:** the file in force stays whole, so a rotated
   credential of a healthy tenant is not taken either until the refused file is corrected (its credential and
   `tenant-id` files count for the reload: correcting them retries it) or replaced.
4. **Ledger budget**: the sum of `limits.ledgerWriteBytesPerMinute` over all tenants × 2 per etcd member must still fit
   what the cluster grants; transfer streams per replica (`BROKER_TRANSFER_STREAMS_PER_REPLICA`) must still cover the
   sum of the tenants' `transferStreams`.
5. **Application**: `AI.Sandbox.runner` with `transport => service`, the service URL and the API key (from the secret
   manager), then `app:agent-sandbox:check-runner`.

Removing a tenant is the reverse. From the reload on, its keys answer `401`, its data tokens `404 SANDBOX_NOT_FOUND`
at the edge and new transfers `403 TRANSFER_REFUSED`; the broker does not release its sandboxes (they end by idle
timeout or lifetime), so `app:agent-sandbox:sessions --offload` in the application first. A removed pool's sandboxes
leave the table at the next poll.

### Moving an application from direct mode to service mode

The application runs direct against its pool today; afterwards it reaches the same pool through the broker.

1. **Broker** (if not running yet): steps 2, 4 and 5 of the upgrade above, with the application as a tenant whose
   pool is its existing runner pool.
2. **Runners in `both`**: runner image of the release with `RUNNER_API_MODE=both`, the audience public key files and
   (in the upgrade window) the 1.0 key file with `RUNNER_REQUIRE_BOUND_TOKENS=0`. `both` serves the direct API
   unchanged beside the service API, so the application keeps working on direct. A runner rollout ends the sandboxes
   of the replaced pods: `app:agent-sandbox:sessions --offload` before. On a broker that already serves another
   tenant, the window is closed: `RUNNER_REQUIRE_BOUND_TOKENS=1` and no 1.0 key file from this step on (the 2.0
   broker signs only bound tokens).
3. **Switch the application** to `transport => service` (URL and API key), after another `--offload`. Sessions opened
   in direct mode are not taken over by the broker: the next call creates a sandbox through the broker and restores
   the workspace from its last save. Files written since that save are lost, and commands running in such a session
   end with the switch; hence the offload right before. No full stop.
4. **Close the direct path**: `RUNNER_API_MODE=service`, `RUNNER_REQUIRE_BOUND_TOKENS=1`, the 1.0 key file removed, the
   service-mode NetworkPolicy (only the broker reaches the runners). One more runner rollout (`--offload` before).

Rollback per step: the application back to `transport => direct`, the runners back to `both`; the broker may stay.
Prove the path on a test stage first, including a broker restart while a command and a transfer run.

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
- **The bindings feed has no audience of its own:** it accepts the status token the broker also sends to every runner
  it polls; a runner that could reach the api could relay it to read the feed (the shipped NetworkPolicies block that
  path).
- **The `TRANSFER` credential kind** is the drive's (clouddrive-server 3.0): the broker forwards whatever credential
  the tenant's `drive.credentialFile` holds, restricted to `/drive-content/workingCopies/`, and checks only that it is
  the tenant's own (no shared file or credential, `BROKER_TENANT_SECRETS_ROOT`); against a single-tenant drive it is
  still the tenant's host credential (broker README › "Drive credential").
- **Cluster runs are open:** the namespace tests ran under gVisor `runsc` in a helper container
  (`runner/test/gvisor-namespaces.sh`), the broker suites with fake runners and a fake Kubernetes store; the plan's
  W-S*, X-S*, T-S* suites have not yet run with gVisor in a real cluster.
- One `api,edge` replica (no lease or fencing).

## gVisor releases

| | runsc release |
|---|---|
| minimum supported | release-20261102.0 |
| tested and working (W-S suite, start check) | release-20261102.0, release-20261207.3 |

Default `--network=sandbox`, no extra runsc flags; the platform (kvm, systrap) does not matter for the session
namespaces. A runner 2.0.0 on release-20261102.0 exits with code 2 at every start (`start check: … session init:
loopback: inappropriate ioctl for device`): that release answers `SIOCSIFFLAGS` in a nested network namespace with
`ENOTTY`. Runner 2.0.1 brings `lo` up by netlink and checks it, so it starts there; no host step, no node-wide runsc
upgrade. Below the minimum the start check fails naming the loopback capability and the minimum release. `runsc
--network=host` is not supported (a nested network namespace has no IP stack there). Details: `runner/README.md`
"Session namespaces" › "gVisor releases".

## Tests of a release

| What | How |
|---|---|
| runner and broker unit tests | `go test ./...` in `runner/` and `broker/` (the image builds run them) |
| session namespaces on gVisor | `runner/test/gvisor-namespaces.sh` (W-S1, W-S4, W-S6, W-S7, W-S8, W-S9 must pass, not skip), on the latest tested release and with `GVISOR_RELEASE=20261102.0` (the minimum) |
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

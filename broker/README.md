# sandbox broker

The front of the sandbox service: one Go binary, standard library only,
with three roles.

| Role | Does | Holds | Reachable from |
|---|---|---|---|
| `api` | control plane: API key → tenant and scopes, create / list / get / patch / delete, token minting, inspect reads, `/v1/me`, `/v1/pools`; writes the binding ledger; serves the bindings feed | one signing key per audience, tenant file, the ledger | the ingress; the transfer role (feed) |
| `edge` | data plane: checks the sandbox token, finds the pod, forwards unbuffered (streams), route allow-list, header removal, body limits | the data public keys, the api's ledger and table (same process) | the ingress |
| `transfer` | the runners' only way out: transfer token → the tenant's drive upstream with the tenant's credential, working-copy routes only | transfer public keys, the status signing key (feed), drive credentials | runner pods only |

Version 1 runs `api,edge` in one process (`edge` never runs without `api`) and `transfer` in another. Runner pods
come from the DNS of the pool's headless Service and are asked for their signed state; every binding is recorded in
the binding ledger ("Binding ledger" below) before the broker answers. The api is the only part with Kubernetes API
access, and only to the ledger's ConfigMaps (`BROKER_LEDGER=configmap`).

**Exactly one `api,edge` replica, strategy `Recreate`** (`deploy/k8s/broker/deployment-broker.yaml`). The ledger keeps
the bindings across restarts, but two api writers have no lease or fencing yet (a later release). `transfer` holds no state and may run with several replicas.

## Run

```
broker                         # serve; configuration from the environment, flags override (-h)
broker keygen -audiences -kid k2 -out DIR [-merge OLD_DIR]   # <audience>-signing-key.pem + <audience>-public-keys.json, five audiences
broker keygen -kid k2 -out DIR [-merge old/public-keys.json]  # one key pair (a single audience's rotation)
broker apikey                  # a new sbk_… key and its line for the tenant file
broker version
```

| Env | Default | Meaning |
|---|---|---|
| `BROKER_ROLES` | `api,edge` | roles of this process (`api`, `edge`, `transfer`) |
| `BROKER_LISTEN` | `:8080` | api+edge; transfer alone listens here too |
| `BROKER_TRANSFER_LISTEN` | `:8090` | transfer beside other roles |
| `BROKER_INGRESS_LISTEN` | — (none) | a second api+edge listener for the ingress's traffic only ("Ingress listener" below); once set, `X-Forwarded-*` counts only there |
| `BROKER_METRICS_LISTEN` | `:9090` | `/metrics`, `/healthz` (`off`: none); never on the public listener |
| `BROKER_TENANTS_FILE` | `/etc/sandbox-broker/tenants.yaml` | tenant file (below) |
| `BROKER_TENANTS_RELOAD_INTERVAL` | `3s` | how often every role compares the tenant file's content and reloads it on a change (at least `500ms`; `0` or `off`: only on `SIGHUP`) |
| `BROKER_<AUD>_SIGNING_KEY_FILE`, `BROKER_<AUD>_SIGNING_KEY_ID` | — | per audience `DATA`, `INTERNAL`, `RECEIPT`, `TRANSFER`, `STATUS`: Ed25519 private key (PEM PKCS#8) and its key id. `api` needs all five; `edge` the status key; `transfer` without `api` the status key (the feed). "Keys and tokens" below |
| `BROKER_<AUD>_PUBLIC_KEYS_FILE` | — | the audience's public keys `{"keys":[{"kid","kty":"OKP","crv":"Ed25519","alg":"EdDSA","x":<base64url>}]}` (`publicKey` base64 also read): rotation keys beside the signing key; required where a role only verifies (`transfer`: `TRANSFER`) |
| `BROKER_LEDGER` | — (required for `api`) | `configmap` or `file` ("Binding ledger") |
| `BROKER_LEDGER_NAMESPACE` | — | `configmap`: the state namespace holding the shards (`sandbox-broker-state` in `deploy/k8s/broker-state/`) |
| `BROKER_LEDGER_DIR` | — | `file`: a directory on a persistent volume, one writer host |
| `BROKER_LEDGER_SERVICEACCOUNT_DIR` | `/var/run/secrets/kubernetes.io/serviceaccount` | `configmap`: token and `ca.crt` (the token is read on every call, so the kubelet's rotation counts) |
| `BROKER_LEDGER_KUBERNETES_URL` | from `KUBERNETES_SERVICE_HOST`/`_PORT` | `configmap`: the API server |
| `BROKER_API_URL` | — (required for `transfer` without `api`) | the api's address for the bindings feed |
| `BROKER_PUBLIC_URL` | from the request | base of the create answer's `url` |
| `BROKER_TRANSFER_URL` | — | address of the transfer role, handed to the runner at bind (no transfer without it) |
| `BROKER_TRUSTED_PROXIES` | — | CIDRs of the ingress; only their `X-Forwarded-For` / `X-Forwarded-Proto` count (source ranges, audit, the create answer's `url`). With `BROKER_INGRESS_LISTEN` they count only on that listener (and from these peers, if set) |
| `BROKER_GATEWAY_HEADERS` | `X-Gateway-Token` | headers of a gateway in front, removed before forwarding |
| `BROKER_GATEWAY_ID_HEADER` | — | header with a gateway's token id, written to the audit line |
| `BROKER_POLL_INTERVAL` | `2s` | runner polls |
| `BROKER_LOG_FORMAT` | `json` | operational log on stderr (`json`, `text`); audit lines always JSON on stdout |
| `BROKER_TENANT_SECRETS_ROOT` | — (no check) | `transfer`: the directory of the tenants' secret directories. When set, each tenant's `drive.credentialFile` must lie in `<root>/<tenant id>/` (symbolic links resolved) and that directory's `tenant-id` file must hold the tenant id, else the file is refused ("Drive credential"). A relative path is made absolute against the working directory at start |

Image: `docker build -t ddd-agent-sandbox-broker --build-arg VERSION=X.Y.Z broker` — scratch, user 65534, needs no
writable path (run with a read-only root), `go vet` and `go test` run in the build.

## Tenant file

```yaml
apiVersion: v1
issuer: sandbox.<cluster>
pools:
  default: {service: sandbox-runner.<namespace>.svc, runtimeClass: gvisor}   # or endpoints: [host, …]; internalPort 8081, dataPort 8080
tenants:
  - id: <application>                          # [a-z0-9-]{2,40}
    keys:
      - {id: k7f3a9c2d1e0, sha256: <64 hex>, scopes: [sandboxes:create, sandboxes:read, sandboxes:release, sandboxes:connect], sourceRanges: [], expiresAt: null}
    pools: [default]
    quota: {liveSandboxes: 4, createPerMinute: 60}           # controlPerMinute 600, dataPerMinute 1200 (per sandbox)
    limits: {maxLifetimeSeconds: 86400, maxIdleSeconds: 7200, maxExecSeconds: 1800}   # optional memoryBytes, workspaceBytes, maxTokenTtlSeconds, transferStreams, transferBytesPerMinute, transferMaxSeconds, ledgerWriteBytesPerMinute
    drive: {upstream: "http://<drive service>:8080", credentialFile: /secrets/drive/<application>}   # optional hosts: [further host names]; a TRANSFER credential of this tenant on a multi-tenant drive ("Drive credential")
    network: {mode: none}
    audit: {commandText: hash}                 # or full
```

`limits.ledgerWriteBytesPerMinute` (default 4 MiB, at least 65536): the bytes the api may write to the tenant's
ledger shards in a sliding minute ("Binding ledger").

### Drive credential

`drive.credentialFile` holds the credential the `transfer` role sends to the tenant's drive (`Authorization: Bearer`,
one line). It belongs to that tenant alone:

- **A multi-tenant drive service** (`mgamadeus/ddd-clouddrive-server` 3.0) serves several applications; the credential
  selects the tenant. Give the transfer role a credential of kind **`TRANSFER`** of that tenant (listed under the
  tenant's host in the drive's tenant file): the drive accepts it only on `/drive-content/workingCopies/*` and refuses
  it everywhere else with `403`, so a leaked transfer credential reads no space and mints no token. Never the
  application's own credential (`CLOUDDRIVE_SERVER_API_KEY`), never another tenant's. `drive.upstream` and
  `drive.hosts` stay per tenant (the shared drive's address; the host names the application's restore URLs name).
- **A single-tenant drive service** (2.x) knows no `TRANSFER` kind: the application's host credential, as before.
- **Checks** (at start and on every reload; a refused file keeps the one in force): two tenants never name the same
  credential file, and the `transfer` role refuses two tenants whose files hold the same credential (the drive would
  serve both as one tenant). With `BROKER_TENANT_SECRETS_ROOT` each credential file must lie in
  `<root>/<tenant id>/`, whose `tenant-id` file names the tenant: an entry copied from another tenant cannot name that
  tenant's secret. The `tenant-id` file and the credential are read through one handle of the tenant's directory
  (the path is checked first; a link or directory swapped after the check cannot lead out of it, and the marker read
  is the one of the directory the credential comes from). A changed credential or `tenant-id` file reloads, also for a
  refused file still on disk: correcting a new tenant's marker or credential retries it. The broker cannot see a
  credential's kind (it is opaque): the drive enforces it, and a credential of another kind or tenant shows as `403`
  or `401` of the drive in the runner's transfer outcome.
- **Limit without `BROKER_TENANT_SECRETS_ROOT`:** uniqueness does not prove ownership. A tenant file that swaps two
  tenants' `credentialFile` paths passes every check (each credential is still unique), and each tenant's transfers
  then reach the drive as the other tenant. With several tenants on one broker, set `BROKER_TENANT_SECRETS_ROOT` and
  keep each tenant's secrets in its own directory with its `tenant-id` file.

Read by a small YAML subset reader (`yaml.go`: block and flow mappings and sequences, quoted and plain scalars,
comments; no anchors, tags or block scalars); unknown keys are refused. Scopes: `sandboxes:create`, `:read`,
`:release`, `:connect`, `:inspect`.

### Reload

Every role (`api`, `edge`, `transfer`) reads the file at start and reloads it without a restart (`reload.go`):

- **When:** every `BROKER_TENANTS_RELOAD_INTERVAL` (default `3s`) it compares the SHA-256 of the file's content (the
  `transfer` role also of the drive credential files the file names: a rotated credential reloads too), and at once on
  `SIGHUP` (e.g. `docker kill -s HUP <container>`; the image has no shell, in Kubernetes the periodic check does it).
  The content counts, not the inode: a ConfigMap or Secret volume swaps a symlink, which a file watch would miss. In
  Kubernetes a change reaches the pod once the kubelet has updated the volume (usually within a minute of the
  `kubectl apply`), then within one interval; the volume must be mounted as a directory (the shipped Deployments do),
  a `subPath` mount is never updated.
- **Only a valid file replaces the one in force**, whole and atomically. A file that does not parse or check (as at
  start), names an `issuer` other than the one in force (it is in every token: changing it needs a restart), or whose
  drive credential cannot be read leaves the configuration in force as it is: one error line on stderr
  (`tenant file not reloaded; the previous configuration stays in force`) per change, `sandbox_broker_tenant_reloads_total{result="error"}`
  and `sandbox_broker_tenant_file_invalid 1` until a valid file arrives. A reload logs `tenant file reloaded` with the
  counts of tenants, keys and pools.
- **From the next call on:** a removed or expired key answers `401` (`UNAUTHENTICATED`, `KEY_EXPIRED`); scopes and
  `sourceRanges` count as changed; quotas and rate limits apply to the next create and the next call of a bucket (a
  bucket holds at most the new rate); ceilings apply to new creates, PATCH and tokens; pools from the next poll (a removed
  pool's sandboxes leave the table, the edge answers `410` for them); drive upstreams, hosts and credentials to the next
  transfer.
- **What stays:** tokens already minted stay valid until they expire, whichever key minted them (a revoked key mints no
  new ones; `revokeOlder` or a release end a sandbox's tokens sooner). Sandboxes already bound keep the limits of their
  bind and end by idle timeout, lifetime or release.
- **A tenant removed from the file** is treated like any unknown tenant: its keys answer `401`, its data tokens
  `404 SANDBOX_NOT_FOUND` at the edge, its transfers `403 TRANSFER_REFUSED` (streams already open run on at the
  tenant's last byte rate until they end or reach `transferMaxSeconds`). The broker does not release its
  sandboxes: they stay bound (and count in `sandbox_broker_live_sandboxes`) until their idle timeout or lifetime ends;
  adding the tenant again within that time finds them by workspace key. To end them at once, release them
  (`DELETE /v1/sandboxes/{id}`) before removing the tenant.

## Ingress listener

With `BROKER_TRUSTED_PROXIES` alone, every peer in those ranges may name the client by `X-Forwarded-For`. When the
range is the cluster's pod range (the ingress controller's pods have no fixed addresses), any pod that reaches the
broker can forge the header and pass a key's `sourceRanges`. `BROKER_INGRESS_LISTEN` (e.g. `:8443`) closes this: the
broker serves api and edge on a second port for the ingress only.

- On the ingress listener `X-Forwarded-For` and `X-Forwarded-Proto` count: from any peer when
  `BROKER_TRUSTED_PROXIES` is empty (the NetworkPolicy below admits only the ingress controller), else only from a peer
  in those ranges. The client is the first `X-Forwarded-For` entry from the right that is not a trusted proxy (without
  trusted proxies: the entry the ingress appended).
- On the main listener (`BROKER_LISTEN`) they never count once the ingress listener is set: the peer is the client
  (in-cluster callers, whose pod address the key's `sourceRanges` name).
- Without `BROKER_INGRESS_LISTEN` nothing changes against 0.7.

The ingress backend points at the new port; the port is closed to everything but the ingress controller. Example (an
addition to `deploy/k8s/broker`; the namespace and labels of the ingress controller are those of the cluster):

```yaml
# deployment-broker.yaml, container broker
          ports:
            - name: http
              containerPort: 8080
            - name: ingress
              containerPort: 8443
          env:
            - name: BROKER_INGRESS_LISTEN
              value: ":8443"
---
# service.yaml, Service sandbox-broker
  ports:
    - name: http
      port: 8080
      targetPort: http
    - name: ingress
      port: 8443
      targetPort: ingress
---
# the Ingress's backend: service sandbox-broker, port name ingress
---
# an additional NetworkPolicy in the broker namespace (policies add up; the base keeps port 8080 for in-cluster callers)
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: sandbox-broker-from-ingress
spec:
  podSelector:
    matchLabels:
      app.kubernetes.io/name: sandbox-broker
  policyTypes: [Ingress]
  ingress:
    - from:
        - namespaceSelector:
            matchLabels:
              kubernetes.io/metadata.name: ingress-system          # the ingress controller's namespace
          podSelector:
            matchLabels:
              app.kubernetes.io/name: ingress-controller          # the ingress controller's pod labels
      ports:
        - protocol: TCP
          port: 8443
```

Keep the ingress controller's pods out of the callers allowed on port 8080 where possible, and never let other pods
reach port 8443. A key used only through the ingress names the clients' public ranges in `sourceRanges`; a key used
in-cluster names the caller pods' range and reaches the main listener.

## Keys and tokens

- API key `sbk_<12 key id>_<43 secret>`: the key id selects the entry, `sha256(key)` is compared in constant time
  (an unknown id costs the same). `401 UNAUTHENTICATED`, `401 KEY_EXPIRED`, `403 SOURCE_NOT_ALLOWED`,
  `403 FORBIDDEN` (scope).
- Tokens: JWT, `alg` EdDSA only, header `kid`; claims `iss`, `aud`, `sub`, `tid`, `gen`, `scp`, `iat`, `exp`, `jti`,
  and where bound `rk` (the runner key's fingerprint) and `boot` (the runner's boot id). **Every audience has its own
  key pair**; a verifier holds only the public keys of its audience, so a key of one audience never makes a token of
  another:

| Audience | Signed by | Verified by | Token |
|---|---|---|---|
| `sandbox-data` | api | edge, runner | one sandbox, `exec\|files\|drive` or `read`, default 1 h, never past the sandbox's expiry; bound to the holding runner (`rk`, `boot`); the edge refuses a data token without them |
| `sandbox-internal` | api | runner | `sub: broker`, 60 s, every call to a runner's port 8081; minted per runner (`rk`, `boot`) and cached per runner |
| `sandbox-receipt` | api | api, runner | the ledger entry of a binding with its version (`ver`), generation, deadline, workspace key and runner ("Binding ledger") |
| `sandbox-transfer` | api | transfer | one sandbox and generation, expires 300 s after the sandbox; renewed through PATCH and on `revokeOlder` |
| `sandbox-status` | api, edge, transfer | api, runner | 60 s; reads a runner's status and the api's bindings feed, nothing else |

- Start refusals: a role missing a key of an audience it signs or verifies names the variables
  (`BROKER_<AUD>_SIGNING_KEY_FILE and BROKER_<AUD>_SIGNING_KEY_ID`, or `BROKER_<AUD>_PUBLIC_KEYS_FILE`); the 1.0
  variables alone (`BROKER_SIGNING_KEY_FILE`, `BROKER_SIGNING_KEY_ID`, `BROKER_PUBLIC_KEYS_FILE`) are no longer read
  and the message says so; one public key in two audiences is refused ("every audience needs its own key").
- Rotation, per audience: add the new key id to the audience's public-keys files of the verifiers (`keygen -merge`),
  switch `BROKER_<AUD>_SIGNING_KEY_*` to it, remove the old key id after the longest token lifetime of that audience.
  `revokeOlder` on `POST …/token` raises the sandbox's generation in the ledger: older data tokens answer
  `401 TOKEN_INVALID` at the edge and the runner, older transfer tokens `403` at transfer.

### Runner identity

Each runner makes an Ed25519 key in memory and a 128-bit boot id at start (`runner/README.md`, "Runner identity").
The broker polls `GET /internal/v1/status?nonce=<32 random bytes, base64url>` with a status token and verifies
`X-Runner-Status-Signature` (Ed25519 over `"sandbox-runner-status\n" + nonce + "\n" + body`) with the key the answer
names. A runner is known by (key fingerprint, boot id), never by its address alone:

- the first signed answer at an address records its identity; a runner that never signed is listed but never offered
  for a bind;
- **suspect** (never offered for a bind, metric `sandbox_runner_suspect{pool}`, a warning log with the reason): a
  changed key under the same boot id, the same key under a new boot id, an unsigned or badly signed status after a
  signed one, the same key and boot id at two addresses (both turn suspect: a relayed status), or a receipt that does
  not fit the ledger (below). Suspicion stays with the address until it has been
  absent for 60 s. A suspect runner is only excluded and reported (no lease, fencing or reaping in 2.0);
- **restart** (new key and new boot id at an address): the old identity's bindings are tombstoned at once, never
  resumed on the new pod.

## Binding ledger

Every binding (sandbox → tenant, pool, workspace key, runner identity, generation, revocation floor, deadline, version)
lives in a ledger the api writes **before it answers** a create, PATCH, token revocation or release. It fails closed:
the api answers `503 UNAVAILABLE` until every shard is loaded (also `/healthz`'s `ledgerLoaded`), nothing binds or
routes without it, and an unreachable store answers `503 LEDGER_UNAVAILABLE` (nothing was changed; a release whose
write fails releases nothing on the runner).

- **Backends** (`BROKER_LEDGER`, required for `api`, no default): `configmap` — ConfigMaps in
  `BROKER_LEDGER_NAMESPACE`, labels `app.kubernetes.io/component=sandbox-ledger`, data key `ledger.json`, written by a
  small built-in client with the ServiceAccount token and CA (get, list, create, update; `deploy/k8s/broker-state/`);
  `file` — `<name>.json` in `BROKER_LEDGER_DIR` with `flock` and an atomic rename (one host; compose and single nodes).
- **Shards**: `sandbox-ledger-<tenant>-<n>`, `n = sha256(sandboxId)[0] mod 16`; content `{epoch: 1, entries[],
  tombstones[]}`. One shard is written per mutation with compare-and-swap (`resourceVersion`; a `409` re-reads the
  shard and applies the change again, with jittered back-off). A shard is at most 64 KiB: a larger write is refused
  whole (`503 CAPACITY_EXHAUSTED`, never cut); a shard at 80 % answers the tenant's creates
  `503 CAPACITY_EXHAUSTED` (reason `LEDGER_SHARD_FULL`), other tenants are unaffected. Before that check a create of a
  full tenant rewrites each full shard whose expired tombstones, once dropped, bring it below 80 %, without them
  (compare-and-set, size recomputed; one write per shard, concurrent creates find it pruned): a shard full of expired
  tombstones and without a live binding would otherwise never be written again. A shard that would stay full is not
  written, and nothing is written while no full shard keeps an expired tombstone. The prune counts against the write
  budget; a prune that fails (store, budget) leaves the create refused.
- **Write budget**: `limits.ledgerWriteBytesPerMinute` (4 MiB) in a sliding minute; above it a create, PATCH or
  revocation answers `429 LEDGER_BUDGET` with `Retry-After`. A release is never refused: it waits for room without
  holding its shard (other writes of the shard are answered meanwhile).
- **Expiry coalescing**: PATCHes that only extend the lifetime are gathered per sandbox and written at most once per
  10 s (one ledger write, one runner PATCH with the new receipt); metadata- or idle-only PATCHes write no ledger entry.
- **Receipts and anti-rollback**: bind and every ledger change send the runner a receipt (`sandbox-receipt`, version
  +1 per change). The runner keeps only a newer one (`409 RECEIPT_STALE` otherwise) and returns it in its status. The
  table accepts a sandbox when the receipt is valid for that runner and equals the ledger's version; an older receipt
  than the runner acknowledged, a newer one than the ledger, one for another runner, a sandbox the ledger binds
  elsewhere or one whose release the runner acknowledged makes the runner suspect (the ledger keeps its version). A
  runner that missed a PATCH after the ledger write (call failed) gets the current receipt from the next poll. An
  expired receipt (sandbox past its deadline) is ignored, not suspicious.
- **Routing**: a create of a live workspace key goes to the ledger's runner (`503` while that runner is in the table
  but does not confirm it yet); the edge and the control plane route only to the runner identity the ledger names.
- **Tombstones**: a release writes a tombstone, kept 10 minutes and then pruned (liveness never depends on it: the
  edge, the transfer role and the runners admit only a live binding, so a released sandbox's tokens fail at once). It
  answers a second `DELETE`/`GET` with `410`, and a runner that reports a tombstoned sandbox is told to release it. A
  bind that the runner refused leaves no tombstone (its id was never handed out).
- **Lost runner**: a runner absent from the DNS and silent for 60 s has its bindings tombstoned; if it returns, they
  are released, never resumed. Once the runner is out of the table (gone from discovery and silent past the 15-s
  grace) the edge answers `410 SANDBOX_GONE`, and the control plane's `410` and a create of the workspace key end the
  binding at once (after the table's first complete poll), so the create binds anew instead of waiting the 60 s. A sandbox a runner reports that the ledger never recorded (bound by a broker before 2.0) is released at the
  first poll.
- **Bindings feed** (`GET /internal/v1/bindings`, status token, `ETag` / `If-None-Match` → `304`): the live bindings
  (tenant, sandbox, generation, revocation floor) and the tombstones. A `transfer` role without `api`
  (`BROKER_API_URL`) polls it every second and refuses a transfer token whose sandbox is tombstoned, unknown or of a
  revoked generation (`403 TRANSFER_REFUSED`); a binding its view does not know yet (created within the last poll) and
  a stale view fetch the feed once before the decision. A view older than 5 s answers every transfer call
  `503 ROUTING_STALE` with `Retry-After: 1`.

## Routes

Control plane (`X-API-Key`):

| Route | Scope |
|---|---|
| `POST /v1/sandboxes` | create; a live `workspaceKey` of the tenant answers `200 created: false` with `url` and a fresh token (`ifExists: fail` → `409 WORKSPACE_ACTIVE`); `waitSeconds` 0–60 waits for a free runner, then `503 CAPACITY_EXHAUSTED` + `Retry-After`; quota → `429 TENANT_QUOTA_EXCEEDED`; values above a tenant ceiling → `400 INVALID_LIMITS` (omitted values default to `min(default, ceiling)`: idle 900 s, token 3600 s); right after the broker's start `503 UNAVAILABLE` + `Retry-After` until the ledger is loaded and every runner was polled once; ledger: `503 LEDGER_UNAVAILABLE`, `429 LEDGER_BUDGET` + `Retry-After`, `503 CAPACITY_EXHAUSTED` (shard at 80 %); a bind of unknown outcome that could not be cleared → `502 UPSTREAM_UNCLEAR` (repeat the create: the workspace key finds the sandbox) |
| `GET /v1/sandboxes[?workspaceKey&limit&cursor]`, `GET /v1/sandboxes/{id}` | read |
| `PATCH /v1/sandboxes/{id}` `{idleTimeoutSeconds?, extendLifetimeSeconds?, metadata?}` | create |
| `DELETE /v1/sandboxes/{id}` | release (a second call `410` while the ledger keeps the tombstone, after it `404`) |
| `POST /v1/sandboxes/{id}/token` `{ttlSeconds?, scope?, revokeOlder?}` | connect |
| `GET /v1/sandboxes/{id}/{processes,events,history,disk}?limit` | inspect (the runner's administration reads; `history` = its exec list) |
| `GET /v1/pools`, `GET /v1/me` | read, any |
| `GET /healthz`, `GET /openapi.json`, `GET /swagger.json` | none (OpenAPI 3.1 of control and data plane); `/healthz` names `ledgerLoaded` |
| `GET /internal/v1/bindings` | no API key: a `sandbox-status` token (the transfer role's feed, "Binding ledger") |

Another tenant's sandbox id answers `404 SANDBOX_NOT_FOUND` on every route.

`restoreState` (`none` | `running` | `done`, the runner's account) is always in the create answer (`none`
on `created: true`), in `GET /v1/sandboxes/{id}` and in the list; a runner status without the field counts by its
older `restored` flag (true → `running`, else `none`). On `created: false` and on `GET …/{id}` the broker asks
the sandbox's runner for it (and for generation, expiry, metadata) instead of using the table's view of up to one poll
ago; a runner that holds no such sandbox any more makes create bind a new one and GET answer `410`. Body: exactly one
JSON value (data after it → `400 INVALID_BODY`). `PATCH {"metadata":{}}` empties the metadata. PATCH and token calls
of one sandbox run one after the other (two extensions add up). An extension sends the new transfer token together
with the ledger's generation and the new receipt; a runner's `410` on PATCH, DELETE, token or inspect is `410 SANDBOX_GONE` at once. A runner's internal answer above 8 MiB (inspect) →
`502 RUNNER_ANSWER_TOO_LARGE`, never a cut body. Like the edge: `503 UNAVAILABLE` only when nothing reached the runner,
`502 UPSTREAM_UNCLEAR` when the call went out and no answer came.

Data plane (`Authorization: Bearer <token>`, below `/v1/sandboxes/{id}`) — the allow-list in `edge.go`:
`POST /restore` (64 MiB), `POST /execs` (1 MiB), `GET /execs`, `GET /execs/{execId}`, `GET /execs/{execId}/events`
(NDJSON, flushed per read, `X-Accel-Buffering: no`), `POST /execs/{execId}/continue` (16 MiB), `POST …/kill` (64 KiB),
`GET /files?path=`, `GET|PUT /files/{path}` (PUT ≤ 1 GiB, `411` without `Content-Length`), `GET /manifest`,
`GET /drive/status`, `POST /drive/{stage,upload,commit,pull,materialize,merge,resolve,pin}` (16 MiB),
`GET|PUT /drive/blobs/{sha256}`. Everything else, any other method included: `404 ROUTE_NOT_FOUND`, never forwarded.
Removed before forwarding: hop-by-hop headers (and every header `Connection` names, every `Proxy-*`), `X-API-Key`,
`Cookie`, `Forwarded`/`X-Forwarded-*`/`X-Real-Ip`, `Idempotency-Key`/`X-Idempotency-Key` (they would let Go's transport
replay a POST), the gateway headers, every `X-Sandbox-*`. The token is forwarded; the runner checks it again. Rate:
`dataPerMinute` per sandbox. A PUT needs the `Content-Length` header itself (`411` without it, also when not chunked).

Outcome codes: `503 UNAVAILABLE` + `Retry-After` only when nothing was sent (dial error, no runner);
`502 UPSTREAM_UNCLEAR` when the call reached the runner and its answer did not arrive (or no headers within 6 min): the
outcome is unknown, the edge never repeats it — idempotent repeats are the client's (`clientExecId`; repeated
`continue`). The edge itself repeats only calls without a body, and only after a dial error. A streamed body over the route's
limit → `413 BODY_TOO_LARGE`. A runner that breaks off its answer after the headers breaks the client's answer off too
(no clean end of a cut body).

Errors: `{"error", "message", "requestId", …}`; every answer carries `X-Request-Id` (a valid client value is kept).

## Table and allocation

The broker polls `GET /internal/v1/status` of every runner of every pool every 2 s (and once on a miss; concurrent
misses share one poll). A poll runs on its own context: a caller that leaves never marks the runners unreachable. A
runner that misses a poll keeps its last answer (and sandbox) for 15 s but is never offered for a bind; a bind or PATCH
counts as its latest answer. A runner that drops out of the DNS (readiness while it drains) but held a sandbox is still
asked directly until it answers without the sandbox or misses the 15 s. What this broker bound, changed or released
after a poll started wins over that poll's answers: a poll in flight never brings back a released sandbox nor an older
generation or expiry.

Allocation: `POST /internal/v1/bind` on an idle runner in random order, on its own context (a caller that leaves leaves
no bind of unknown outcome; no further runner is tried for it). A `503` (busy, draining, broken), a `409` or a dial
error → the next runner; a fresh pod's refused first connection is retried once after 200 ms. A bind whose answer did
not come (call sent) binds the same runner again (the runner answers a repeated bind of its sandbox with `200`); if that
stays unclear the broker releases that runner first and only then tries the next; if the release is unclear too, the
create ends with `502 UPSTREAM_UNCLEAR` (the next poll finds the sandbox by its workspace key). Bind attempts end
`waitSeconds` + 30 s after the start. Creates of one (tenant, workspace key) and PATCH/token calls of one sandbox are
serialised (locks live only while held or waited for). Wrong pod: a runner answering `404 SANDBOX_NOT_FOUND` (a reused
address) or not answering at all → one table refresh → `410 SANDBOX_GONE` if the sandbox is nowhere; a runner's own
`410` passes through.

## Time limits

No `ReadTimeout`/`WriteTimeout` on the listeners (streams and transfers are long); instead every body read and every
answer write renews a 60 s deadline: a client that sends or reads nothing for 60 s is cut, a slow but moving one is not.
Headers: 10 s. The edge waits at most 6 min for a runner's answer headers (`502 UPSTREAM_UNCLEAR`); internal calls:
status 1.5 s, bind 30 s, PATCH and inspect 15 s, release 2 min; transfer upstream headers 300 s.

## Transfer

The runner sends its drive transfers to `BROKER_TRANSFER_URL` as to an HTTP proxy (absolute-form request, header
`X-Transfer-Token`). Forwarded only when: the token verifies (`sandbox-transfer`), its tenant has a drive, the method is
GET/HEAD/PUT/POST, the path lies below `/drive-content/workingCopies/` (no dot segments, no encoded slash), the `Host`
is the tenant's upstream host or one of `drive.hosts`. Otherwise `403 TRANSFER_REFUSED`. Forwarded to the tenant's
upstream with the `Host` header unchanged, `Authorization: Bearer <tenant credential>` (a `TRANSFER` credential of the
tenant on a multi-tenant drive, "Drive credential"), `X-Drive-Token` passed, `X-Drive-Call-Class: background` set
when the runner sends no class (an explicit class is kept: the drive counts transfers against its background slots and
request budget, not the interactive ones),
`X-Transfer-Token`/the runner's `Authorization`/`X-Sandbox-*`/hop-by-hop (and what `Connection` names, `Proxy-*`)/the
client's `Forwarded`, `X-Forwarded-*`, `X-Real-Ip` removed (`X-Forwarded-For` is set to the peer) — the same shape as
the nginx transfer proxy it replaces (the drive binds a working-copy token to the host of the credential). Metric and
audit route: `GET|HEAD|PUT|POST|OTHER /drive-content/workingCopies/*` (a client's method text never becomes a label).
An upstream that breaks off its answer breaks the runner's answer off too.

### Transfer budgets

Each replica of the `transfer` role admits a stream before any byte goes upstream:

| Limit | Where | Default | Refusal / cut |
|---|---|---|---|
| concurrent streams of a tenant | `limits.transferStreams` (1–1024) | 4 × `quota.liveSandboxes` (the runner's transfer workers per live sandbox; 16 by default) | `429 TRANSFER_STREAMS` with `Retry-After` (the runner waits and repeats) |
| concurrent streams of all tenants | `BROKER_TRANSFER_STREAMS_PER_REPLICA` | 64 | `429 TRANSFER_STREAMS` |
| bytes per minute of a tenant (both directions) | `limits.transferBytesPerMinute` (1 MiB–1 TiB) | 2 GiB | `429 TRANSFER_BUDGET` before the stream; a stream that crosses it is throttled (it waits for the bucket, the wait does not count against the minimum rate), never cut. One bucket per tenant and replica, always at the limit of the tenant file in force: a reload that lowers it holds for streams already open too |
| duration of a stream | `limits.transferMaxSeconds` (60–86400) | 1800 | cut (not renewed by progress) |
| minimum rate | fixed | 16 KiB/s, measured over every 60-s window (960 KiB) | cut (request body until its end, then the answer body; the wait for answer headers is not counted) |

A cut cancels the upstream request and closes the client connection; a `429` on a request with a body closes the
connection too. The slot is released once on every path. Reserved streams of all tenants above the replica capacity
are a warning at load. Metrics `sandbox_transfer_streams`, `sandbox_transfer_bytes_total`,
`sandbox_transfer_cut_total` (`lifetime`, `min_rate`), `sandbox_transfer_throttled_total`,
`sandbox_transfer_refused_total` (by tenant and reason).

Revocation: beside `api` the role reads the ledger in memory; alone (the shipped Deployment) it reads the api's
bindings feed ("Binding ledger"). Either way the transfer token of a released (tombstoned) sandbox, of an unknown
sandbox or of a revoked generation is refused within one poll interval.

## Audit and metrics

One JSON line per call on stdout: time, request id, role, tenant, key id or token `jti`, sandbox id, route template,
status, error code, duration, bytes in/out, source, gateway token id, exec id, SHA-256 of the command (text only with
`audit.commandText: full`), SHA-256 of a file path. Never env values, output, file contents, tokens, keys or file
names. Lifecycle lines (`kind: lifecycle`) for created and released. `/metrics` (own listener): requests by role,
route and status; refusals by tenant and code; creations; capacity wait; live sandboxes by tenant and pool; runners by
pool and state; table age; tenant file reloads by result (`sandbox_broker_tenant_reloads_total{result="ok|error"}`) and
`sandbox_broker_tenant_file_invalid` (1 while the file on disk is refused); the ledger:
`sandbox_broker_ledger_write_bytes_total{tenant}`, `sandbox_broker_ledger_writes_total{tenant,result}` (`ok`,
`conflict`, `budget`, `too_large`, `unavailable`), `sandbox_broker_ledger_shard_bytes_max{tenant}`;
`sandbox_runner_suspect{pool}`; `sandbox_runner_accepts_unbound_tokens{pool}` (verified runners with
`RUNNER_REQUIRE_BOUND_TOKENS=0`, logged once per runner: the upgrade window only, alert when it stays above 0); on a `transfer` role without `api` `sandbox_broker_routing_feed_age_seconds`. No
sandbox ids as labels. The role label is the call's role (`edge` for data calls, not the
listener's `api`).

## Tests

`go test ./...`, runners simulated by httptest fakes after the contract
(`harness_test.go`): keys and constant-time compare, expiry and source ranges, scopes (key and token), tenant filter on
every route, create answer and workspace key, allocation over busy and refusing runners, waiting for capacity, quota,
rate limit and refill, route allow-list, header removal and the audit line, body limits and 411, unbuffered streams,
reused pod address 404 → refresh → 410 and a lost pod, a runner's 410, `revokeOlder`, token checks and rotation with
two key ids, transfer (forwarding, host, path, method, token, tenant), the table's grace, pools / health / OpenAPI /
metrics, the YAML reader and the tenant file. Review round 0.7 (`review_fixes_test.go`, each red before
its fix): unclear bind (same runner again; release before the next), a client leaving during a bind, `restoreState`,
idempotency headers, 502 against 503 and the streamed 413, a broken-off answer, transfer labels / revocation / header
removal, create before the first full poll, a poll with a canceled caller, a poll in flight during a release, the
grace right after a bind, a runner missing from the DNS, lower tenant ceilings, an inspect answer over 8 MiB, trailing
JSON, `metadata: {}`, the edge role label, PUT without `Content-Length`, the locks' lifetime, two concurrent
extensions, a stalled body and a runner without headers. Operations (`operations_test.go`): a forged `X-Forwarded-For` on
the main listener is ignored once the ingress listener is set (a key with `sourceRanges` is refused), a real one on the
ingress listener counts (also `X-Forwarded-Proto`), behaviour without the setting as in 0.7; reload: a revoked key is
refused without a restart while a token minted before keeps working, a removed tenant, an invalid file (syntax, issuer,
empty, missing) keeps the configuration in force and is reported once, a ConfigMap-style symlink swap is noticed,
`SIGHUP` reloads at once, a rotated drive credential (transfer) reloads and an empty one is refused. Isolation and
ledger (`isolation_test.go`, `ledger_store_test.go`, `keys_test.go`): X-S6 a lying runner (another runner's sandbox,
with and without a captured receipt), X-S7 an internal token replayed on another runner, X-S8 bound data tokens,
X-S9 nothing a runner accepts can be made with the edge's keys, X-S10 receipt rollback after PATCH, revocation and
release, X-S11 address reuse and a lost runner that returns, T-S2 tombstones, the bindings feed, a binding newer than
the feed and `ROUTING_STALE`, T-S3 churn within the write budget, `LEDGER_BUDGET`, releases that wait without
blocking their shard, expiry coalescing and the 80 % shard; the file store and the ConfigMap store against a fake
Kubernetes API (CAS, `409`, pagination, unreachable), start refusals and `keygen -audiences`.

## Not in version 1

Warm-pool management, an audit API, queueing with fairness, network modes other than
`none`, collecting the runners' `/metrics`, a limit of concurrent calls per tenant, lifecycle lines for expiry, drain
and lost pods (needs a terminal event from the runner), a lease and fencing for several api replicas.

More than one `api,edge` replica is still not supported in 2.0: the ledger makes every binding durable and
answers a broker restart without loss, but two writers have no lease or fencing yet (a later release). Keep one replica and
strategy `Recreate`.

#!/usr/bin/env python3
"""End-to-end test of the sandbox service against the compose stack of deploy/compose (standard library only).

Runs the end-to-end sequence through the broker (create, restore with drive blobs through the transfer role, exec
with events, a connection cut mid-stream and resume with the cursor, drive pause and continue, files PUT/GET, release),
then: a killed runner answers 410, a broker restart keeps the sandboxes working, tenant A never sees tenant B's
sandbox (404), and the negative cases of the sections key, token, edge and transfer that compose can carry. Section
ingress: the broker's second listener (BROKER_INGRESS_LISTEN) is the only one whose X-Forwarded-For / -Proto count
(a key with sourceRanges, the create answer's url). Section reload: the tenant file swapped on disk (a removed key, a
removed tenant, a refused file) reaches the api+edge and the transfer role within the check interval and at once on
SIGHUP; data tokens minted before stay valid.

Started by runner/test/service-e2e.sh (which starts and stops the stack); needs the SBX_IT_* variables of the env file
deploy/compose/up.sh writes. Prints one PASS/FAIL line per check; exit 1 when a check failed.

Where the design leaves a status open (e.g. "401 / 404 / 410"), a check accepts the listed values and prints the one it
got. Keys, tokens and credentials are read from SBX_IT_SECRETS and never printed.
"""
import argparse
import base64
import hashlib
import http.client
import json
import os
import secrets
import socket
import subprocess
import sys
import time
import urllib.parse

SECTIONS = ["health", "key", "create", "restore", "attach", "exec", "drive", "transfer", "files", "token", "edge", "tenant", "release",
            "runnerloss", "brokerrestart", "ingress", "reload", "hygiene", "rate"]

ENV = os.environ
PORT = int(ENV.get("SBX_IT_BROKER_PORT", "18480"))
INGRESS_PORT = int(ENV.get("SBX_IT_INGRESS_PORT", "18490"))
DRIVE_ADMIN_PORT = int(ENV.get("SBX_IT_DRIVE_ADMIN_PORT", "18499"))
# BROKER_TENANTS_RELOAD_INTERVAL of deploy/compose/compose.yaml (every role)
RELOAD_INTERVAL_SECONDS = 2.0
SECRETS = ENV.get("SBX_IT_SECRETS", "")
COMPOSE_FILE = ENV.get("SBX_IT_COMPOSE_FILE", "")
KID = ENV.get("SBX_IT_KID", "")

passed = 0
failed = 0
failures = []
minted_tokens = []
env_marker = "e2e-env-" + secrets.token_hex(8)


def read_secret(*parts):
    with open(os.path.join(SECRETS, *parts)) as handle:
        return handle.read().strip()


def check(label, expected, actual):
    """expected: a value, or a tuple of accepted values (design leaves the choice open)."""
    global passed, failed
    ok = actual in expected if isinstance(expected, tuple) else actual == expected
    if ok:
        passed += 1
        print(f"PASS  {label}" + (f" ({actual})" if isinstance(expected, tuple) else ""), flush=True)
    else:
        failed += 1
        failures.append(label)
        shown = "|".join(str(item) for item in expected) if isinstance(expected, tuple) else expected
        print(f"FAIL  {label}: expected [{shown}], got [{actual}]", flush=True)
    return ok


def note(text):
    print(f"      {text}", flush=True)


class Answer:
    def __init__(self, status, headers, body):
        self.status, self.headers, self.body = status, headers, body

    def json(self):
        try:
            return json.loads(self.body.decode() or "null")
        except (ValueError, UnicodeDecodeError):
            return None

    def get(self, *path, default=None):
        value = self.json()
        for key in path:
            if isinstance(value, dict) and key in value:
                value = value[key]
            elif isinstance(value, list) and isinstance(key, int) and -len(value) <= key < len(value):
                value = value[key]
            else:
                return default
        return value

    @property
    def error(self):
        return self.get("error")

    def header(self, name):
        for key, value in self.headers:
            if key.lower() == name.lower():
                return value
        return None


def request(method, path, body=None, headers=None, timeout=90, port=None, raw=False):
    """One HTTP call to the broker (or the given port on 127.0.0.1); body dict → JSON."""
    connection = http.client.HTTPConnection("127.0.0.1", port or PORT, timeout=timeout)
    sent_headers = dict(headers or {})
    payload = None
    if body is not None:
        if isinstance(body, (bytes, bytearray)):
            payload = bytes(body)
        elif isinstance(body, str):
            payload = body.encode()
        else:
            payload = json.dumps(body).encode()
            sent_headers.setdefault("Content-Type", "application/json")
    try:
        connection.request(method, path, body=payload, headers=sent_headers)
        response = connection.getresponse()
        data = response.read()
        return Answer(response.status, response.getheaders(), data)
    except (ConnectionError, socket.timeout, http.client.HTTPException) as error:
        return Answer(0, [], str(error).encode())
    finally:
        connection.close()


def api(method, path, key=None, body=None, headers=None, timeout=90):
    sent = dict(headers or {})
    if key:
        sent["X-API-Key"] = key
    return request(method, path, body, sent, timeout)


def data(method, path, token, body=None, headers=None, timeout=90):
    sent = dict(headers or {})
    if token:
        sent["Authorization"] = "Bearer " + token
    return request(method, path, body, sent, timeout)


def drive_admin(method, path, body=None):
    return request(method, path, body, port=DRIVE_ADMIN_PORT)


def compose(*args, check_exit=True, capture=True):
    result = subprocess.run(["docker", "compose", "-f", COMPOSE_FILE, *args], capture_output=capture, text=True)
    if check_exit and result.returncode != 0:
        raise RuntimeError(f"docker compose {' '.join(args)} failed: {result.stderr.strip()[:300]}")
    return result


def probe(method, url, headers=None, body=None, proxy=None):
    """One request from the toolbox container inside the `sandbox` network (past the edge)."""
    args = ["exec", "-T", "toolbox", "/sbxtool", "probe", method, url]
    for name, value in (headers or {}).items():
        args += ["-H", f"{name}: {value}"]
    if body is not None:
        args += ["--data", body if isinstance(body, str) else json.dumps(body)]
    if proxy:
        args += ["--proxy", proxy]
    result = compose(*args, check_exit=False)
    status_line, _, rest = result.stdout.partition("\n")
    try:
        status = int(status_line.strip())
    except ValueError:
        status = 0
    return Answer(status, [], rest.encode())


def b64url_decode(text):
    return base64.urlsafe_b64decode(text + "=" * (-len(text) % 4))


def b64url(raw):
    return base64.urlsafe_b64encode(raw).rstrip(b"=").decode()


def token_claims(token):
    try:
        return json.loads(b64url_decode(token.split(".")[1]))
    except (IndexError, ValueError):
        return {}


AUDIENCE_KEYS = {"sandbox-data": "data", "sandbox-internal": "internal", "sandbox-receipt": "receipt",
                 "sandbox-transfer": "transfer", "sandbox-status": "status"}


def mint(claims, alg="EdDSA", kid=None):
    """Signs claims with the deployment's key of the claims' audience (sbxtool in the test kit image)."""
    audience = AUDIENCE_KEYS.get(claims.get("aud"))
    key = f"/k/{audience}-signing-key.pem" if audience else "/k/signing-key.pem"
    result = subprocess.run(
        ["docker", "run", "--rm", "-v", os.path.join(SECRETS, "signing") + ":/k:ro", "--entrypoint", "/sbxtool",
         "sbx-it/testkit:local", "mint", "--key", key, "--kid", kid or KID, "--alg", alg,
         "--claims", json.dumps(claims)], capture_output=True, text=True)
    if result.returncode != 0:
        raise RuntimeError("mint failed: " + result.stderr.strip()[:200])
    token = result.stdout.strip()
    minted_tokens.append(token)
    return token


def tampered(token):
    header, payload, signature = token.split(".")
    raw = bytearray(b64url_decode(signature))
    raw[0] ^= 0x01
    return f"{header}.{payload}.{b64url(bytes(raw))}"


def alg_none(token):
    header = json.loads(b64url_decode(token.split(".")[0]))
    header["alg"] = "none"
    return b64url(json.dumps(header).encode()) + "." + token.split(".")[1] + "."


def sandbox_path(answer):
    """The data-plane path of a create answer (`url` may be absolute)."""
    url = answer.get("url") or ""
    return urllib.parse.urlparse(url).path if "://" in url else url


def sha(text):
    return hashlib.sha256(text.encode() if isinstance(text, str) else text).hexdigest()


class EventFollower:
    """Follows GET …/execs/{id}/events with a cursor; dedupes by seq, records what a reader sees."""

    def __init__(self, path, token):
        self.path, self.token = path, token
        self.after = 0
        self.events = []
        self.seen = set()
        self.duplicates = 0
        self.heartbeats = 0
        self.ends = []
        self.calls = 0
        self.exit = None

    def call(self, wait_seconds=10, cut_after_lines=None):
        """One long-poll call; with cut_after_lines the socket is closed after that many lines (a cut connection)."""
        self.calls += 1
        connection = http.client.HTTPConnection("127.0.0.1", PORT, timeout=wait_seconds + 30)
        connection.request("GET", f"{self.path}/events?after={self.after}&waitSeconds={wait_seconds}",
                           headers={"Authorization": "Bearer " + self.token})
        response = connection.getresponse()
        status = response.status
        if status != 200:
            body = response.read()
            connection.close()
            return status, body
        lines = 0
        content_type = response.getheader("Content-Type") or ""
        try:
            while True:
                line = response.readline()
                if not line:
                    break
                line = line.strip()
                if not line:
                    continue
                lines += 1
                event = json.loads(line)
                self.take(event)
                if event.get("type") == "end":
                    break
                if cut_after_lines is not None and lines >= cut_after_lines:
                    connection.sock.shutdown(socket.SHUT_RDWR)
                    break
        finally:
            connection.close()
        return status, content_type.encode()

    def take(self, event):
        kind = event.get("type")
        if kind == "heartbeat":
            self.heartbeats += 1
            return
        if kind == "end":
            self.ends.append(event)
            if event.get("next") is not None:
                self.after = max(self.after, int(event["next"]))
            return
        seq = event.get("seq")
        if kind == "gap":
            self.events.append(event)
            if event.get("to") is not None:
                self.after = max(self.after, int(event["to"]))
            return
        if seq is not None:
            if seq in self.seen:
                self.duplicates += 1
                return
            self.seen.add(seq)
            self.after = max(self.after, int(seq))
        self.events.append(event)
        if kind == "exit":
            self.exit = event

    def follow(self, deadline_seconds=90, wait_seconds=10, stop_at=None):
        """Calls until exit (or until an event of type stop_at arrives)."""
        start = time.time()
        while self.exit is None and time.time() - start < deadline_seconds:
            status, _ = self.call(wait_seconds)
            if status != 200:
                return status
            if stop_at and any(event.get("type") == stop_at for event in self.events):
                return 200
        return 200

    def stdout(self):
        return "".join(event.get("data", "") for event in self.events if event.get("type") == "stdout")

    def stderr(self):
        return "".join(event.get("data", "") for event in self.events if event.get("type") == "stderr")

    def of_type(self, kind):
        return [event for event in self.events if event.get("type") == kind]


# --------------------------------------------------------------------------------------------------------------------

class State:
    key_a = key_a_readonly = key_a_expired = key_a_spare = key_a_ranged = key_b = ""
    ids = {}  # ids.json of sbxtool gen: key ids by name
    a1 = None  # create answer of tenant A's first sandbox
    a1_path = ""
    a1_token = ""
    b1 = None
    b1_path = ""
    b1_token = ""


def wait_for_pool(key, idle=2, seconds=30):
    answer = None
    for _ in range(seconds * 2):
        answer = api("GET", "/v1/pools", key)
        pools = answer.get("pools") or []
        if answer.status == 200 and pools and sum(int(pool.get("idle", 0)) for pool in pools) >= idle:
            return answer
        time.sleep(0.5)
    return answer


def create(key, workspace_key, **extra):
    body = {"workspaceKey": workspace_key, **extra}
    return api("POST", "/v1/sandboxes", key, body)


def runner_of(sandbox_id):
    """The compose service whose runner holds the sandbox (asked on its internal port with a status token and a nonce)."""
    claims = {"iss": token_claims(State.a1_token).get("iss", "sandbox.compose"), "aud": "sandbox-status",
              "sub": "broker", "iat": int(time.time()), "exp": int(time.time()) + 60, "jti": secrets.token_hex(8)}
    status_token = mint(claims)
    nonce = base64.urlsafe_b64encode(secrets.token_bytes(32)).decode().rstrip("=")
    for service in ("runner-a", "runner-b"):
        answer = probe("GET", f"http://{service}:8081/internal/v1/status?nonce={nonce}", {"Authorization": "Bearer " + status_token})
        if answer.status == 200 and sandbox_id in answer.body.decode(errors="replace"):
            return service
    return None


def section_health():
    answer = request("GET", "/healthz")
    check("health: broker /healthz answers 200", 200, answer.status)
    answer = wait_for_pool(State.key_a)
    check("health: GET /v1/pools shows the pool with two idle runners", (2,),
          sum(int(pool.get("idle", 0)) for pool in (answer.get("pools") or [])))
    answer = api("GET", "/v1/me", State.key_a)
    check("health: GET /v1/me names tenant-a and its scopes", "200|tenant-a|yes",
          f"{answer.status}|{answer.get('tenant')}|{'yes' if 'sandboxes:create' in (answer.get('scopes') or []) else 'no'}")
    for service in ("runner-a", "runner-b"):
        mode = compose("exec", "-T", service, "stat", "-c", "%a", "/var/lib/sandbox-drive", check_exit=False).stdout.strip()
        check(f"health: {service} set its drive state directory to 0700 itself", "700", mode)
    answer = request("GET", "/openapi.json")
    check("health: GET /openapi.json serves the API document", 200, answer.status)


def section_key():
    body = {"workspaceKey": "e2e-key"}
    answer = api("POST", "/v1/sandboxes", None, body)
    check("key: no key → 401 UNAUTHENTICATED", "401|UNAUTHENTICATED", f"{answer.status}|{answer.error}")
    unknown = "sbk_" + "x" * 12 + "_" + b64url(secrets.token_bytes(32))
    answer = api("POST", "/v1/sandboxes", unknown, body)
    check("key: unknown key → 401 UNAUTHENTICATED", "401|UNAUTHENTICATED", f"{answer.status}|{answer.error}")
    answer = api("POST", "/v1/sandboxes", "not-a-key", body)
    check("key: malformed key → 401 UNAUTHENTICATED", "401|UNAUTHENTICATED", f"{answer.status}|{answer.error}")
    known_id_wrong_secret = State.key_a[: len("sbk_") + 13] + b64url(secrets.token_bytes(32))
    answer = api("POST", "/v1/sandboxes", known_id_wrong_secret, body)
    check("key: known key id with a wrong secret → 401 UNAUTHENTICATED", "401|UNAUTHENTICATED", f"{answer.status}|{answer.error}")
    answer = api("POST", "/v1/sandboxes", State.key_a_expired, body)
    check("key: expired key → 401 KEY_EXPIRED", "401|KEY_EXPIRED", f"{answer.status}|{answer.error}")
    answer = api("POST", "/v1/sandboxes", State.key_a_readonly, body)
    check("key: key without sandboxes:create → 403 FORBIDDEN", "403|FORBIDDEN", f"{answer.status}|{answer.error}")
    answer = api("GET", "/v1/sandboxes", State.key_a_readonly)
    check("key: the read-only key may list", 200, answer.status)
    check("key: every answer carries X-Request-Id", True, bool(answer.header("X-Request-Id")))
    note("source ranges: section ingress (they need the forwarded address of the ingress listener)")


def section_create():
    answer = create(State.key_a, "e2e/../x")
    check("create: invalid workspace key → 400 INVALID_WORKSPACE_KEY", "400|INVALID_WORKSPACE_KEY", f"{answer.status}|{answer.error}")
    answer = create(State.key_a, "e2e-a-1", env={"PATH": "/tmp"})
    check("create: refused env name → 400 INVALID_ENV", "400|INVALID_ENV", f"{answer.status}|{answer.error}")
    answer = create(State.key_a, "e2e-a-1", unknownField=True)
    check("create: unknown body field → 400 INVALID_BODY", "400|INVALID_BODY", f"{answer.status}|{answer.error}")

    started = time.time()
    answer = create(State.key_a, "e2e-a-1", env={"E2E_MARKER": env_marker}, tokenTtlSeconds=1800, metadata={"suite": "e2e"})
    elapsed_ms = int((time.time() - started) * 1000)
    check("create: POST /v1/sandboxes → 201 created, state ready", "201|True|ready",
          f"{answer.status}|{answer.get('created')}|{answer.get('state')}")
    note(f"create took {elapsed_ms} ms")
    State.a1, State.a1_path, State.a1_token = answer, sandbox_path(answer), answer.get("token") or ""
    sandbox_id = answer.get("sandboxId") or ""
    check("create: url is /v1/sandboxes/{sandboxId}", True, State.a1_path.endswith("/v1/sandboxes/" + sandbox_id) and bool(sandbox_id))
    check("create: answer carries token, tokenExpiresAt, expiresAt, uid, workspace", "yes|yes|yes|yes|/workspace",
          "|".join("yes" if answer.get(field) else "no" for field in ("token", "tokenExpiresAt", "expiresAt", "uid"))
          + "|" + str(answer.get("workspace")))
    check("create: runner block names apiVersion and contractVersion", "yes|yes",
          ("yes" if answer.get("runner", "apiVersion") else "no") + "|" + ("yes" if answer.get("runner", "contractVersion") else "no"))
    claims = token_claims(State.a1_token)
    check("create: token claims aud sandbox-data, sub = sandbox, tid = tenant-a, kid in header",
          f"sandbox-data|{sandbox_id}|tenant-a|{KID}",
          f"{claims.get('aud') if not isinstance(claims.get('aud'), list) else claims.get('aud')[0]}|{claims.get('sub')}|{claims.get('tid')}|"
          f"{json.loads(b64url_decode(State.a1_token.split('.')[0])).get('kid') if State.a1_token else ''}")
    check("create: the env value is not echoed in the answer", False, env_marker in answer.body.decode(errors="replace"))
    again = create(State.key_a, "e2e-a-1")
    check("create: the same workspace key returns the live sandbox (200, created false)", f"200|False|{sandbox_id}",
          f"{again.status}|{again.get('created')}|{again.get('sandboxId')}")
    check("create: restoreState none in the 201 and in the created-false answer before the restore", "none|none",
          f"{State.a1.get('restoreState')}|{again.get('restoreState')}")
    answer = create(State.key_a, "e2e-a-1", ifExists="fail")
    check("create: ifExists fail on a live key → 409 WORKSPACE_ACTIVE", "409|WORKSPACE_ACTIVE", f"{answer.status}|{answer.error}")
    answer = api("GET", f"/v1/sandboxes/{sandbox_id}", State.key_a)
    check("create: GET /v1/sandboxes/{id} names the workspace key", "200|e2e-a-1", f"{answer.status}|{answer.get('workspaceKey')}")
    answer = api("GET", "/v1/sandboxes?workspaceKey=e2e-a-1", State.key_a)
    check("create: the list filtered by workspace key holds it", [sandbox_id],
          [entry.get("sandboxId") for entry in (answer.get("sandboxes") or [])])


def section_restore():
    blob = drive_admin("POST", "/_test/blobs", {"hostId": "host-a", "contentBase64": base64.b64encode(b"alpha\n").decode()})
    State.blob_alpha = blob.json() or {}
    entry = {"path": "notes/a.txt", "nodeId": 1, "versionId": 11, "sha256": State.blob_alpha.get("sha256"),
             "size": State.blob_alpha.get("size"), "url": State.blob_alpha.get("url")}
    mark = (drive_admin("GET", "/_test/log").json() or {}).get("next", 0)
    answer = data("POST", f"{State.a1_path}/execs", State.a1_token, {"command": "true", "waitSeconds": 5})
    check("restore: an exec before the restore → 409 NOT_RESTORED", "409|NOT_RESTORED", f"{answer.status}|{answer.error}")
    answer = data("POST", f"{State.a1_path}/restore", State.a1_token,
                  {"mode": "drive", "drive": {"spaceId": 7, "cursor": 1, "entries": [entry], "mounts": []}})
    check("restore: POST {url}/restore in drive mode → 200 with proxy transfer", "200|drive|proxy",
          f"{answer.status}|{answer.get('mode')}|{answer.get('transfer')}")
    view = api("GET", f"/v1/sandboxes/{State.a1.get('sandboxId')}", State.key_a)
    check("restore: GET /v1/sandboxes/{id} → restoreState done", "200|done", f"{view.status}|{view.get('restoreState')}")
    if answer.status != 200:
        note(f"restore answer: {answer.body[:300]!r}")
    log = (drive_admin("GET", f"/_test/log?after={mark}").json() or {}).get("entries") or []
    reads = [line for line in log if line.get("method") == "GET" and State.blob_alpha.get("blobId", "-") in line.get("path", "")]
    check("restore: the blob was read from tenant A's drive through the transfer role with A's credential", "200|host-a|True|False",
          "|".join(str(reads[0].get(field)) for field in ("status", "credentialHost", "hasDriveToken", "hasTransferToken")) if reads else "no read")
    if reads:
        # B: the drive binds the working-copy token to the host of the credential; a host-id header is optional
        check("restore: no other drive host id reached the drive", ("host-a", "(none)"), reads[0].get("hostIdHeader") or "(none)")
    answer = data("POST", f"{State.a1_path}/execs", State.a1_token, {"command": "cat notes/a.txt", "waitSeconds": 20})
    check("restore: the restored file is in the workspace", "alpha", ((answer.get("result", "stdout", "head") or "")).strip())
    answer = data("POST", f"{State.a1_path}/restore", State.a1_token, {"files": [{"path": "x.txt", "contentBase64": "eA=="}]})
    check("restore: a second restore → 409 ALREADY_RESTORED", "409|ALREADY_RESTORED", f"{answer.status}|{answer.error}")


def section_attach():
    """create twice with one workspace key while an exec runs: the second call attaches (created false), no release."""
    path, first_token = State.a1_path, State.a1_token
    sandbox_id = State.a1.get("sandboxId")
    answer = data("POST", f"{path}/execs", first_token, {"command": "for i in 1 2 3 4 5 6; do echo tick-$i; sleep 0.5; done", "timeoutSeconds": 30})
    exec_id = answer.get("execId")
    check("attach: an exec runs with the first token", "201|running", f"{answer.status}|{answer.get('state')}")
    again = create(State.key_a, "e2e-a-1")
    second_token = again.get("token") or ""
    check("attach: create with the same workspace key → 200, created false, the same sandbox, a token", f"200|False|{sandbox_id}|yes",
          f"{again.status}|{again.get('created')}|{again.get('sandboxId')}|{'yes' if second_token else 'no'}")
    check("attach: created false after the restore carries restoreState done", "done", again.get("restoreState"))
    check("attach: the second token is a new one for the same sandbox", f"True|{sandbox_id}",
          f"{second_token != first_token}|{token_claims(second_token).get('sub')}")
    follower = EventFollower(f"{path}/execs/{exec_id}", first_token)
    follower.follow(deadline_seconds=30, wait_seconds=5)
    check("attach: the exec started before goes on with the first token to its exit (no release)", "tick-1 tick-2 tick-3 tick-4 tick-5 tick-6|OK",
          f"{' '.join(follower.stdout().split())}|{(follower.exit or {}).get('result', {}).get('status')}")
    answer = data("GET", f"{path}/execs/{exec_id}", second_token)
    check("attach: the second token reads the same exec", "200|finished", f"{answer.status}|{answer.get('state')}")
    answer = data("GET", f"{path}/execs", first_token)
    check("attach: the first token stays valid", 200, answer.status)
    answer = data("POST", f"{path}/execs", second_token, {"command": "cat notes/a.txt", "waitSeconds": 20})
    check("attach: the workspace is untouched (restored file still there)", "alpha", (answer.get("result", "stdout", "head") or "").strip())
    answer = api("GET", f"/v1/sandboxes?workspaceKey=e2e-a-1", State.key_a)
    check("attach: still exactly one sandbox for the workspace key", [sandbox_id], [entry.get("sandboxId") for entry in (answer.get("sandboxes") or [])])


def section_exec():
    path, token = State.a1_path, State.a1_token
    answer = data("POST", f"{path}/execs", token, {"command": "echo quick", "waitSeconds": 20})
    check("exec: waitSeconds returns a short command finished in the same call", "201|finished|OK|quick",
          f"{answer.status}|{answer.get('state')}|{answer.get('result', 'status')}|{(answer.get('result', 'stdout', 'head') or '').strip()}")
    client_exec_id = "e2e-" + secrets.token_hex(8)
    body = {"command": "echo once >> once.txt; sleep 1", "waitSeconds": 0, "clientExecId": client_exec_id}
    first = data("POST", f"{path}/execs", token, body)
    repeat = data("POST", f"{path}/execs", token, body)
    check("exec: a repeated start with the same clientExecId → 200 with the first execId (201 first)",
          f"201|200|{first.get('execId')}", f"{first.status}|{repeat.status}|{repeat.get('execId')}")
    check("exec: the repeat carries the fields of the 201", sorted((first.json() or {}).keys()), sorted((repeat.json() or {}).keys()))
    EventFollower(f"{path}/execs/{first.get('execId')}", token).follow(deadline_seconds=20, wait_seconds=5)
    answer = data("POST", f"{path}/execs", token, {"command": "cat once.txt; rm once.txt", "waitSeconds": 20})
    check("exec: the command of a repeated start ran once", "once", (answer.get("result", "stdout", "head") or "").strip())
    answer = data("POST", f"{path}/execs", token, {"command": "true", "clientExecId": "bad id!"})
    check("exec: an invalid clientExecId → 400 INVALID_BODY", "400|INVALID_BODY", f"{answer.status}|{answer.error}")

    command = "for i in $(seq 1 40); do echo line-$i; sleep 0.1; done; echo to-stderr >&2"
    answer = data("POST", f"{path}/execs", token, {"command": command, "timeoutSeconds": 60, "waitSeconds": 0})
    exec_id = answer.get("execId")
    check("exec: POST {url}/execs → 201 running with an execId", "201|running|yes",
          f"{answer.status}|{answer.get('state')}|{'yes' if exec_id else 'no'}")
    follower = EventFollower(f"{path}/execs/{exec_id}", token)
    status, content_type = follower.call(wait_seconds=10, cut_after_lines=3)
    check("exec: events answer 200 application/x-ndjson", "200|yes", f"{status}|{'yes' if b'ndjson' in content_type else 'no'}")
    cut_at = follower.after
    note(f"connection cut after 3 lines at seq {cut_at}")
    time.sleep(1.0)  # the command keeps running while nobody reads
    status = follower.follow(deadline_seconds=60, wait_seconds=5)
    lines = [line for line in follower.stdout().splitlines() if line]
    check("exec: after the cut the cursor resumes: every line once, in order", [f"line-{i}" for i in range(1, 41)], lines)
    check("exec: no event delivered twice, exactly one exit", "0|1", f"{follower.duplicates}|{len(follower.of_type('exit'))}")
    check("exec: stderr arrives as its own event type", True, "to-stderr" in follower.stderr())
    check("exec: exit carries the result (OK, exit code 0)", "OK|0",
          f"{(follower.exit or {}).get('result', {}).get('status')}|{(follower.exit or {}).get('result', {}).get('exitCode')}")
    check("exec: each call ends with an end line (waitElapsed or exit)", True,
          bool(follower.ends) and all(end.get("reason") in ("waitElapsed", "exit") for end in follower.ends)
          and follower.ends[-1].get("reason") == "exit")
    answer = data("GET", f"{path}/execs/{exec_id}", token)
    check("exec: GET {url}/execs/{id} keeps the result", "200|finished|OK",
          f"{answer.status}|{answer.get('state')}|{answer.get('result', 'status')}")
    answer = data("GET", f"{path}/execs?limit=5", token)
    check("exec: GET {url}/execs lists the recent execs", True, exec_id in answer.body.decode(errors="replace"))

    answer = data("POST", f"{path}/execs", token, {"command": "sleep 12; echo after-silence", "timeoutSeconds": 60})
    silent = EventFollower(f"{path}/execs/{answer.get('execId')}", token)
    started = time.time()
    silent.call(wait_seconds=13)
    check("exec: a heartbeat arrives within 15 s of silence", True, silent.heartbeats >= 1 and time.time() - started < 16)
    silent.follow(deadline_seconds=30, wait_seconds=10)
    check("exec: the silent command still finishes", "after-silence", silent.stdout().strip())

    answer = data("POST", f"{path}/execs", token, {"command": "sleep 300", "background": True})
    background = answer.get("execId")
    answer = data("POST", f"{path}/execs/{background}/kill", token, {"signal": "KILL"})
    killed = EventFollower(f"{path}/execs/{background}", token)
    killed.follow(deadline_seconds=20, wait_seconds=5)
    check("exec: kill ends a background exec (KILLED)", "KILLED", (killed.exit or {}).get("result", {}).get("status"))

    answer = data("POST", f"{path}/execs", token, {"command": "head -c 3000000 /dev/zero | tr '\\0' 'x' | fold -w 1000", "waitSeconds": 30})
    big = EventFollower(f"{path}/execs/{answer.get('execId')}", token)
    big.follow(deadline_seconds=60, wait_seconds=10)
    gaps = big.of_type("gap")
    check("exec: a cursor older than the 2 MiB ring gets a gap with droppedBytes", True,
          bool(gaps) and int(gaps[0].get("droppedBytes", 0)) > 0)
    check("exec: the spill file of the big output is named in the result", True,
          bool((big.exit or {}).get("result", {}).get("spillPath")))
    answer = data("GET", f"{path}/execs/none-such/events?after=0&waitSeconds=0", token)
    check("exec: unknown exec → 404 EXEC_NOT_FOUND", "404|EXEC_NOT_FOUND", f"{answer.status}|{answer.error}")
    answer = data("GET", f"{path}/execs/{exec_id}/events?after=0&waitSeconds=61", token)
    check("exec: waitSeconds above 60 → 400", 400, answer.status)


def section_drive():
    path, token = State.a1_path, State.a1_token
    answer = data("POST", f"{path}/execs", token, {"command": "printf 'beta\\n' >> notes/a.txt; drive status", "waitSeconds": 20})
    check("drive: drive status in the session runs without a pause", "OK|yes",
          f"{answer.get('result', 'status')}|{'yes' if 'notes/a.txt' in (answer.get('result', 'stdout', 'head') or '') else 'no'}")
    answer = data("POST", f"{path}/drive/stage", token, "")
    staged = [change for change in (answer.get("changes") or []) if change.get("path") == "notes/a.txt"]
    staged_sha = staged[0].get("sha256") if staged else ""
    check("drive: stage snapshots the change", sha("alpha\nbeta\n"), staged_sha)

    target = drive_admin("POST", "/_test/blobs", {"hostId": "host-a", "contentBase64": ""}).json() or {}
    answer = data("POST", f"{path}/drive/upload", token,
                  {"uploads": [{"sha256": staged_sha, "url": target.get("uploadUrl"), "headers": {"X-Drive-Token": target.get("token")}}]})
    check("drive: upload through the transfer role reaches tenant A's drive", "200|True",
          f"{answer.status}|{answer.get('uploads', 0, 'ok')}")
    stored = drive_admin("GET", f"/_test/blobs/{target.get('blobId')}").json() or {}
    check("drive: the drive holds the uploaded bytes", "alpha\nbeta\n", base64.b64decode(stored.get("contentBase64") or "").decode())

    foreign = drive_admin("POST", "/_test/blobs", {"hostId": "host-b", "contentBase64": ""}).json() or {}
    answer = data("POST", f"{path}/drive/upload", token,
                  {"uploads": [{"sha256": staged_sha, "url": foreign.get("uploadUrl"), "headers": {"X-Drive-Token": foreign.get("token")}}]})
    check("drive: an upload to tenant B's drive host from A's sandbox is refused (403)", "False|403",
          f"{answer.get('uploads', 0, 'ok')}|{answer.get('uploads', 0, 'statusCode')}")
    stored = drive_admin("GET", f"/_test/blobs/{foreign.get('blobId')}").json() or {}
    check("drive: tenant B's drive received nothing", False, stored.get("uploaded"))

    answer = data("POST", f"{path}/execs", token, {"command": "drive commit -m Plan && echo done", "timeoutSeconds": 3, "waitSeconds": 10})
    exec_id = answer.get("execId")
    follower = EventFollower(f"{path}/execs/{exec_id}", token)
    follower.follow(deadline_seconds=20, wait_seconds=5, stop_at="request")
    requests_ = follower.of_type("request")
    first = (requests_[0].get("requests") or [{}])[0] if requests_ else {}
    check("drive: drive commit pauses the exec with a request event (kind drive, verb commit)", "drive|commit|Plan",
          f"{requests_[0].get('kind') if requests_ else '-'}|{first.get('verb')}|{(first.get('payload') or {}).get('message')}")
    answer = data("GET", f"{path}/execs/{exec_id}", token)
    check("drive: the exec view shows the pause", ("paused", "running"), answer.get("state"))
    time.sleep(4)  # longer than the exec's 3 s timeout: the timer stands still while paused
    answer = data("POST", f"{path}/execs/{exec_id}/continue", token, {"responses": [{
        "requestId": first.get("requestId"), "ok": True,
        "commit": {"committed": [{"path": "notes/a.txt", "nodeId": 1, "versionId": 12, "versionNumber": 3,
                                  "sha256": staged_sha, "size": 11}]}}]})
    check("drive: continue → 202", 202, answer.status)
    repeated = data("POST", f"{path}/execs/{exec_id}/continue", token, {"responses": [{
        "requestId": first.get("requestId"), "ok": True,
        "commit": {"committed": [{"path": "notes/a.txt", "nodeId": 1, "versionId": 12, "versionNumber": 3,
                                  "sha256": staged_sha, "size": 11}]}}]})
    check("drive: the same continue again → 202 without effect", 202, repeated.status)
    follower.follow(deadline_seconds=20, wait_seconds=5)
    out = follower.stdout()
    check("drive: resumed, then exit OK with the commit line; the timer stood still", "1|OK|False|yes|yes",
          f"{len(follower.of_type('resumed'))}|{(follower.exit or {}).get('result', {}).get('status')}|"
          f"{(follower.exit or {}).get('result', {}).get('timedOut')}|{'yes' if 'committed 1 files' in out else 'no'}|{'yes' if 'done' in out else 'no'}")
    answer = data("POST", f"{path}/execs/{exec_id}/continue", token, {"responses": [{"requestId": "nope", "ok": True}]})
    check("drive: continue without a waiting request → 400 UNKNOWN_REQUEST", "400|UNKNOWN_REQUEST", f"{answer.status}|{answer.error}")


def section_transfer():
    """Transfer: the transfer role called directly from inside the sandbox network, as an escaped session would."""
    claims = token_claims(State.a1_token)
    now = int(time.time())
    transfer_claims = {**claims, "aud": "sandbox-transfer", "jti": secrets.token_hex(8), "iat": now, "exp": now + 600}
    transfer_token = mint(transfer_claims)
    expired = mint({**transfer_claims, "iat": now - 7200, "exp": now - 3600, "jti": secrets.token_hex(8)})
    blob_a = drive_admin("POST", "/_test/blobs", {"hostId": "host-a", "contentBase64": base64.b64encode(b"via transfer").decode()}).json() or {}
    blob_b = drive_admin("POST", "/_test/blobs", {"hostId": "host-b", "contentBase64": base64.b64encode(b"other tenant").decode()}).json() or {}
    proxy = "http://transfer:8080"

    def via(method, url, token, drive_token):
        headers = {}
        if token:
            headers["X-Transfer-Token"] = token
        if drive_token:
            headers["X-Drive-Token"] = drive_token
        return probe(method, url, headers, proxy=proxy)

    answer = via("GET", blob_a.get("plainUrl"), transfer_token, blob_a.get("token"))
    check("transfer: a valid transfer token of tenant A reads A's blob (control)", "200|via transfer",
          f"{answer.status}|{answer.body.decode(errors='replace')[:40]}")
    answer = via("GET", blob_a.get("plainUrl"), None, blob_a.get("token"))
    check("transfer: missing transfer token → 403", 403, answer.status)
    answer = via("GET", blob_a.get("plainUrl"), expired, blob_a.get("token"))
    check("transfer: expired transfer token → 403", 403, answer.status)
    answer = via("GET", blob_a.get("plainUrl"), State.a1_token, blob_a.get("token"))
    check("transfer: a data token (audience sandbox-data) → 403", 403, answer.status)
    answer = via("GET", blob_a.get("plainUrl"), tampered(transfer_token), blob_a.get("token"))
    check("transfer: tampered transfer token → 403", 403, answer.status)
    answer = via("GET", blob_b.get("plainUrl"), transfer_token, blob_b.get("token"))
    check("transfer: tenant A's token on tenant B's drive host → 403", 403, answer.status)
    answer = via("GET", "http://drive-a:8080/drive-content/spaces/1/nodes", transfer_token, blob_a.get("token"))
    check("transfer: another path of the drive → 403", 403, answer.status)
    answer = via("DELETE", blob_a.get("plainUrl"), transfer_token, blob_a.get("token"))
    check("transfer: DELETE → 403", 403, answer.status)
    answer = via("GET", "http://example.com/drive-content/workingCopies/blobs/x", transfer_token, "x")
    check("transfer: any other host → 403", 403, answer.status)


def section_files():
    path, token = State.a1_path, State.a1_token
    content = ("report " * 2000).encode()
    answer = data("PUT", f"{path}/files/out/report.txt", token, content)
    check("files: PUT {url}/files/out/report.txt → 200 with sha256", f"200|{sha(content)}|{len(content)}",
          f"{answer.status}|{answer.get('sha256')}|{answer.get('size')}")
    answer = data("GET", f"{path}/files/out/report.txt", token)
    check("files: GET returns the same bytes with Content-Length", f"200|True|{len(content)}",
          f"{answer.status}|{answer.body == content}|{answer.header('Content-Length')}")
    answer = data("GET", f"{path}/files?path=out", token)
    check("files: GET {url}/files?path=out lists the file", True, "report.txt" in answer.body.decode(errors="replace"))
    answer = data("GET", f"{path}/manifest", token)
    check("files: the manifest holds the file with its hash", sha(content),
          next((entry.get("sha256") for entry in (answer.get("files") or []) if entry.get("path") == "out/report.txt"), None))
    answer = data("GET", f"{path}/files/..%2F..%2Fetc%2Fpasswd", token)
    # the edge may refuse an encoded traversal itself (404 ROUTE_NOT_FOUND) before the runner (400 PATH_REFUSED)
    check("files: a path outside the workspace is refused (edge 404 or runner 400)", ("404|ROUTE_NOT_FOUND", "400|PATH_REFUSED"),
          f"{answer.status}|{answer.error}")
    service = runner_of(State.a1.get("sandboxId"))
    if service:
        answer = probe("GET", f"http://{service}:8080/v1/sandboxes/{State.a1.get('sandboxId')}/files/..%2F..%2Fetc%2Fpasswd",
                       {"Authorization": "Bearer " + token})
        check("files: past the edge the runner refuses the traversal itself → 400", 400, answer.status)
    answer = data("GET", f"{path}/files/out/none.txt", token)
    check("files: a missing file → 404 FILE_NOT_FOUND", "404|FILE_NOT_FOUND", f"{answer.status}|{answer.error}")


def section_token():
    path, token = State.a1_path, State.a1_token
    sandbox_id = State.a1.get("sandboxId")
    claims = token_claims(token)
    now = int(time.time())
    answer = data("GET", f"{path}/execs", None)
    check("token: no token → 401", (401,), answer.status)
    answer = data("GET", f"{path}/execs", tampered(token))
    check("token: tampered signature → 401 TOKEN_INVALID", "401|TOKEN_INVALID", f"{answer.status}|{answer.error}")
    answer = data("GET", f"{path}/execs", alg_none(token))
    check("token: alg none → 401 TOKEN_INVALID", "401|TOKEN_INVALID", f"{answer.status}|{answer.error}")
    unknown_kid = mint(claims, kid="unknown-kid")
    answer = data("GET", f"{path}/execs", unknown_kid)
    check("token: unknown key id → 401 TOKEN_INVALID", "401|TOKEN_INVALID", f"{answer.status}|{answer.error}")
    wrong_audience = mint({**claims, "aud": "sandbox-internal"})
    answer = data("GET", f"{path}/execs", wrong_audience)
    check("token: wrong audience → 401 TOKEN_INVALID", "401|TOKEN_INVALID", f"{answer.status}|{answer.error}")
    expired = mint({**claims, "iat": now - 7200, "exp": now - 3600, "jti": secrets.token_hex(8)})
    answer = data("GET", f"{path}/execs", expired)
    check("token: expired → 401 TOKEN_EXPIRED", "401|TOKEN_EXPIRED", f"{answer.status}|{answer.error}")
    answer = api("POST", f"/v1/sandboxes/{sandbox_id}/token", State.key_a, {"scope": ["read"], "ttlSeconds": 300})
    read_token = answer.get("token") or ""
    check("token: POST /v1/sandboxes/{id}/token mints a read token", "200|yes", f"{answer.status}|{'yes' if read_token else 'no'}")
    answer = data("GET", f"{path}/execs", read_token)
    check("token: the read token may read", 200, answer.status)
    answer = data("POST", f"{path}/execs", read_token, {"command": "true"})
    check("token: the read token may not exec → 403 FORBIDDEN", "403|FORBIDDEN", f"{answer.status}|{answer.error}")
    answer = data("PUT", f"{path}/files/x.txt", read_token, b"x")
    check("token: the read token may not write files → 403", 403, answer.status)

    # past the edge: the runner checks the same cases itself (toolbox inside the sandbox network)
    service = runner_of(sandbox_id)
    check("token: the runner's internal status (port 8081, internal token) names the sandbox", True, service is not None)
    if service:
        base = f"http://{service}:8080/v1/sandboxes/{sandbox_id}"
        cases = [("no token", None, 401), ("tampered", tampered(token), 401), ("alg none", alg_none(token), 401),
                 ("wrong audience", wrong_audience, 401), ("expired", expired, 401), ("unknown kid", unknown_kid, 401)]
        for label, candidate, expected in cases:
            headers = {"Authorization": "Bearer " + candidate} if candidate else {}
            check(f"token: past the edge the runner refuses {label} → {expected}", expected, probe("GET", base + "/execs", headers).status)
        other = mint({**claims, "sub": "sbx-not-this-one", "jti": secrets.token_hex(8)})
        answer = probe("GET", f"http://{service}:8080/v1/sandboxes/sbx-not-this-one/execs", {"Authorization": "Bearer " + other})
        check("token: past the edge a token of another sandbox → 404", 404, answer.status)
        answer = probe("GET", base + "/execs", {"Authorization": "Bearer " + token})
        check("token: past the edge the valid token works (the runner verifies offline)", 200, answer.status)
        answer = probe("GET", f"http://{service}:8081/internal/v1/status")
        check("token: the internal port without a token → 401", 401, answer.status)
        answer = probe("GET", f"http://{service}:8081/metrics")
        check("token: the runner's /metrics without an internal token → 401", 401, answer.status)
        answer = probe("GET", f"http://{service}:8081/healthz")
        check("token: the runner's /healthz on the internal port needs no token (probes)", 200, answer.status)
        check("health: runner-a's internal /healthz names apiMode service", "service", probe("GET", "http://runner-a:8081/healthz").get("apiMode"))
        check("health: runner-b's internal /healthz names apiMode both", "both", probe("GET", "http://runner-b:8081/healthz").get("apiMode"))
        check("health: runner-b's data-port /healthz names apiMode both", "both", probe("GET", "http://runner-b:8080/healthz").get("apiMode"))
        answer = probe("GET", "http://runner-a:8080/healthz")
        check("token: runner-a (mode service) has no /healthz on the data port → 404", 404, answer.status)
        answer = probe("GET", "http://runner-a:8080/v1/sessions")
        check("token: runner-a (mode service) has no session list on the data port → 404", 404, answer.status)
        answer = probe("GET", f"http://{service}:8081/internal/v1/status", {"Authorization": "Bearer " + token})
        check("token: the internal port refuses a data token → 401", 401, answer.status)

    answer = api("POST", f"/v1/sandboxes/{sandbox_id}/token", State.key_a, {"revokeOlder": True})
    fresh = answer.get("token") or ""
    check("token: revokeOlder mints a token of a higher generation", True,
          bool(fresh) and int(token_claims(fresh).get("gen", 0)) > int(claims.get("gen", 0)))
    answer = data("GET", f"{path}/execs", token)
    check("token: an earlier generation after revokeOlder → 401", (401,), answer.status)
    answer = data("GET", f"{path}/execs", read_token)
    check("token: the earlier read token stopped too → 401", (401,), answer.status)
    answer = data("GET", f"{path}/execs", fresh)
    check("token: the fresh token works", 200, answer.status)
    State.a1_token = fresh


def section_edge():
    path, token = State.a1_path, State.a1_token
    sandbox_id = State.a1.get("sandboxId")
    for route in ("/v1/sessions", "/internal/v1/status", "/metrics", f"{path}/sessions",
                  f"{path}/internal/v1/status", "/v1/sandboxes/" + sandbox_id + "/../../internal/v1/status"):
        answer = data("GET", route, token)
        check(f"edge: {route.replace(sandbox_id, '{id}')} through the public host → 404", 404, answer.status)
    answer = data("GET", "/healthz", token)
    check("edge: /healthz is the broker's own (no runner fields)", True, answer.status == 200 and b"workspaceMount" not in answer.body)
    answer = data("GET", f"{path}/execs", token, headers={"X-Sandbox-Tenant": "tenant-b", "X-Sandbox-Id": "sbx-other",
                                                         "X-Sandbox-Generation": "999"})
    check("edge: client-sent X-Sandbox-* headers have no effect", 200, answer.status)
    answer = data("GET", f"{path}/execs", token, headers={"X-API-Key": State.key_b})
    check("edge: an X-API-Key beside the token changes nothing", 200, answer.status)
    answer = data("POST", f"{path}/execs", token, {"command": "x" * (1100 * 1024)})
    check("edge: an exec body above 1 MiB → 413 BODY_TOO_LARGE", "413|BODY_TOO_LARGE", f"{answer.status}|{answer.error}")
    answer = api("POST", "/v1/sandboxes", State.key_a, {"workspaceKey": "e2e-big", "metadata": {"k": "x" * (300 * 1024)}})
    check("edge: a create body above 256 KiB → 413 BODY_TOO_LARGE", "413|BODY_TOO_LARGE", f"{answer.status}|{answer.error}")
    connection = http.client.HTTPConnection("127.0.0.1", PORT, timeout=30)
    connection.putrequest("PUT", f"{path}/files/chunked.txt")
    connection.putheader("Authorization", "Bearer " + token)
    connection.putheader("Transfer-Encoding", "chunked")
    connection.endheaders()
    connection.send(b"5\r\nhello\r\n0\r\n\r\n")
    response = connection.getresponse()
    body = response.read()
    connection.close()
    error = (json.loads(body or b"{}") or {}).get("error") if body.startswith(b"{") else None
    check("edge: PUT without Content-Length → 411 LENGTH_REQUIRED", "411|LENGTH_REQUIRED", f"{response.status}|{error}")


def section_tenant():
    answer = create(State.key_b, "e2e-b-1")
    State.b1, State.b1_path, State.b1_token = answer, sandbox_path(answer), answer.get("token") or ""
    b_id = answer.get("sandboxId") or "none"
    a_id = State.a1.get("sandboxId")
    check("tenant: tenant B creates while A holds a sandbox (A's quota does not consume B's)", 201, answer.status)
    for method, route, body in (("GET", f"/v1/sandboxes/{b_id}", None), ("PATCH", f"/v1/sandboxes/{b_id}", {"idleTimeoutSeconds": 600}),
                                ("POST", f"/v1/sandboxes/{b_id}/token", {}), ("DELETE", f"/v1/sandboxes/{b_id}", None),
                                ("GET", f"/v1/sandboxes/{b_id}/processes", None)):
        answer = api(method, route, State.key_a, body)
        check(f"tenant: A's key on B's sandbox: {method} {route.replace(b_id, '{id}')} → 404 SANDBOX_NOT_FOUND",
              "404|SANDBOX_NOT_FOUND", f"{answer.status}|{answer.error}")
    answer = api("GET", "/v1/sandboxes/sbx-does-not-exist", State.key_a)
    check("tenant: an unknown id looks the same (404 SANDBOX_NOT_FOUND)", "404|SANDBOX_NOT_FOUND", f"{answer.status}|{answer.error}")
    listing_a = api("GET", "/v1/sandboxes", State.key_a).body.decode(errors="replace")
    listing_b = api("GET", "/v1/sandboxes", State.key_b).body.decode(errors="replace")
    check("tenant: A's list never shows B's sandbox, B's never A's", "False|False", f"{b_id in listing_a}|{a_id in listing_b}")
    answer = data("GET", f"{State.b1_path}/execs", State.a1_token)
    check("tenant: A's token on B's sandbox path → 404", (404, 401), answer.status)
    answer = data("GET", f"{State.a1_path}/execs", State.b1_token)
    check("tenant: B's token on A's sandbox path → 404", (404, 401), answer.status)
    answer = create(State.key_b, "e2e-b-2")
    check("tenant: B's quota of one live sandbox → 429 TENANT_QUOTA_EXCEEDED with Retry-After", "429|TENANT_QUOTA_EXCEEDED|yes",
          f"{answer.status}|{answer.error}|{'yes' if answer.header('Retry-After') else 'no'}")
    started = time.time()
    answer = create(State.key_a, "e2e-a-2", waitSeconds=2)
    waited = time.time() - started
    check("tenant: both runners busy → 503 CAPACITY_EXHAUSTED with Retry-After after the wait", "503|CAPACITY_EXHAUSTED|yes|yes",
          f"{answer.status}|{answer.error}|{'yes' if answer.header('Retry-After') else 'no'}|{'yes' if waited >= 1.5 else 'no'}")
    answer = api("DELETE", f"/v1/sandboxes/{b_id}", State.key_b)
    check("tenant: B releases its own sandbox", "200|True", f"{answer.status}|{answer.get('released')}")


def section_release():
    sandbox_id = State.a1.get("sandboxId")
    answer = api("DELETE", f"/v1/sandboxes/{sandbox_id}", State.key_a)
    check("release: DELETE /v1/sandboxes/{id} → 200 released", "200|True", f"{answer.status}|{answer.get('released')}")
    answer = api("DELETE", f"/v1/sandboxes/{sandbox_id}", State.key_a)
    check("release: a second DELETE → 410 SANDBOX_GONE", "410|SANDBOX_GONE", f"{answer.status}|{answer.error}")
    answer = data("GET", f"{State.a1_path}/execs", State.a1_token)
    check("release: the token after release → 410 SANDBOX_GONE", ("410|SANDBOX_GONE", "404|SANDBOX_NOT_FOUND"), f"{answer.status}|{answer.error}")
    answer = wait_for_pool(State.key_a, idle=2, seconds=20)
    check("release: the runner is idle (warm) again", 2, sum(int(pool.get("idle", 0)) for pool in (answer.get("pools") or [])))


def section_runnerloss():
    answer = create(State.key_a, "e2e-a-loss")
    path, token, sandbox_id = sandbox_path(answer), answer.get("token") or "", answer.get("sandboxId") or ""
    State.a1_token = State.a1_token or token
    data("POST", f"{path}/restore", token, {"files": [{"path": "keep.txt", "contentBase64": "eA=="}]})
    service = runner_of(sandbox_id) if sandbox_id else None
    check("runnerloss: the sandbox's runner found", True, service is not None)
    if not service:
        return
    compose("kill", service)
    status, error = 0, None
    for _ in range(20):
        answer = data("GET", f"{path}/execs", token, timeout=10)
        status, error = answer.status, answer.error
        if status == 410:
            break
        time.sleep(0.5)
    check("runnerloss: a data call after the runner died → 410 SANDBOX_GONE", "410|SANDBOX_GONE", f"{status}|{error}")
    answer = api("GET", f"/v1/sandboxes/{sandbox_id}", State.key_a)
    check("runnerloss: the control plane forgets it (404 or 410)", (404, 410), answer.status)
    compose("up", "-d", service)
    answer = wait_for_pool(State.key_a, idle=2, seconds=40)
    check("runnerloss: the replaced runner joins the pool again", 2, sum(int(pool.get("idle", 0)) for pool in (answer.get("pools") or [])))


def section_brokerrestart():
    answer = create(State.key_a, "e2e-a-restart")
    path, token, sandbox_id = sandbox_path(answer), answer.get("token") or "", answer.get("sandboxId") or ""
    data("POST", f"{path}/restore", token, {"files": [{"path": "keep.txt", "contentBase64": "a2VlcA=="}]})
    answer = data("POST", f"{path}/execs", token, {"command": "sleep 8; cat keep.txt; echo survived", "timeoutSeconds": 60})
    exec_id = answer.get("execId")
    compose("restart", "-t", "2", "broker")
    for _ in range(60):
        if request("GET", "/healthz", timeout=2).status == 200:
            break
        time.sleep(0.3)
    follower = EventFollower(f"{path}/execs/{exec_id}", token)
    status = 0
    for _ in range(20):  # the table is rebuilt within one poll (2 s)
        status = follower.follow(deadline_seconds=40, wait_seconds=10)
        if status == 200:
            break
        time.sleep(0.5)
    check("brokerrestart: an exec started before the restart is followed to its end with the old token", "200|keepsurvived",
          f"{status}|{follower.stdout().replace(chr(10), '')}")
    answer = api("GET", f"/v1/sandboxes/{sandbox_id}", State.key_a)
    check("brokerrestart: the new broker knows the sandbox from the runners' status", "200|e2e-a-restart",
          f"{answer.status}|{answer.get('workspaceKey')}")
    answer = api("DELETE", f"/v1/sandboxes/{sandbox_id}", State.key_a)
    check("brokerrestart: release after the restart", 200, answer.status)


def section_ingress():
    """BROKER_INGRESS_LISTEN: only the ingress port believes X-Forwarded-For / -Proto; on the main port the peer counts."""
    inside, outside = "203.0.113.7", "198.51.100.7"  # documentation ranges; the key allows 203.0.113.0/24

    def me(port, forwarded=None):
        headers = {"X-API-Key": State.key_a_ranged}
        if forwarded:
            headers["X-Forwarded-For"] = forwarded
        answer = request("GET", "/v1/me", headers=headers, port=port)
        return f"{answer.status}|{answer.error}" if answer.status != 200 else f"200|{answer.get('tenant')}"

    check("ingress: main port, key with sourceRanges, no X-Forwarded-For → 403 SOURCE_NOT_ALLOWED",
          "403|SOURCE_NOT_ALLOWED", me(PORT))
    check("ingress: main port, a forged X-Forwarded-For inside the range → 403 (the peer counts)",
          "403|SOURCE_NOT_ALLOWED", me(PORT, inside))
    check("ingress: ingress port, X-Forwarded-For inside the range → 200", "200|tenant-a", me(INGRESS_PORT, inside))
    check("ingress: ingress port, X-Forwarded-For outside the range → 403", "403|SOURCE_NOT_ALLOWED", me(INGRESS_PORT, outside))
    check("ingress: ingress port without X-Forwarded-For → 403 (the peer counts)", "403|SOURCE_NOT_ALLOWED", me(INGRESS_PORT))
    check("ingress: ingress port, an allowed address prepended by the client → 403 (the hop nearest the ingress counts)",
          "403|SOURCE_NOT_ALLOWED", me(INGRESS_PORT, f"{inside}, {outside}"))

    proto = {"X-API-Key": State.key_a, "X-Forwarded-Proto": "https"}
    body = {"workspaceKey": "e2e-ingress"}
    answer = request("POST", "/v1/sandboxes", body, proto)
    sandbox_id, token = answer.get("sandboxId") or "", answer.get("token") or ""
    check("ingress: main port, X-Forwarded-Proto https → url stays http://", "201|http",
          f"{answer.status}|{(answer.get('url') or '').split('://')[0]}")
    answer = request("POST", "/v1/sandboxes", body, proto, port=INGRESS_PORT)
    check("ingress: ingress port, X-Forwarded-Proto https → url https:// (same sandbox, created false)", f"200|False|https|{sandbox_id}",
          f"{answer.status}|{answer.get('created')}|{(answer.get('url') or '').split('://')[0]}|{answer.get('sandboxId')}")
    answer = request("POST", "/v1/sandboxes", body, {"X-API-Key": State.key_a}, port=INGRESS_PORT)
    check("ingress: ingress port without X-Forwarded-Proto → url http://", "200|http",
          f"{answer.status}|{(answer.get('url') or '').split('://')[0]}")
    answer = request("GET", f"/v1/sandboxes/{sandbox_id}/execs", headers={"Authorization": "Bearer " + token}, port=INGRESS_PORT)
    check("ingress: the edge answers on the ingress port too (data token)", 200, answer.status)
    answer = api("DELETE", f"/v1/sandboxes/{sandbox_id}", State.key_a)
    check("ingress: release", 200, answer.status)


def tenant_file_path():
    return os.path.join(SECRETS, "tenants", "tenants.yaml")


def write_tenant_file(text):
    """Swaps the tenant file atomically (rename in its folder, as a ConfigMap volume swaps it)."""
    temporary = os.path.join(SECRETS, "tenants", ".tenants.yaml.new")
    with open(temporary, "w") as handle:
        handle.write(text)
    os.chmod(temporary, 0o644)
    os.replace(temporary, tenant_file_path())


def wait_for_status(call, wanted, seconds):
    """Calls until the answer has the wanted status or the time is up; answers (status, seconds waited)."""
    started = time.time()
    while True:
        status = call().status
        waited = time.time() - started
        if status == wanted or waited >= seconds:
            return status, waited
        time.sleep(0.2)


def metric(service, series):
    """One value of a broker role's /metrics (port 9090, inside the sandbox network); None when absent."""
    for line in probe("GET", f"http://{service}:9090/metrics").body.decode(errors="replace").splitlines():
        parts = line.split()
        if len(parts) == 2 and parts[0] == series:
            return float(parts[1])
    return None


def sighup_reloads(service):
    lines = compose("logs", "--no-color", service, check_exit=False).stdout.splitlines()
    return sum(1 for line in lines if '"tenant file reloaded"' in line and '"SIGHUP"' in line)


def section_reload():
    original = open(tenant_file_path()).read()
    spare_id = State.ids.get("tenant-a-spare", "")
    tenant_b_block = "  - id: tenant-b\n"
    if not check("reload: the tenant file holds the spare key and tenant B (precondition)", "True|True",
                 f"{bool(spare_id) and spare_id in original}|{tenant_b_block in original}"):
        return
    without_spare = "".join(line for line in original.splitlines(keepends=True) if spare_id not in line)
    # tenant B is the last tenant of the rendered file
    without_spare_and_b = without_spare.split(tenant_b_block)[0]
    issuer = State.ids.get("issuer", "sandbox.compose")
    refused = without_spare_and_b.replace(f"issuer: {issuer}\n", "issuer: another.issuer\n")
    errors_series = 'sandbox_broker_tenant_reloads_total{result="error"}'
    interval_wait = RELOAD_INTERVAL_SECONDS * 3 + 2
    sandbox_id = ""
    try:
        answer = create(State.key_a_spare, "e2e-reload")
        path, token, sandbox_id = sandbox_path(answer), answer.get("token") or "", answer.get("sandboxId") or ""
        check("reload: the spare key creates a sandbox (control)", 201, answer.status)
        # the transfer role accepts only a sandbox the api's ledger holds live: a sandbox of tenant B of its own
        claims = token_claims(create(State.key_b, "e2e-reload-b").get("token") or "")
        now = int(time.time())
        transfer_b = mint({**claims, "aud": "sandbox-transfer", "jti": secrets.token_hex(8), "iat": now, "exp": now + 600})
        blob_b = drive_admin("POST", "/_test/blobs", {"hostId": "host-b", "contentBase64": base64.b64encode(b"tenant b").decode()}).json() or {}

        def transfer_read():
            return probe("GET", blob_b.get("plainUrl"), {"X-Transfer-Token": transfer_b, "X-Drive-Token": blob_b.get("token")},
                         proxy="http://transfer:8080")

        check("reload: transfer reads tenant B's blob (control)", 200, transfer_read().status)

        broker_errors = metric("broker", errors_series) or 0.0
        transfer_errors = metric("transfer", errors_series) or 0.0
        write_tenant_file(refused)
        time.sleep(RELOAD_INTERVAL_SECONDS * 2 + 1)
        check("reload: a refused file (another issuer) changes nothing: the spare key still works", 200,
              api("GET", "/v1/me", State.key_a_spare).status)
        check("reload: … and tenant B's transfer still works", 200, transfer_read().status)
        check("reload: broker and transfer report the refused file (tenant_file_invalid 1, one more error reload)",
              "1.0|1.0|True|True",
              f"{metric('broker', 'sandbox_broker_tenant_file_invalid')}|{metric('transfer', 'sandbox_broker_tenant_file_invalid')}|"
              f"{(metric('broker', errors_series) or 0.0) > broker_errors}|{(metric('transfer', errors_series) or 0.0) > transfer_errors}")

        write_tenant_file(without_spare_and_b)
        status, waited = wait_for_status(lambda: api("GET", "/v1/me", State.key_a_spare), 401, interval_wait)
        check("reload: the removed key → 401 within the check interval", 401, status)
        note(f"refused after {waited:.1f} s (interval {RELOAD_INTERVAL_SECONDS:.0f} s)")
        check("reload: the data token the removed key got before still works", 200, data("GET", f"{path}/execs", token).status)
        check("reload: the other keys of the tenant still work", 200, api("GET", "/v1/me", State.key_a).status)
        check("reload: the keys of the removed tenant → 401", 401, api("GET", "/v1/me", State.key_b).status)
        status, waited = wait_for_status(transfer_read, 403, interval_wait)
        check("reload: the transfer role refuses the removed tenant → 403", 403, status)
        # every role checks on its own ticker: the transfer role may take the file up to one interval after the broker
        gauges, started = "", time.time()
        while time.time() - started < interval_wait:
            gauges = f"{metric('broker', 'sandbox_broker_tenant_file_invalid')}|{metric('transfer', 'sandbox_broker_tenant_file_invalid')}"
            if gauges == "0.0|0.0":
                break
            time.sleep(0.5)
        check("reload: tenant_file_invalid back to 0 on broker and transfer", "0.0|0.0", gauges)

        broker_hangups, transfer_hangups = sighup_reloads("broker"), sighup_reloads("transfer")
        write_tenant_file(original)
        compose("kill", "-s", "HUP", "broker")
        compose("kill", "-s", "HUP", "transfer")
        status, waited = wait_for_status(lambda: api("GET", "/v1/me", State.key_a_spare), 200, 3)
        check("reload: after SIGHUP the restored key works again", 200, status)
        note(f"accepted {waited:.1f} s after the signal")
        check("reload: broker and transfer log a reload by SIGHUP", "True|True",
              f"{sighup_reloads('broker') > broker_hangups}|{sighup_reloads('transfer') > transfer_hangups}")
        status, _ = wait_for_status(transfer_read, 200, 3)
        check("reload: tenant B's transfer works again", 200, status)
        check("reload: tenant B's key works again", 200, api("GET", "/v1/me", State.key_b).status)
        check("reload: the processes kept running (no restart)", "running|running",
              "|".join(compose("ps", "--format", "{{.State}}", service, check_exit=False).stdout.strip() for service in ("broker", "transfer")))
    finally:
        if open(tenant_file_path()).read() != original:
            write_tenant_file(original)
            compose("kill", "-s", "HUP", "broker", check_exit=False)
            compose("kill", "-s", "HUP", "transfer", check_exit=False)
        if sandbox_id:
            api("DELETE", f"/v1/sandboxes/{sandbox_id}", State.key_a)
        wait_for_pool(State.key_a, idle=2, seconds=20)


def section_hygiene():
    logs = compose("logs", "--no-color", check_exit=False).stdout
    forbidden = {"API key": [State.key_a, State.key_b, State.key_a_readonly, State.key_a_expired, State.key_a_spare, State.key_a_ranged],
                 "key secret": [key.rsplit("_", 1)[-1] for key in (State.key_a, State.key_b, State.key_a_spare, State.key_a_ranged) if key],
                 "drive credential": [read_secret("drive", "tenant-a"), read_secret("drive", "tenant-b")],
                 "token signature": [token.split(".")[-1] for token in minted_tokens + [State.a1_token, State.b1_token] if token and token.count(".") == 2 and token.split(".")[-1]],
                 "env value": [env_marker]}
    for label, values in forbidden.items():
        leaked = [value for value in values if value and value in logs]
        check(f"hygiene: no {label} in any container log", 0, len(leaked))
    audit = [line for line in logs.splitlines() if "tenant-a" in line and ("route" in line or "path" in line)]
    check("hygiene: the broker writes audit lines with the tenant", True, len(audit) > 0)
    command_hash = sha("echo quick")
    quoted_command = '"echo quick"'
    check("hygiene: audit names the command by its SHA-256, not its text", "True|False",
          f"{command_hash in logs}|{quoted_command in logs}")


def section_rate():
    statuses = []
    retry_after = None
    for _ in range(700):
        answer = api("GET", "/v1/me", State.key_b, timeout=10)
        statuses.append(answer.status)
        if answer.status == 429:
            retry_after = answer.header("Retry-After")
            break
    check("rate: control reads above the limit → 429 RATE_LIMITED with Retry-After", "429|yes",
          f"{statuses[-1] if statuses else 0}|{'yes' if retry_after else 'no'}")
    note(f"429 after {len(statuses)} reads")


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--only", help="comma-separated sections: " + ",".join(SECTIONS))
    args = parser.parse_args()
    if not SECRETS or not COMPOSE_FILE:
        print("source the env file of deploy/compose/up.sh first (or run runner/test/service-e2e.sh)", file=sys.stderr)
        return 2
    State.key_a = read_secret("keys", "tenant-a.key")
    State.key_a_readonly = read_secret("keys", "tenant-a-readonly.key")
    State.key_a_expired = read_secret("keys", "tenant-a-expired.key")
    State.key_a_spare = read_secret("keys", "tenant-a-spare.key")
    State.key_a_ranged = read_secret("keys", "tenant-a-ranged.key")
    State.key_b = read_secret("keys", "tenant-b.key")
    State.ids = json.loads(read_secret("ids.json"))
    selected = args.only.split(",") if args.only else SECTIONS
    # sections after `create` need its sandbox; asking for one of them alone still runs `create` first
    needs_sandbox = {"restore", "attach", "exec", "drive", "transfer", "files", "token", "edge", "tenant", "release"}
    if needs_sandbox & set(selected) and "create" not in selected:
        selected = ["create"] + selected
    for name in SECTIONS:
        if name not in selected:
            continue
        print(f"--- {name}", flush=True)
        try:
            globals()["section_" + name]()
        except Exception as error:  # a broken section is one failure; the next section still runs
            check(f"{name}: section ran without an exception", "no exception", f"{type(error).__name__}: {str(error)[:200]}")
    print()
    print(f"passed {passed}, failed {failed}")
    for label in failures:
        print(f"  failed: {label}")
    return 0 if failed == 0 else 1


if __name__ == "__main__":
    sys.exit(main())

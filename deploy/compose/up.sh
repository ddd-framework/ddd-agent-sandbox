#!/usr/bin/env bash
# Starts the compose test of the sandbox service: builds the images, generates fresh keys into a throwaway folder,
# starts broker, transfer, two runners, the fake drive and the toolbox, and waits for the broker.
#
#   deploy/compose/up.sh            prints the path of an env file; `source` it to talk to the stack
#
# Env (all optional): SBX_IT_PROJECT (compose project, default sbx-it), SBX_IT_SECRETS (folder for keys, default a new
# mktemp folder), SBX_IT_BROKER_PORT / SBX_IT_INGRESS_PORT / SBX_IT_DRIVE_ADMIN_PORT (first free port from 18480 / 18490 /
# 18499 on 127.0.0.1; the ingress port is the broker's second api+edge listener),
# SBX_IT_REBUILD_TOOLKIT=1 (rebuild the runner's toolkit layers), SBX_IT_SKIP_BUILD=1 (use the images as they are).
# Needs Docker with compose v2 and python3. Never prints a key: keys stay in files below SBX_IT_SECRETS (0700).
set -euo pipefail

compose_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
module_dir="$(cd "$compose_dir/../.." && pwd)"
export SBX_IT_PROJECT="${SBX_IT_PROJECT:-sbx-it}"

free_port() {
  python3 -I -c '
import socket, sys
port = int(sys.argv[1])
while True:
    with socket.socket() as probe:
        try:
            probe.bind(("127.0.0.1", port)); print(port); break
        except OSError:
            port += 1
' "$1"
}

if [[ -z "${SBX_IT_SECRETS:-}" ]]; then
  SBX_IT_SECRETS="$(mktemp -d "${TMPDIR:-/tmp}/sbx-it-secrets.XXXXXX")"
fi
export SBX_IT_SECRETS
chmod 0700 "$SBX_IT_SECRETS"
export SBX_IT_BROKER_PORT="${SBX_IT_BROKER_PORT:-$(free_port 18480)}"
export SBX_IT_INGRESS_PORT="${SBX_IT_INGRESS_PORT:-$(free_port 18490)}"
export SBX_IT_DRIVE_ADMIN_PORT="${SBX_IT_DRIVE_ADMIN_PORT:-$(free_port 18499)}"

if [[ -z "${SBX_IT_SKIP_BUILD:-}" ]]; then
  docker build -q -t sbx-it/testkit:local "$compose_dir/testkit" >/dev/null
  if [[ -n "${SBX_IT_REBUILD_TOOLKIT:-}" ]] || ! docker image inspect sbx-it/runner-toolkit:local >/dev/null 2>&1; then
    echo "building the runner toolkit layers (runner/Dockerfile, target python) …"
    docker build -q --target python -t sbx-it/runner-toolkit:local "$module_dir/runner" >/dev/null
  fi
fi

if [[ ! -f "$SBX_IT_SECRETS/ids.json" ]]; then
  docker run --rm -u "$(id -u):$(id -g)" -v "$SBX_IT_SECRETS:/out" --entrypoint /sbxtool sbx-it/testkit:local \
    gen --out /out --issuer sandbox.compose >/dev/null
  # the containers run as other uids (broker 65534, runner root): the files become readable, the folder stays 0700
  chmod -R a+rX "$SBX_IT_SECRETS"/{public,tenants,signing,drive,fakedrive}
fi
# the broker's binding ledger (BROKER_LEDGER=file): written by the broker's uid 65534, kept across its restarts
mkdir -p "$SBX_IT_SECRETS/ledger"
chmod 0777 "$SBX_IT_SECRETS/ledger"
export SBX_IT_KID="$(python3 -I -c 'import json,sys; print(json.load(open(sys.argv[1]))["kid"])' "$SBX_IT_SECRETS/ids.json")"

compose() { docker compose -f "$compose_dir/compose.yaml" "$@"; }
if [[ -z "${SBX_IT_SKIP_BUILD:-}" ]]; then
  compose build -q
fi
compose up -d --force-recreate --remove-orphans >/dev/null

for attempt in $(seq 1 100); do
  if python3 -I -c '
import sys, urllib.request
urllib.request.urlopen("http://127.0.0.1:" + sys.argv[1] + "/healthz", timeout=2).read()
' "$SBX_IT_BROKER_PORT" >/dev/null 2>&1; then
    break
  fi
  if [[ $attempt -eq 100 ]]; then
    echo "broker did not answer /healthz on 127.0.0.1:$SBX_IT_BROKER_PORT" >&2
    compose ps >&2
    compose logs --tail 30 broker >&2
    exit 1
  fi
  sleep 0.3
done

cat > "$SBX_IT_SECRETS/env" <<EOF
export SBX_IT_PROJECT='$SBX_IT_PROJECT'
export SBX_IT_SECRETS='$SBX_IT_SECRETS'
export SBX_IT_KID='$SBX_IT_KID'
export SBX_IT_BROKER_PORT='$SBX_IT_BROKER_PORT'
export SBX_IT_INGRESS_PORT='$SBX_IT_INGRESS_PORT'
export SBX_IT_DRIVE_ADMIN_PORT='$SBX_IT_DRIVE_ADMIN_PORT'
export SBX_IT_COMPOSE_FILE='$compose_dir/compose.yaml'
EOF
echo "$SBX_IT_SECRETS/env"

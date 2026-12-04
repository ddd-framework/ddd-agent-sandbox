#!/usr/bin/env bash
# End-to-end test of the sandbox service in compose (and the negative cases compose can carry):
# starts deploy/compose (fresh keys), runs runner/test/service-e2e.py against it, prints the PASS/FAIL lines and takes
# everything down again.
#
#   runner/test/service-e2e.sh                    full run
#   SBX_IT_KEEP=1 runner/test/service-e2e.sh      leave the stack running afterwards (deploy/compose/down.sh stops it)
#   SBX_IT_REUSE=<env file> runner/test/service-e2e.sh   run against a stack started by deploy/compose/up.sh
#   SBX_IT_ONLY=key,token runner/test/service-e2e.sh     only these sections (see service-e2e.py --help)
#
# Needs Docker (compose v2) and python3 on the host. Uses its own compose project (sbx-it), its own images
# (sbx-it/*:local) and free ports on 127.0.0.1; never touches other containers.
set -euo pipefail

test_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
compose_dir="$(cd "$test_dir/../../deploy/compose" && pwd)"

if [[ -n "${SBX_IT_REUSE:-}" ]]; then
  # shellcheck disable=SC1090
  source "$SBX_IT_REUSE"
else
  env_file="$("$compose_dir/up.sh")"
  # shellcheck disable=SC1090
  source "$env_file"
  cleanup() {
    status=$?
    if [[ $status -ne 0 || -n "${SBX_IT_LOGS:-}" ]]; then
      echo
      echo "--- compose logs (last 40 lines per service)"
      docker compose -f "$SBX_IT_COMPOSE_FILE" logs --no-color --tail 40 2>&1 | cut -c1-400 || true
    fi
    if [[ -z "${SBX_IT_KEEP:-}" ]]; then
      "$compose_dir/down.sh"
    else
      echo "stack kept: source $env_file; stop with deploy/compose/down.sh"
    fi
    exit $status
  }
  trap cleanup EXIT
fi

python3 -I "$test_dir/service-e2e.py" ${SBX_IT_ONLY:+--only "$SBX_IT_ONLY"}

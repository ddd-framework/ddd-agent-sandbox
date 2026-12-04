#!/usr/bin/env bash
# Stops the compose test of the sandbox service and removes its containers, networks and the throwaway key folder.
#
#   deploy/compose/down.sh          (reads SBX_IT_PROJECT and SBX_IT_SECRETS from the environment or the env file)
set -euo pipefail

compose_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
export SBX_IT_PROJECT="${SBX_IT_PROJECT:-sbx-it}"
# compose needs the variables of the file to parse it, even to take it down
export SBX_IT_SECRETS="${SBX_IT_SECRETS:-/nonexistent}" SBX_IT_KID="${SBX_IT_KID:-none}"
docker compose -f "$compose_dir/compose.yaml" down --volumes --remove-orphans --timeout 5 >/dev/null 2>&1 || true
case "$SBX_IT_SECRETS" in
  */sbx-it-secrets.*) rm -rf "$SBX_IT_SECRETS" ;;
esac

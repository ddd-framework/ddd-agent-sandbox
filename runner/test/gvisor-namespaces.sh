#!/usr/bin/env bash
# The runner's tests under gVisor, as the runner runs in its pod: root inside the gVisor sandbox with only SETUID,
# SETGID and KILL and no_new_privs (allowPrivilegeEscalation: false). The session-namespace tests (sandbox_test.go:
# W-S1, W-S4, W-S6, W-S7, W-S8, W-S9) must run here, not skip (RUNNER_TEST_REQUIRE_NAMESPACES=1). Docker's default seccomp refuses user namespaces, so the image build skips
# them; gVisor implements them itself.
#
#   [GVISOR_RELEASE=20261102.0] runner/test/gvisor-namespaces.sh [go test arguments…]
#                                                    (default: -run 'Sandbox|WS|Release|Wipe|Loopback|StartUp' -count=1)
#
# Needs Docker (a privileged helper container runs runsc; nothing else on the host is touched) and network access to
# download the pinned gVisor release once (checked against its sha512 below). Container and volume names carry the
# project prefix sbx-gvisor-test.
set -euo pipefail

# GVISOR_RELEASE picks the runsc release (default: the latest tested one). Every release here is pinned by its sha512;
# the oldest one is the minimum the runner supports (runner/README.md "Session namespaces" › "gVisor releases").
release="${GVISOR_RELEASE:-20261207.3}"
here="$(cd "$(dirname "$0")/.." && pwd)"
arch="$(docker info --format '{{.Architecture}}')"
case "$arch" in
  aarch64|arm64) arch=aarch64; goarch=arm64 ;;
  x86_64|amd64) arch=x86_64; goarch=amd64 ;;
  *) echo "unsupported architecture $arch" >&2; exit 2 ;;
esac
case "$release/$arch" in
  20261207.3/aarch64) sum=9738ef24936cf0f6665a171fa7504ef16b2640fcefd85506a476acc4c91955f479b29215bbc199800c63b36f4141d01eca30291b349b8b61ab7642d78bbda81f ;;
  20261207.3/x86_64) sum=6cad8708a0adcbf4e197749c8e32247f0ece8f9c9871182a96a09f32688aded71b5511fae22e7091d99153d478de6037518b4fffac47f4bd28fa35388914f6b9 ;;
  20261102.0/aarch64) sum=574b5775b4417618f63c8506e6bb237e370df85722832a5d0c3831382155e55e59d4cfa993a1e9bbe1b1cf04346ffd48b20aaa879c6ed9a52c680f762fd19980 ;;
  20261102.0/x86_64) sum=2e6671bb2d033b871c5811ab57e16ac570988b0e0054c525f911cfaf191bab3ca4efb08e0a98daa4b9e7d248f9e5776ef2ef2f8a6b82d829646a42924c98bb05 ;;
  *) echo "no pinned sha512 for gVisor release $release ($arch)" >&2; exit 2 ;;
esac
work="$(mktemp -d)"
name="sbx-gvisor-test-$$"
cleanup() { docker rm -f "$name" >/dev/null 2>&1 || true; rm -rf "$work"; }
trap cleanup EXIT

mkdir -p "$work/gvisor" "$work/bin"
curl -fsSL -o "$work/gvisor.tar.bz2" "https://storage.googleapis.com/gvisor/releases/release/$release/$arch/gvisor.tar.bz2"
echo "$sum  $work/gvisor.tar.bz2" | (cd "$work" && sha512sum -c - >/dev/null 2>&1 || shasum -a 512 -c - >/dev/null)
tar -xjf "$work/gvisor.tar.bz2" -C "$work/gvisor"

args=("$@")
[[ ${#args[@]} -gt 0 ]] || args=(-run 'Sandbox|WS|Release|Wipe|Loopback|StartUp' -count=1)
docker run --rm --name "$name-build" -v "$here":/src:ro -v "$work/bin":/out -w /src -e GOFLAGS=-buildvcs=false \
  -e CGO_ENABLED=0 -e GOARCH="$goarch" golang:1.27.4-trixie go test -c -o /out/runner.test . >/dev/null

docker run --rm --privileged --name "$name" -v "$work/gvisor":/opt/gvisor:ro -v "$work/bin":/opt/test:ro \
  debian:trixie-slim /opt/gvisor/runsc --network=none --ignore-cgroups do \
  /usr/bin/env RUNNER_TEST_REQUIRE_NAMESPACES=1 \
  /usr/bin/setpriv --bounding-set=-all,+setuid,+setgid,+kill --inh-caps=-all --no-new-privs -- \
  /opt/test/runner.test -test.v "${args[@]/#-/-test.}" 2>&1 | grep -E '^(=== RUN|--- |PASS|FAIL|ok|panic)|_test.go'

#!/usr/bin/env bash
# Build the trusted images the replay engine needs (roadmap S01, R01):
#   tm-warden   C++ supervisor (tested: ASan/UBSan + release)
#   tm-runtime  busybox + warden: base of every sandboxed app image
#   tm-runner   trusted HTTP runner + SDK telemetry capture
#
#   bash scripts/build_images.sh
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
NATIVE="$ROOT"
if command -v cygpath >/dev/null 2>&1; then NATIVE="$(cygpath -m "$ROOT")"; fi

ARCH="$(docker version --format '{{.Server.Arch}}')"

echo "==> tm-warden"
docker build -q -t tm-warden "$NATIVE/warden" >/dev/null
echo "==> tm-runtime"
docker build -q -t tm-runtime "$NATIVE/infrastructure/docker/runtime" >/dev/null
echo "==> tm-runner (linux/$ARCH)"
CTX="$ROOT/var/build/runner"
mkdir -p "$CTX"
( cd "$ROOT/backend" && CGO_ENABLED=0 GOOS=linux GOARCH="$ARCH" go build -trimpath -o "$CTX/runner" ./cmd/runner )
cp "$ROOT/infrastructure/docker/runner/Dockerfile" "$CTX/Dockerfile"
CTX_NATIVE="$CTX"
if command -v cygpath >/dev/null 2>&1; then CTX_NATIVE="$(cygpath -m "$CTX")"; fi
docker build -q -t tm-runner "$CTX_NATIVE" >/dev/null
echo "OK: $(docker image ls --format '{{.Repository}}:{{.Tag}}' | grep -E '^tm-(warden|runtime|runner):' | tr '\n' ' ')"

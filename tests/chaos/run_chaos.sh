#!/usr/bin/env bash
# Warden chaos suite C1–C6 under the real sandbox flags (roadmap X02 → gate G1, design doc §32.10).
#
#   bash tests/chaos/run_chaos.sh
#
# Each case runs warden as PID 1 in a container with the S02 isolation flags, then checks BOTH
# warden's usage.json (display-only) and the host's view via `docker inspect` (trusted, §33.7).
set -uo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
OUT="$ROOT/var/chaos"
NET="tm-chaos-net"
IMG="tm-chaos"
export MSYS_NO_PATHCONV=1   # Git Bash on Windows: don't rewrite /out, /tmp paths

# Paths handed to docker.exe must be native on Windows (MSYS_NO_PATHCONV disables conversion).
NATIVE_ROOT="$ROOT"
if command -v cygpath >/dev/null 2>&1; then NATIVE_ROOT="$(cygpath -m "$ROOT")"; fi

mkdir -p "$OUT" && rm -f "$OUT"/*.json
docker build -q -t tm-warden "$NATIVE_ROOT/warden" >/dev/null || { echo "FAIL: warden build"; exit 1; }
docker build -q -t "$IMG" "$NATIVE_ROOT/tests/chaos" >/dev/null || { echo "FAIL: chaos image build"; exit 1; }
docker network inspect "$NET" >/dev/null 2>&1 || docker network create --internal "$NET" >/dev/null

OUT_MOUNT="$OUT"
if command -v cygpath >/dev/null 2>&1; then OUT_MOUNT="$(cygpath -m "$OUT")"; fi

SANDBOX_FLAGS=(
  --network "$NET"
  --memory 128m --memory-swap 128m --cpus 1 --pids-limit 64
  --read-only --tmpfs /tmp:rw,size=16m
  --cap-drop ALL --security-opt no-new-privileges
  --user 65534:65534
  --log-opt max-size=1m
  -v "$OUT_MOUNT:/out"
)

pass=0; fail=0
ok()  { echo "PASS $1"; pass=$((pass+1)); }
bad() { echo "FAIL $1: $2"; fail=$((fail+1)); }
field() { grep -oE "\"$2\": [^,}]*" "$OUT/$1.json" 2>/dev/null | head -1 | sed -E 's/^"[^"]+": //; s/"//g'; }

# run NAME [docker flags...] -- WARDEN ARGS...   (container kept until inspected)
run() {
  local name="$1"; shift
  local extra=()
  while [[ $# -gt 0 && "$1" != "--" ]]; do extra+=("$1"); shift; done
  shift
  docker rm -f "chaos-$name" >/dev/null 2>&1
  docker run --name "chaos-$name" "${SANDBOX_FLAGS[@]}" "${extra[@]}" "$IMG" --out "/out/$name.json" "$@" >"$OUT/$name.log" 2>&1
}
inspect() { docker inspect -f "$2" "chaos-$1"; }
cleanup() { docker rm -f "chaos-$1" >/dev/null 2>&1; }

# C1: infinite loop is killed at the timeout.
run c1 -- --timeout 2s --grace 1s -- sh -c 'while :; do :; done'
code=$(inspect c1 '{{.State.ExitCode}}')
[[ "$code" == 124 && "$(field c1 exit_reason)" == timeout ]] && ok "C1 infinite loop -> timeout (exit 124)" || bad C1 "exit=$code reason=$(field c1 exit_reason)"
cleanup c1

# C2: memory bomb is OOM-killed by the cgroup limit; peak memory is reported.
run c2 -- --timeout 30s -- sh -c 'dd if=/dev/zero of=/dev/null bs=400M count=1'
peak=$(field c2 cgroup_memory_peak_bytes); sig=$(field c2 signal); reason=$(field c2 exit_reason)
host_oom=$(inspect c2 '{{.State.OOMKilled}}')
if [[ "$reason" == signaled && "$sig" == 9 && "$peak" =~ ^[0-9]+$ && "$peak" -ge 100000000 && "$peak" -le 140000000 ]]; then
  ok "C2 memory bomb -> SIGKILL by cgroup OOM, memory.peak=$peak (host OOMKilled flag=$host_oom)"
else
  bad C2 "reason=$reason signal=$sig memory.peak=$peak host_oom=$host_oom"
fi
cleanup c2

# C3: fork bomb is contained by --pids-limit and cleaned up at the timeout.
# The bomb keeps forking long-lived children (sleep 60), so it must press against the limit:
# pass only if the peak reaches the limit AND the container ends long before those children
# would (warden killed the whole group). When fork fails at the limit, sh may exit on its own
# (exit 2) before the timeout, or be killed at the timeout (124); both are correct containment.
start=$(date +%s)
run c3 -- --timeout 4s --grace 1s -- sh -c 'while :; do sleep 60 & done'
elapsed=$(( $(date +%s) - start ))
pids=$(field c3 cgroup_pids_peak)
code=$(inspect c3 '{{.State.ExitCode}}')
if [[ "$pids" =~ ^[0-9]+$ && "$pids" -ge 60 && "$pids" -le 64 && "$code" != 0 && "$elapsed" -le 15 ]]; then
  ok "C3 fork bomb -> hit the limit (pids.peak=$pids of 64); group killed, container gone after ${elapsed}s (exit $code)"
else
  bad C3 "pids.peak=$pids elapsed=${elapsed}s exit=$(inspect c3 '{{.State.ExitCode}}')"
fi
cleanup c3

# C4: no route to the internet from the --internal network.
run c4 -- --timeout 20s -- sh -c 'wget -q -T 5 -O /dev/null http://1.1.1.1/ && echo REACHED_IP; wget -q -T 5 -O /dev/null http://example.com/ && echo REACHED_DNS; exit 0'
if ! grep -q REACHED "$OUT/c4.log" && [[ "$(inspect c4 '{{.State.ExitCode}}')" == 0 ]]; then
  ok "C4 internet call -> no route (IP and DNS both failed)"
else
  bad C4 "$(grep REACHED "$OUT/c4.log")"
fi
cleanup c4

# C5: orphan reaped by warden as real PID 1.
run c5 -- --timeout 10s -- sh -c '(sleep 0.2 &); sleep 1; exit 0'
orph=$(field c5 reaped_orphans)
[[ "$(inspect c5 '{{.State.ExitCode}}')" == 0 && "$orph" =~ ^[0-9]+$ && "$orph" -ge 1 ]] && ok "C5 orphan -> reaped by PID 1 warden (reaped_orphans=$orph)" || bad C5 "exit=$(inspect c5 '{{.State.ExitCode}}') reaped=$orph"
cleanup c5

# C6: `docker stop` sends SIGTERM to PID 1; warden forwards it; the app exits cleanly.
docker rm -f chaos-c6 >/dev/null 2>&1
docker run -d --name chaos-c6 "${SANDBOX_FLAGS[@]}" "$IMG" --out /out/c6.json --timeout 60s -- \
  sh -c 'trap "exit 0" TERM; while :; do sleep 0.1; done' >/dev/null
sleep 2
docker stop -t 10 chaos-c6 >/dev/null
code=$(inspect c6 '{{.State.ExitCode}}')
if [[ "$code" == 0 ]] && grep -q '"forwarded_signals": \["SIGTERM"\]' "$OUT/c6.json"; then
  ok "C6 SIGTERM from docker stop -> forwarded, clean exit 0"
else
  bad C6 "exit=$code usage=$(tr -d '\n' < "$OUT/c6.json" 2>/dev/null | head -c 200)"
fi
cleanup c6

echo
echo "$pass passed, $fail failed (usage files in var/chaos/)"
[[ $fail -eq 0 ]]

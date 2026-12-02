#!/usr/bin/env bash
# L08 / F08 check (design §34.9: "The API container cannot reach the Docker socket").
# Run after: docker compose up -d docker-proxy api worker frontend
set -uo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
pass=0; fail=0
ok()  { echo "PASS  $1"; pass=$((pass+1)); }
bad() { echo "FAIL  $1"; fail=$((fail+1)); }
x()   { MSYS_NO_PATHCONV=1 docker compose exec -T "$@"; }

# 1. Everything answers (the API imports commit history at start; give it a moment).
for _ in $(seq 1 30); do curl -s -o /dev/null http://127.0.0.1:18080/api/v1/healthz && break; sleep 1; done
[ "$(curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:18080/api/v1/healthz)" = 200 ] && ok "api /healthz 200" || bad "api /healthz"
for _ in $(seq 1 30); do [ "$(curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:15173/)" = 200 ] && break; sleep 1; done
[ "$(curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:15173/)" = 200 ] && ok "frontend 200" || bad "frontend"
[ "$(curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:15173/api/v1/healthz)" = 200 ] && ok "frontend proxies /api to the api container" || bad "frontend /api proxy"
docker compose logs worker 2>/dev/null | grep -q '"worker started"' && ok "worker started" || bad "worker started"

# 2. The API has no Docker access of any kind.
x api sh -c 'test ! -e /var/run/docker.sock' && ok "api: no docker socket" || bad "api has a docker socket"
x api sh -c '! command -v docker >/dev/null' && ok "api: no docker CLI" || bad "api has a docker CLI"
x api sh -c '! getent hosts docker-proxy >/dev/null' && ok "api: cannot resolve docker-proxy (not on docker-control)" || bad "api can reach docker-proxy"

# 3. The worker reaches Docker only through the proxy, and only what the sandbox needs.
x worker sh -c 'test ! -e /var/run/docker.sock' && ok "worker: no docker socket" || bad "worker has the socket"
v=$(x worker docker version --format '{{.Server.Version}}' 2>/dev/null) && [ -n "$v" ] && ok "worker -> proxy -> daemon (server $v)" || bad "worker cannot reach the daemon"
out=$(x worker docker volume ls 2>&1); [[ "$out" == *"not allowed"* ]] && ok "proxy refuses volumes" || bad "volumes: $out"
out=$(x worker docker run --rm --privileged --read-only --cap-drop ALL --security-opt no-new-privileges --memory 64m --memory-swap 64m --pids-limit 16 --user 65534 --label tm.run=x --label tm.gen=1 tm-runtime true 2>&1)
[[ "$out" == *"privileged"* ]] && ok "proxy refuses a privileged container" || bad "privileged: $out"
out=$(x worker docker run --rm -v /:/host --read-only --cap-drop ALL --security-opt no-new-privileges --memory 64m --memory-swap 64m --pids-limit 16 --user 65534 --label tm.run=x --label tm.gen=1 tm-runtime true 2>&1)
[[ "$out" == *"host mounts"* ]] && ok "proxy refuses a host mount" || bad "host mount: $out"
out=$(x worker docker run --rm tm-runtime true 2>&1)
[[ "$out" == *"container refused"* ]] && ok "proxy refuses an unhardened container" || bad "unhardened: $out"
# Detached, like the engine (an attached run needs /attach, which the proxy does not allow).
out=$(x worker docker run -d --name tm-proxy-probe --read-only --cap-drop ALL --security-opt no-new-privileges --memory 64m --memory-swap 64m --pids-limit 16 --user 65534 --network none --label tm.run=probe --label tm.gen=1 --entrypoint /bin/true tm-runtime 2>&1) \
  && ok "proxy allows a hardened container" || bad "hardened container refused: $out"
x worker docker rm -f tm-proxy-probe >/dev/null 2>&1
out=$(x worker docker run --rm --name tm-proxy-attach-probe --read-only --cap-drop ALL --security-opt no-new-privileges --memory 64m --memory-swap 64m --pids-limit 16 --user 65534 --network none --label tm.run=probe --label tm.gen=1 tm-runtime true 2>&1)
[[ "$out" == *"403"* ]] && ok "proxy refuses attach (not used by the engine)" || bad "attach: $out"
# The refused attach leaves the created container behind (--rm never runs); remove it (ERR-064).
x worker docker rm -f tm-proxy-attach-probe >/dev/null 2>&1
left=$(docker ps -aq --filter name=tm-proxy-attach-probe | wc -l)
[ "$left" -eq 0 ] && ok "the attach probe leaves no container" || bad "attach probe left $left container(s)"

echo "----- $pass passed, $fail failed"
[ "$fail" -eq 0 ]

#!/usr/bin/env bash
# End to end: a box that can only reach nginx opens a support session, support
# claims it and gets a shell through the relay, and the tunnel goes away when
# the session ends. Uses throwaway containers and networks only.
set -euo pipefail
cd "$(dirname "$0")/.."
id="relaytest$$"
tok="relay-token-$(head -c12 /dev/urandom | base32 | tr -d =)"
adm="admin-password-for-test"
fail() { echo "FAIL: $*" >&2; exit 1; }
cleanup() {
  docker rm -fv "$id-boxtunnel" "$id-box" "$id-nginx" "$id-recv" "$id-relay" >/dev/null 2>&1 || true
  for n in lan core support; do docker network rm "$id-$n" >/dev/null 2>&1 || true; done
  docker image rm "$id-recv" "$id-relayimg" "$id-helper" >/dev/null 2>&1 || true
  rm -rf "$tmp"
}
tmp=$(mktemp -d); trap cleanup EXIT
for n in lan core support; do docker network create "$id-$n" >/dev/null; done

docker build -q -t "$id-recv" . >/dev/null
docker build -q -f Dockerfile.relay -t "$id-relayimg" . >/dev/null

docker run -d --name "$id-recv" --network "$id-core" --network-alias recv \
  -e ADMIN_PASSWORD="$adm" -e RELAY_TOKEN="$tok" -e TEST_NO_RATE_LIMIT=1 "$id-recv" >/dev/null
docker run -d --name "$id-relay" --network "$id-core" --network-alias relay -e RECEIVER_URL=http://recv:8095 -e RELAY_TOKEN="$tok" "$id-relayimg" >/dev/null
docker network connect --alias relay "$id-support" "$id-relay"

cat >"$tmp/nginx.conf" <<'NG'
events {}
http {
  server {
    listen 80;
    resolver 127.0.0.11 valid=5s;
    location ~ "^/tunnel/2(?<rest>\d{4})$" {
      proxy_pass http://relay:3$rest;
      proxy_http_version 1.1;
      proxy_set_header Upgrade $http_upgrade;
      proxy_set_header Connection "upgrade";
      proxy_read_timeout 3600s;
    }
    location / { proxy_pass http://recv:8095; }
  }
}
NG
docker run -d --name "$id-nginx" --network "$id-core" -v "$tmp/nginx.conf:/etc/nginx/nginx.conf:ro" nginx:alpine >/dev/null
docker network connect --alias nginx "$id-lan" "$id-nginx"

curl_in() { docker run --rm --network "$1" curlimages/curl -s "${@:2}"; }
H='X-Requested-With: support'
for i in $(seq 40); do curl_in "$id-core" -f -o /dev/null http://recv:8095/ && break; sleep 0.5; done

cookie=$(docker run --rm --network "$id-core" curlimages/curl -si -H "$H" -d "{\"password\":\"$adm\"}" http://recv:8095/admin/api/login | sed -n 's/^[Ss]et-[Cc]ookie: \(support_session=[^;]*\).*/\1/p')
[[ -n "$cookie" ]] || fail "could not sign in"

key=$(curl_in "$id-core" -H "$H" -H "Cookie: $cookie" -d '{"customer":"Relay test"}' http://recv:8095/admin/api/licences | sed 's/.*"key":"\([^"]*\)".*/\1/')
[[ "$key" == ITB-* ]] || fail "no licence key"
install=aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee

# --- the box (only on the LAN, reaching the receiver and relay through nginx) ---
opened=$(curl_in "$id-lan" -X POST -H "Authorization: Bearer $key" -H "X-Install-Id: $install" http://nginx/api/access/open)
field() { echo "$opened" | sed "s/.*\"$1\":\"\\?\\([^\",}]*\\)\"\\?.*/\\1/"; }
code=$(field code); user=$(field user); secret=$(field secret); port=$(field port)
pub=$(echo "$opened" | sed 's/.*"public_key":"\([^"]*\)".*/\1/')
[[ -n "$code" && -n "$port" ]] || fail "open failed: $opened"

# The helper the platform starts (support-access/), exactly as the platform would.
docker build -q -t "$id-helper" ../support-access >/dev/null
exp=$(( $(date +%s) + 7200 ))
docker run -d --name "$id-box" --network "$id-lan" \
  -e TUNNEL_URL="http://nginx:80/tunnel/$port" -e TUNNEL_AUTH="$user:$secret" -e TUNNEL_PORT="$port" \
  -e PUBLIC_KEY="$pub" -e EXPIRES_AT="$exp" "$id-helper" >/dev/null

# --- support: claim the code, then ssh through the relay ---
conn=$(curl_in "$id-core" -H "$H" -H "Cookie: $cookie" -d "{\"code\":\"$code\"}" http://recv:8095/admin/api/access/claim)
echo "$conn" | grep -q 'PRIVATE KEY' || fail "claim: $conn"
echo "$conn" | sed 's/.*"private_key":"\([^"]*\)".*/\1/' | sed 's/\\n/\n/g' >"$tmp/key"; chmod 644 "$tmp/key"
sshbox() { docker run --rm --network "$id-support" -v "$tmp/key:/k:ro" alpine sh -c "apk add -q openssh-client >/dev/null; cp /k /tmp/k; chmod 600 /tmp/k; ssh -i /tmp/k -p $port -o StrictHostKeyChecking=no -o ConnectTimeout=6 -o LogLevel=ERROR root@relay 'echo hello from \$(hostname)'" 2>&1; }
ok=
for i in $(seq 20); do out=$(sshbox || true); [[ "$out" == hello* ]] && { ok=1; break; }; sleep 1; done
[[ -n "$ok" ]] || fail "support could not reach the box through the relay: $out"
echo "ok: support reached the box through the relay"

# the box itself must not be reachable from the support side
docker run --rm --network "$id-support" alpine sh -c "nc -z -w2 $id-box 22" 2>/dev/null && fail "box reachable directly" || echo "ok: box not reachable directly"
# a wrong secret is refused
bad=$(timeout 8 docker run --rm --network "$id-lan" jpillora/chisel:1.12.0 client --auth "$user:wrong" "http://nginx:80/tunnel/$port" "R:0.0.0.0:$port:127.0.0.1:22" 2>&1 || true)
echo "$bad" | grep -q "unable to authenticate" || fail "a wrong secret was not refused: $bad"
echo "ok: wrong secret refused"

# --- the box ends the session: the tunnel must go away ---
curl_in "$id-lan" -X POST -H "Authorization: Bearer $key" -H "X-Install-Id: $install" http://nginx/api/access/close | grep -q '"ok":true' || fail "close"
gone=
for i in $(seq 20); do out=$(sshbox || true); [[ "$out" == hello* ]] || { gone=1; break; }; sleep 1; done
[[ -n "$gone" ]] || fail "the tunnel stayed up after the session ended"
echo "ok: tunnel closed after the session ended"

# --- the helper ends itself at the session's expiry, with no help from anyone ---
docker rm -f "$id-box" >/dev/null
docker run -d --name "$id-box" --network "$id-lan" \
  -e TUNNEL_URL="http://nginx:80/tunnel/$port" -e TUNNEL_AUTH="x:y" -e TUNNEL_PORT="$port" \
  -e PUBLIC_KEY="$pub" -e EXPIRES_AT="$(( $(date +%s) + 6 ))" "$id-helper" >/dev/null
for i in $(seq 20); do [[ "$(docker inspect -f '{{.State.Running}}' "$id-box")" == false ]] && break; sleep 1; done
[[ "$(docker inspect -f '{{.State.Running}}' "$id-box")" == false ]] || fail "the helper kept running past its expiry"
echo "ok: helper stopped itself at expiry"
echo "PASS: support access through the relay"

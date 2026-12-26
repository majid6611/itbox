#!/usr/bin/env bash
# Checks scripts/widen-network.sh on a throwaway copy of the platform's network
# layout: a platform project that owns the network, and modules from other
# projects attached to it. Needs Docker; touches nothing of a real install.
set -euo pipefail

SCRIPTS="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
W=$(mktemp -d)
NET=itbox-nettest-edge
OLD=10.201.41.16/28
WIDE=10.201.41.128/25
mkdir -p "$W/platform" "$W/module"

cleanup() {
  docker rm -f $(docker ps -aq --filter name=itbox-nettest) >/dev/null 2>&1 || true
  docker network rm "$NET" itbox-nettest_default itbox-nettest-mod_own >/dev/null 2>&1 || true
  docker volume rm itbox-nettest-mod_data >/dev/null 2>&1 || true
  rm -rf "$W"
}
trap cleanup EXIT
fail() { echo "FAIL: $*"; exit 1; }

cat > "$W/platform/docker-compose.yaml" <<EOF
name: itbox-nettest
networks:
  default: { ipam: { config: [ { subnet: 10.201.42.0/24 } ] } }
  edge:
    name: $NET
    ipam:
      config:
        - subnet: 10.201.41.0/24
          ip_range: \${EDGE_IP_RANGE:-$OLD}
services:
  nginx:
    image: nginx:1.27-alpine
    networks: { default: {}, edge: { ipv4_address: 10.201.41.2 } }
  db:
    image: nginx:1.27-alpine
    networks: { default: {}, edge: {} }
EOF
# "mod" is a module with two services, one of them off the platform's network.
cat > "$W/module/docker-compose.yaml" <<YAML
name: itbox-nettest-mod
networks: { edge: { name: $NET, external: true }, own: { ipam: { config: [ { subnet: 10.201.43.0/24 } ] } } }
volumes: { data: {} }
services:
  web: { image: "nginx:1.27-alpine", restart: unless-stopped, networks: [edge], volumes: ["data:/data"] }
  side: { image: "nginx:1.27-alpine", restart: unless-stopped, networks: [own] }
YAML
# "old" refers to the network by its ID, as containers on real installs do:
# such a container cannot start once the network has been rebuilt.
start_old() {
  docker run -d --name itbox-nettest-old-1 --label com.docker.compose.project=itbox-nettest-old \
    --network "$(docker network inspect -f '{{.Id}}' "$NET")" nginx:1.27-alpine >/dev/null
}

up() { (cd "$W/$1" && docker compose up -d >/dev/null 2>&1) || fail "compose up in $1"; }
widen() { ITBOX_DIR="$W/platform" EDGE_NETWORK="$NET" WIDE_RANGE="$WIDE" "$SCRIPTS/widen-network.sh"; }
range() { docker network inspect "$NET" --format '{{range .IPAM.Config}}{{.IPRange}}{{end}}'; }
running() { [ "$(docker inspect -f '{{.State.Running}}' "$1" 2>/dev/null)" = true ]; }
started_at() { docker inspect -f '{{.State.StartedAt}}' "$1"; }
reaches() { docker exec itbox-nettest-nginx-1 getent hosts "$1" >/dev/null; }
gone() { [ -z "$(docker ps -aq --filter "label=com.docker.compose.project=$1")" ]; }

# Stands in for the platform, which rebuilds a module only when it has no
# containers left.
recover() {
  for _ in $(seq 1 120); do
    if [ "$(range 2>/dev/null)" = "$WIDE" ] && running itbox-nettest-nginx-1; then
      if gone itbox-nettest-mod; then (cd "$W/module" && docker compose up -d >/dev/null 2>&1) || true; fi
      if gone itbox-nettest-old; then start_old >/dev/null 2>&1 || true; fi
    fi
    sleep 1
  done
}

up platform; up module; start_old
docker exec itbox-nettest-mod-web-1 sh -c 'echo kept > /data/file'

recover & RECOVER=$!
widen || { kill $RECOVER; fail "script exited with an error"; }
kill $RECOVER 2>/dev/null || true
[ "$(range)" = "$WIDE" ] || fail "range is $(range), want $WIDE"
running itbox-nettest-nginx-1 && running itbox-nettest-db-1 || fail "platform is not running"
for c in mod-web-1 mod-side-1 old-1; do running "itbox-nettest-$c" || fail "$c did not come back"; done
reaches web || fail "the platform cannot reach the module"
[ "$(docker exec itbox-nettest-mod-web-1 cat /data/file)" = kept ] || fail "module data was lost"
echo "ok: modules come back on the wider network"
# The platform's own containers keep their fixed address and service names.
ip=$(docker inspect -f "{{(index .NetworkSettings.Networks \"$NET\").IPAddress}}" itbox-nettest-nginx-1)
[ "$ip" = 10.201.41.2 ] || fail "nginx lost its fixed address (now $ip)"
docker exec itbox-nettest-mod-web-1 getent hosts db >/dev/null || fail "modules can no longer find the database by name"
echo "ok: platform addresses and names are unchanged"

# Far more containers than the old range could hold.
for i in $(seq 1 20); do
  docker run -d --name "itbox-nettest-extra-$i" --network "$NET" nginx:1.27-alpine >/dev/null || fail "no address for container $i"
done
echo "ok: room for more containers"

before=$(started_at itbox-nettest-mod-web-1)
widen || fail "second run exited with an error"
up platform
[ "$(started_at itbox-nettest-mod-web-1)" = "$before" ] || fail "second run restarted a module"
[ "$(range)" = "$WIDE" ] || fail "a plain compose up changed the range back"
echo "ok: running it again, or a plain compose up, changes nothing"

# An install that has not run the script must not be touched by an upgrade.
cleanup; mkdir -p "$W/platform" "$W/module"
grep -q '\${EDGE_IP_RANGE:-10.201.28.16/28}' "$SCRIPTS/../docker-compose.yaml" \
  || fail "docker-compose.yaml must keep the old range unless EDGE_IP_RANGE is set"
grep -q 'scripts/widen-network.sh' "$SCRIPTS/../install.sh" || fail "install.sh does not run the script"
echo "PASS"

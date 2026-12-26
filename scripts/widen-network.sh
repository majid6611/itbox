#!/usr/bin/env bash
# Gives the platform's internal network room for every module. Its first
# layout handed out only 16 addresses: with about 13 modules installed none
# were left, so backups lost the database and further installs failed.
#
# install.sh runs this. On an install that already has the small network, the
# platform is down for about a minute while the network is rebuilt; no data is
# touched. Safe to run again, including after an interrupted run.
set -euo pipefail

cd "${ITBOX_DIR:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}"
NET="${EDGE_NETWORK:-it-platform-edge}"
# The upper half of the subnet: nginx, backend and the internal gateway keep
# their fixed addresses at .2 to .4.
WIDE="${WIDE_RANGE:-10.201.28.128/25}"
# Containers removed and not yet seen running again, as "project name".
STATE=.widen-network.state
PROJECT_LABEL=com.docker.compose.project

range() { docker network inspect "$NET" --format '{{range .IPAM.Config}}{{.IPRange}}{{end}}' 2>/dev/null || true; }
current=$(range)

if [ -n "$current" ] && [ "$current" != "$WIDE" ] && grep -q '^RECONCILE_MODULES=off' .env 2>/dev/null; then
  echo "RECONCILE_MODULES=off is set, so the platform would not rebuild the modules."
  echo "Remove that line from .env first."
  exit 1
fi

touch .env
chmod 600 .env
if grep -q '^EDGE_IP_RANGE=' .env; then
  sed -i "s|^EDGE_IP_RANGE=.*|EDGE_IP_RANGE=$WIDE|" .env
else
  # A last line without a newline would swallow the new one.
  if [ -s .env ] && [ -n "$(tail -c1 .env)" ]; then echo >> .env; fi
  echo "EDGE_IP_RANGE=$WIDE" >> .env
fi

# No network yet (a new install), or already wide with nothing left to wait for.
if [ ! -s "$STATE" ] && { [ -z "$current" ] || [ "$current" = "$WIDE" ]; }; then
  exit 0
fi

echo "Widening the internal network. The platform and its modules are down for a few minutes..."

if [ "$current" != "$WIDE" ]; then
  # Otherwise the backend may rebuild a module while its network is being swapped.
  docker compose stop backend >/dev/null 2>&1 || true

  # A container can be tied to the old network's ID and then never start on the
  # new one, so module containers are removed, not moved. Their data is in
  # volumes, which stay. The platform rebuilds every module that should be
  # running, but only one with no containers left: take whole modules.
  platform=" $(docker compose ps -aq --no-trunc | tr '\n' ' ') "
  projects=$(for id in $(docker ps -aq --no-trunc --filter "network=$NET"); do
    case "$platform" in *" $id "*) continue ;; esac
    docker inspect -f "{{index .Config.Labels \"$PROJECT_LABEL\"}}" "$id"
  done | sort -u)
  for project in $projects; do
    # One-off setup containers have finished and are not waited for.
    docker ps --filter "label=$PROJECT_LABEL=$project" --format "$project {{.Names}}" >> "$STATE"
    docker rm -f $(docker ps -aq --filter "label=$PROJECT_LABEL=$project") >/dev/null
  done

  # Remove the platform's containers too. Rebuilding the network underneath
  # them, Compose reconnects them without fixed addresses or service names.
  docker compose down >/dev/null 2>&1
fi

docker compose up -d

# The backend rebuilds the modules one at a time as it starts.
missing=""
for _ in $(seq 1 "${WAIT_SECONDS:-900}"); do
  missing=""
  if [ -s "$STATE" ]; then
    while read -r _ name; do
      [ "$(docker inspect -f '{{.State.Running}}' "$name" 2>/dev/null)" = true ] || missing="$missing $name"
    done < "$STATE"
  fi
  [ -z "$missing" ] && break
  sleep 1
done

if [ -n "$missing" ]; then
  echo "Still not running:$missing"
  echo "Check the Module Store: disable and enable any module that stays stopped."
  exit 1
fi
rm -f "$STATE"
echo "Done."

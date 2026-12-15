#!/usr/bin/env bash
# Run the Go lifecycle manager on the Docker host against a fresh database.
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
id="itbox-stateful-$(basename "$tmp" | tr '[:upper:]' '[:lower:]' | tr -d .)"
pg=
cleanup() {
  if [[ -n "$pg" ]]; then docker rm -fv "$pg" >/dev/null || true; fi
  docker network rm "$id" >/dev/null || true
  docker image rm "$id:fixture" >/dev/null || true
  rm -f "$tmp/modules.test" "$tmp/pg_dump"
  rmdir "$tmp"
}
docker network create "$id" >/dev/null
trap cleanup EXIT
docker build -q -t "$id:fixture" modules/wiki/service
pg=$(docker run -d --network "$id" --network-alias db -p 127.0.0.1::5432 \
  -e POSTGRES_PASSWORD="$id" postgres:16)
# Use the server's own pg_dump client. The snapshot helper passes
# -Fc --no-owner -f FILE URL, with the URL on the private Docker network.
cat >"$tmp/pg_dump" <<SCRIPT
#!/bin/sh
exec docker exec "$pg" pg_dump "\$1" "\$2" "\$5" >"\$4"
SCRIPT
chmod +x "$tmp/pg_dump"
docker run --rm -v "$PWD/backend:/src:ro" -v "$tmp:/out" -w /src \
  -e CGO_ENABLED=0 golang:1.25-bookworm go test -c -o /out/modules.test ./internal/modules
cd backend/internal/modules
PATH="$tmp:$PATH" STATEFUL_NETWORK="$id" STATEFUL_PG="$pg" \
  STATEFUL_ADDR="$(docker port "$pg" 5432/tcp)" \
  "$tmp/modules.test" -test.run '^TestStatefulUpdates$' -test.v -test.timeout 5m

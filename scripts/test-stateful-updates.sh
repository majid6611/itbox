#!/usr/bin/env bash
# Run the Go lifecycle manager on the Docker host against a fresh database.
set -euo pipefail
cd "$(dirname "$0")/.."
# The old Chat builds come out of git history, so a shallow checkout (the CI
# default) cannot run this test. Say so up front instead of failing deep
# inside a docker build.
for commit in a3dc600453cb4b70fd84a70b41bf40e8cc3e524b 2418fd2dc6736cf38ca0ca9fa66cccb09cd81c2d; do
  if ! git cat-file -e "$commit^{commit}" 2>/dev/null; then
    echo "commit $commit is not in this checkout." >&2
    echo "It is a shallow clone: run 'git fetch --unshallow' (in CI: actions/checkout with fetch-depth: 0)." >&2
    exit 1
  fi
done
# The test's candidate is this checkout's Chat, tagged with the version in its
# manifest, so a version bump needs no change here.
chat=$(sed -n 's/^version: *"\{0,1\}\([0-9][0-9.]*\)"\{0,1\} *$/\1/p' modules/chat/manifest.yaml)
[[ -n "$chat" ]] || { echo "no version in modules/chat/manifest.yaml" >&2; exit 1; }
tmp=$(mktemp -d)
id="itbox-stateful-$(basename "$tmp" | tr '[:upper:]' '[:lower:]' | tr -d .)"
pg=
cleanup() {
  if [[ -n "$pg" ]]; then docker rm -fv "$pg" >/dev/null || true; fi
  docker network rm "$id" >/dev/null || true
  for tag in fixture webdav chat-1.0.5 chat-1.0.6 "chat-$chat"; do
    docker image rm "$id:$tag" >/dev/null || true
  done
  rm -f "$tmp/modules.test" "$tmp/pg_dump" "$tmp/pg_restore"
  rmdir "$tmp"
}
trap cleanup EXIT
# Use an explicit small subnet on hosts with exhausted default pools.
docker network create --subnet "10.$((200 + RANDOM % 50)).$((RANDOM % 256)).0/26" "$id" >/dev/null
git archive a3dc600453cb4b70fd84a70b41bf40e8cc3e524b:modules/chat/service | docker build -q -t "$id:chat-1.0.5" -
git archive 2418fd2dc6736cf38ca0ca9fa66cccb09cd81c2d:modules/chat/service | docker build -q -t "$id:chat-1.0.6" -
docker build -q -t "$id:chat-$chat" modules/chat/service
docker build -q -t "$id:webdav" modules/fileshare-webdav/service
docker build -q -t "$id:fixture" modules/wiki/service
pg=$(docker run -d --network "$id" --network-alias db -p 127.0.0.1::5432 \
  -e POSTGRES_PASSWORD="$id" postgres:16)
# Use the server's own pg_dump client. The snapshot helper passes
# -Fc --no-owner --no-privileges -f FILE URL, with the URL on the private Docker network.
cat >"$tmp/pg_dump" <<SCRIPT
#!/bin/sh
exec docker exec "$pg" pg_dump "\$1" "\$2" "\$3" "\$6" >"\$5"
SCRIPT
# Each dump is then test-restored: pg_restore --no-owner --exit-on-error -d URL FILE.
cat >"$tmp/pg_restore" <<SCRIPT
#!/bin/sh
exec docker exec -i "$pg" pg_restore "\$1" "\$2" "\$3" "\$4" <"\$5"
SCRIPT
chmod +x "$tmp/pg_dump" "$tmp/pg_restore"
# The test restore also connects from here, where the network's "db" name
# doesn't resolve; the address works from here and from the containers.
db_host=$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$pg")
builder=$(docker build -q --target build backend)
docker run --rm --network none -v "$PWD/backend:/src:ro" -v "$tmp:/out" -w /src \
  -e CGO_ENABLED=0 "$builder" go test -c -o /out/modules.test ./internal/modules
cd backend/internal/modules
PATH="$tmp:$PATH" STATEFUL_NETWORK="$id" STATEFUL_PG="$pg" STATEFUL_DB_HOST="$db_host" \
  STATEFUL_ADDR="$(docker port "$pg" 5432/tcp)" \
  "$tmp/modules.test" -test.run '^TestStatefulUpdates$' -test.v -test.timeout 7m

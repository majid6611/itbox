#!/usr/bin/env bash
# Fault injection only in disposable containers. No host ports or Docker socket.
set -euo pipefail
cd "$(dirname "$0")/.."
image=$(docker build -q -f - backend <<'BUILD'
FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /out/server ./cmd/server
RUN CGO_ENABLED=0 go test -c -o /out/check ./internal/docker
RUN CGO_ENABLED=0 go test -c -o /out/check-proxy ./internal/proxy
FROM alpine:3.21
COPY --from=build /out/ /usr/local/bin/
WORKDIR /tmp
RUN mkdir modules
BUILD
)
docker run --rm --network none --memory 64m --memory-swap 64m \
  --tmpfs /small:size=1m -e TEST_SMALL_DISK=/small -e GOMEMLIMIT=40MiB "$image" \
  sh -ec 'check -test.v -test.run "TestDiskFullDuringRender|TestRenderComposePair|TestLargeListing"
          check-proxy -test.v -test.run TestDiskFullDuringRouteWrite'

pg=
app=
cleanup() {
  if [[ -n "$app" ]]; then docker rm -fv "$app" >/dev/null; fi
  if [[ -n "$pg" ]]; then docker rm -fv "$pg" >/dev/null; fi
}
trap cleanup EXIT
pg=$(docker run -d --network none -e POSTGRES_PASSWORD=test postgres:16)
for i in {1..45}; do
  if docker exec "$pg" pg_isready -h 127.0.0.1 -U postgres >/dev/null; then break; fi
  sleep 1
done
app=$(docker run -d --network "container:$pg" --memory 96m --memory-swap 96m \
  -e GOMEMLIMIT=64MiB -e RECONCILE_MODULES=off -e MONITOR_URL=off \
  -e DATABASE_URL='postgres://postgres:test@127.0.0.1:5432/postgres?sslmode=disable' \
  "$image" server)
ready() {
  for i in {1..40}; do
    if docker exec "$app" wget -qO- http://127.0.0.1:8080/api/health >/dev/null 2>&1; then return; fi
    sleep 1
  done
  docker logs --tail 25 "$app"
  exit 1
}
sql() {
  docker exec -i "$pg" psql -X -U postgres -v ON_ERROR_STOP=1 -At
}
ready
sql <<'SQL'
INSERT INTO installed_modules(module_id,status) VALUES ('unfinished','installing'),('disabled','stopped');
INSERT INTO backup_runs(status) VALUES ('running'),('success');
SQL
docker kill --signal KILL "$app" >/dev/null
docker start "$app" >/dev/null
ready
result=$(sql <<'SQL'
SELECT
 EXISTS (SELECT FROM installed_modules WHERE module_id='unfinished' AND status='error' AND error_message ILIKE '%interrupted%')
 AND EXISTS (SELECT FROM installed_modules WHERE module_id='disabled' AND status='stopped')
 AND EXISTS (SELECT FROM backup_runs WHERE status='error' AND finished_at IS NOT NULL AND error_message ILIKE '%interrupted%')
 AND EXISTS (SELECT FROM backup_runs WHERE status='success');
SQL
)
[[ "$result" == t ]] || { echo 'Incorrect state after restart' >&2; exit 1; }
echo 'PASS: server recovered after SIGKILL and reconciled interrupted work'

#!/usr/bin/env bash
# Build from this checkout, then run every service on a private loopback network.
set -euo pipefail
cd "$(dirname "$0")/.."
api=$(docker build -q --target build backend)
case "${1:-}" in
  "") browser=$(docker build -q -f frontend/Dockerfile.live frontend) ;;
  --load) ;;
  *) echo "Usage: $0 [--load]" >&2; exit 2 ;;
esac
pg=
ldap=
builder=
runner=
cleanup() {
  for id in "$runner" "$builder" "$ldap" "$pg"; do
    if [[ -n "$id" ]]; then docker rm -fv "$id" >/dev/null || true; fi
  done
}
trap cleanup EXIT
pg=$(docker run -d --network none --add-host itp-ldap-openldap-openldap-1:127.0.0.1 \
  -e POSTGRES_PASSWORD=test postgres:16)
ldap=$(docker run -d --network "container:$pg" \
  -e LDAP_INIT_ORG_DN=dc=fixture,dc=test -e LDAP_INIT_ORG_NAME=Fixture \
  -e LDAP_INIT_ROOT_USER_PW=disposable-admin-2026 vegardit/openldap:2.6.10)
builder=$(docker create "$api" /out/server)
docker cp "$builder:/out/server" - | docker cp - "$pg:/tmp/"
docker exec "$pg" mkdir -p /tmp/modules
docker cp modules/ldap-openldap "$pg:/tmp/modules/"
wait_for() {
  for i in {1..45}; do
    if docker exec "$pg" bash -ec "$1" >/dev/null 2>&1; then return; fi
    sleep 1
  done
  echo "Fixture failed to start: $1" >&2
  docker exec "$pg" tail /tmp/api.log || true
  exit 1
}
wait_for 'pg_isready -h localhost -U postgres && echo > /dev/tcp/127.0.0.1/389'
docker exec -d -w /tmp -e DATABASE_URL='postgres://postgres:test@localhost:5432/postgres?sslmode=disable' \
  -e ADMIN_EMAIL=boss@example.test -e ADMIN_PASSWORD=fixture-admin-2026 \
  -e MONITOR_URL=off -e RECONCILE_MODULES=off "$pg" bash -c 'exec ./server >api.log 2>&1'
wait_for 'echo > /dev/tcp/127.0.0.1/8080'
docker exec -i "$pg" psql -U postgres -v ON_ERROR_STOP=1 <<'SQL'
INSERT INTO installed_modules(module_id,status,config)
VALUES ('ldap-openldap','running','{"base_dn":"dc=fixture,dc=test","admin_password":"disposable-admin-2026"}');
SQL
if [[ ${1:-} == --load ]]; then
  runner=$(docker create --network "container:$pg" -v "$PWD/scripts/portal-load.mjs:/load.mjs:ro" node:22-bookworm-slim node /load.mjs)
else
  runner=$(docker create --network "container:$pg" --shm-size=512m "$browser")
fi
docker start -a "$runner"

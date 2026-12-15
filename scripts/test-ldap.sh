#!/usr/bin/env bash
# Run the API against a fresh PostgreSQL and OpenLDAP pair on loopback only.
set -euo pipefail
cd "$(dirname "$0")/../backend"
tmp=$(mktemp -d)
pg=
ldap=
cleanup() {
  if [[ -n "$ldap" ]]; then docker stop -t 3 "$ldap" >/dev/null || true; fi
  if [[ -n "$pg" ]]; then docker stop -t 3 "$pg" >/dev/null || true; fi
  rm -f "$tmp/api.test"
  rmdir "$tmp"
}
trap cleanup EXIT

CGO_ENABLED=0 GOOS=linux go test -tags ldapfixture -c -o "$tmp/api.test" ./internal/api
pg=$(docker run -d --rm --network none --add-host itp-ldap-openldap-openldap-1:127.0.0.1 \
  -e POSTGRES_PASSWORD=test postgres:16)
ldap=$(docker run -d --rm --network "container:$pg" \
  -e LDAP_INIT_ORG_DN=dc=fixture,dc=test -e LDAP_INIT_ORG_NAME=Fixture \
  -e LDAP_INIT_ROOT_USER_PW=disposable-admin-2026 vegardit/openldap:2.6.10)
docker cp "$tmp/api.test" "$pg:/tmp/api.test"
for i in {1..40}; do
  if docker exec "$pg" pg_isready -h localhost -U postgres >/dev/null &&
     docker exec "$pg" bash -c 'echo > /dev/tcp/127.0.0.1/389' 2>/dev/null; then
    docker exec -e TEST_DATABASE_URL=postgres://postgres:test@localhost:5432/postgres?sslmode=disable \
      "$pg" /tmp/api.test -test.run '^TestFixtureLDAP$' -test.v -test.timeout=90s
    exit 0
  fi
  sleep 1
done
echo "Disposable database or directory did not start" >&2
exit 1

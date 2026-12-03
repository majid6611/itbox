#!/usr/bin/env bash
# Quick check that a running platform is alive and behaves: the checks an
# install (or a CI run) should pass before anyone calls it working. Needs
# curl and python3.
#
# Usage: scripts/smoke.sh [base-url] [admin-email] [admin-password]
#   defaults: http://localhost:8000, ADMIN_EMAIL / ADMIN_PASSWORD from the
#   environment or .env
set -uo pipefail

BASE="${1:-http://localhost:8000}"
if [ -f .env ]; then set -a; . ./.env; set +a; fi
EMAIL="${2:-${ADMIN_EMAIL:-}}"
PASS="${3:-${ADMIN_PASSWORD:-}}"
JAR="$(mktemp)"; trap 'rm -f "$JAR"' EXIT
fail=0

check() { # name, expected, actual
  if [ "$2" = "$3" ]; then echo "ok    $1"; else echo "FAIL  $1 (wanted $2, got $3)"; fail=1; fi
}
code() { curl -s -o /dev/null -w '%{http_code}' "$@"; }
J='Content-Type: application/json'

check "health endpoint"                       200 "$(code "$BASE/api/health")"
check "admin pages need a login"              401 "$(code "$BASE/api/settings")"
check "wrong password is refused"             401 "$(code -X POST "$BASE/api/auth/login" -H "$J" -d '{"email":"nobody@example.com","password":"wrong-password"}')"
check "login"                                 200 "$(code -c "$JAR" -X POST "$BASE/api/auth/login" -H "$J" -d "{\"email\":\"$EMAIL\",\"password\":\"$PASS\"}")"
check "who am I"                              200 "$(code -b "$JAR" "$BASE/api/auth/me")"
check "settings"                              200 "$(code -b "$JAR" "$BASE/api/settings")"
check "health report"                         200 "$(code -b "$JAR" "$BASE/api/health/report")"
check "device certificate download (no login)" 200 "$(code "$BASE/api/ca.crt")"
check "employee portal needs its own login"   401 "$(code "$BASE/api/portal/modules")"

n=$(curl -s -b "$JAR" "$BASE/api/modules" | python3 -c 'import sys,json; print(len(json.load(sys.stdin)["catalog"]))' 2>/dev/null)
if [ "${n:-0}" -ge 10 ]; then echo "ok    module catalog ($n modules)"; else echo "FAIL  module catalog (got '${n:-none}')"; fail=1; fi

check "main page" 200 "$(code "$BASE/")"

[ "$fail" -eq 0 ] && echo "All checks passed." || echo "Some checks FAILED."
exit "$fail"

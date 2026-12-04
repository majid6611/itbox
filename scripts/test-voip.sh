#!/usr/bin/env bash
# Real SIP phones against a running platform with the VoIP module installed:
# registers two softphones (baresip, in a throwaway container on the host
# network), calls between them, checks audio flows both ways, a wrong password
# is refused, and an unanswered call lands in voicemail. Test extensions are
# created and removed again. Needs docker, curl, python3.
#
# Usage: scripts/test-voip.sh [base-url] [admin-email] [admin-password]
#   defaults: http://localhost, ADMIN_EMAIL / ADMIN_PASSWORD from .env
# SKIP_BUILD=1 uses an itbox-voip-test image that is already loaded.
# Takes about a minute. The PBX needs UDP 5060 and 20000-20999 reachable from
# this machine (so run it on the server, or on a machine on the same network).
set -uo pipefail
cd "$(dirname "$0")/.."
BASE="${1:-http://localhost}"
if [ -f .env ]; then set -a; . ./.env; set +a; fi
EMAIL="${2:-${ADMIN_EMAIL:-}}"; PASS="${3:-${ADMIN_PASSWORD:-}}"
JAR="$(mktemp)"; trap 'cleanup' EXIT
J='Content-Type: application/json'
A=7701; B=7702

cleanup() {
  for n in $A $B; do curl -s -b "$JAR" -X DELETE "$BASE/api/voip/extensions/$n" -o /dev/null; done
  rm -f "$JAR"
}

code=$(curl -s -c "$JAR" -H "$J" -d "{\"email\":\"$EMAIL\",\"password\":\"$PASS\"}" "$BASE/api/auth/login" -o /dev/null -w '%{http_code}')
[ "$code" = 200 ] || { echo "login failed ($code)"; exit 1; }
for n in $A $B; do curl -s -b "$JAR" -X DELETE "$BASE/api/voip/extensions/$n" -o /dev/null; done
make_ext() { curl -sf -b "$JAR" -H "$J" -d "{\"number\":\"$1\",\"name\":\"$2\"}" "$BASE/api/voip/extensions" |
  python3 -c 'import sys,json;print(json.load(sys.stdin)["password"])'; }
PW_A=$(make_ext $A "Test A") && PW_B=$(make_ext $B "Test B") || { echo "Couldn't create test extensions — is the VoIP module installed and running?"; exit 1; }
PBX=$(curl -s -b "$JAR" "$BASE/api/voip/extensions" | python3 -c 'import sys,json;print(json.load(sys.stdin)["server_address"])')
sleep 3   # let the PBX load the new extensions

T0=$(date -u +%Y-%m-%dT%H:%M:%SZ)
# SKIP_BUILD=1: use the already-loaded image (a small server shouldn't build it).
[ -n "${SKIP_BUILD:-}" ] || docker build -q -t itbox-voip-test scripts/voip-test >/dev/null || exit 1
docker run --rm --network host -e PBX="$PBX" -e EXT_A=$A -e EXT_B=$B -e PW_A="$PW_A" -e PW_B="$PW_B" itbox-voip-test
rc=$?

# The unanswered call must be in this run's call log as voicemail (the log
# shows a "missed" row and a "voicemail" row for the same call).
result=none
for _ in 1 2 3 4 5 6 7 8; do   # the call log is written a moment after hang-up
  result=$(curl -s -b "$JAR" "$BASE/api/voip/calls" | T0="$T0" python3 -c '
import sys,json,os
calls=[c for c in json.load(sys.stdin)["calls"] if c["start"]>=os.environ["T0"] and ("Test B" in c["to"] or "'$B'" in c["to"])]
print("voicemail" if any(c["result"]=="voicemail" for c in calls) else ",".join(c["result"] for c in calls) or "none")')
  [ "$result" = voicemail ] && break
  sleep 3
done
if [ "$result" = voicemail ]; then echo "ok    call log records it as voicemail"; else echo "FAIL  call log says '$result', wanted voicemail"; rc=1; fi
[ $rc = 0 ] && echo "All VoIP checks passed." || echo "Some VoIP checks failed."
exit $rc

#!/usr/bin/env bash
# Runs the Let's Encrypt tests (backend/internal/acme) against Pebble, Let's
# Encrypt's own test server, and its test DNS server — no internet and no real
# domain needed. Needs Docker. Everything runs in one network namespace so the
# test can answer the challenges on localhost.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

PEBBLE=ghcr.io/letsencrypt/pebble:latest
CHALL=ghcr.io/letsencrypt/pebble-challtestsrv:latest
tmp=$(mktemp -d)
cleanup() { docker rm -f itbox-pebble itbox-challsrv >/dev/null 2>&1 || true; rm -rf "$tmp"; }
trap cleanup EXIT

cid=$(docker create "$PEBBLE")
docker cp "$cid:/test/certs/pebble.minica.pem" "$tmp/"
docker cp "$cid:/test/config/pebble-config.json" "$tmp/pebble-config.json"
docker rm "$cid" >/dev/null
# Pebble picks one of its certificate profiles at random; keep only the
# 90-day default so the renewal tests are repeatable.
python3 - "$tmp/pebble-config.json" <<'PY'
import json, sys
p = sys.argv[1]
c = json.load(open(p))
c["pebble"]["profiles"] = {"default": c["pebble"]["profiles"]["default"]}
json.dump(c, open(p, "w"))
PY

# Fetch the Go modules while there is still a network; the test itself runs in
# Pebble's isolated network namespace.
docker run --rm -v "$PWD":/repo:ro -v itbox-gomod:/go/pkg/mod -w /repo/backend golang:1.25-alpine go mod download

docker rm -f itbox-pebble itbox-challsrv >/dev/null 2>&1 || true
docker run -d --name itbox-pebble --network none -e PEBBLE_VA_NOSLEEP=1 -v "$tmp":/cfg:ro "$PEBBLE" \
  -config /cfg/pebble-config.json -dnsserver 127.0.0.1:8053 >/dev/null
docker run -d --name itbox-challsrv --network container:itbox-pebble "$CHALL" \
  -http01 "" -https01 "" -tlsalpn01 "" -doh "" >/dev/null
sleep 3

docker run --rm --network container:itbox-pebble \
  -v "$PWD":/repo:ro -v itbox-gomod:/go/pkg/mod -v itbox-gocache:/root/.cache/go-build -v "$tmp":/pebble:ro \
  -e ACME_TEST_DIRECTORY=https://localhost:14000/dir -e ACME_TEST_CHALLSRV=http://localhost:8055 \
  -e LEGO_CA_CERTIFICATES=/pebble/pebble.minica.pem -e GOFLAGS=-mod=mod -e GOPROXY=off \
  -w /repo/backend golang:1.25-alpine go test -count=1 -v ${ACME_TEST_RUN:+-run "$ACME_TEST_RUN"} ./internal/acme

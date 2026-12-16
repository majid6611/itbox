#!/bin/sh
# Browser check for the support dashboard: builds the image, runs it on the
# host network with seeded fake installs and drives it with Chromium.
# Needs Docker and the mcr.microsoft.com/playwright:v1.49.1-noble image.
set -e
cd "$(dirname "$0")/.."
docker build -q -t itbox-support:test . >/dev/null
docker rm -f sup-ui-test >/dev/null 2>&1 || true
docker run -d --name sup-ui-test --network host -e LISTEN_ADDR=:18095 -e ADMIN_PASSWORD=ui-test-password-1 -e TEST_NO_RATE_LIMIT=1 -e SUPPORT_SSH_JUMP=ubuntu@relay.test itbox-support:test >/dev/null
trap 'docker rm -f sup-ui-test >/dev/null 2>&1' EXIT
for i in $(seq 1 30); do curl -fs -o /dev/null http://localhost:18095/ && break; sleep 1; done
W=$(mktemp -d); cp test/ui.mjs test/seed.sh "$W"; rm -f "$W/jar"
bash "$W/seed.sh"
docker run --rm --network host -v "$W":/w -w /w mcr.microsoft.com/playwright:v1.49.1-noble \
  sh -c "npm i --no-audit --no-fund playwright@1.49.1 >/dev/null 2>&1; node ui.mjs"

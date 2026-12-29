#!/usr/bin/env bash
# scripts/cloud-ip.sh against a pretend cloud: a fake curl stands in for each
# provider's metadata address. Nothing leaves this machine.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT

fake() { # fake <cloud> <answer>
  cat > "$tmp/curl" <<EOF
#!/usr/bin/env bash
args="\$*"
case "$1:\$args" in
  aws:*latest/api/token*) echo token ;;
  aws:*public-ipv4*) printf '%s' '$2' ;;
  gcp:*computeMetadata*) printf '%s' '$2' ;;
  azure:*publicIpAddress*) printf '%s' '$2' ;;
  *) exit 22 ;;
esac
EOF
  chmod +x "$tmp/curl"
}
check() { # check <name> <expected>
  got=$(PATH="$tmp:$PATH" scripts/cloud-ip.sh)
  [ "$got" = "$2" ] || { echo "FAIL $1: expected '$2', got '$got'"; exit 1; }
}

for cloud in aws gcp azure; do fake "$cloud" 18.209.13.142; check "$cloud" 18.209.13.142; done
fake none x;                          check "not a cloud server" ""
fake aws '<html>404 Not Found</html>'; check "an answer that is not an address" ""
echo ok

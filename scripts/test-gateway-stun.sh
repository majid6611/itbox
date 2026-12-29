#!/usr/bin/env bash
# The VPN gateway must not let an app on a VPN device ask this server "what
# is my address?" (STUN, UDP 3478): the answer comes back as one of the
# server's internal addresses, and SIP apps then sign out and in for ever.
# Runs the gateway's real start command from docker-compose.yaml in its own
# image, with a pretend VPN device behind an interface called wt0.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

image=$(grep -A3 '^  internal-gateway:' docker-compose.yaml | awk '$1=="image:"{print $2}')
command=$(sed -n '/^  internal-gateway:/,/^volumes:/p' docker-compose.yaml | grep -E '^    command:' | sed -E 's/^    command: \["-c", "(.*)"\]$/\1/')
# netbird itself isn't needed to check the rule.
command=${command/netbird service run & wait/true}

docker run --rm --privileged --entrypoint /bin/bash "$image" -c "
  set -e
  $command
  ip netns add phone
  ip link add wt0 type veth peer name eth9 netns phone
  ip addr add 100.99.0.1/24 dev wt0; ip link set wt0 up
  ip netns exec phone ip addr add 100.99.0.2/24 dev eth9
  ip netns exec phone ip link set eth9 up
  ip netns exec phone ip route add default via 100.99.0.1
  ip addr add 172.31.0.1/32 dev lo; ip addr add 203.0.113.1/32 dev lo
  for p in 5060; do iptables -A INPUT -p udp --dport \$p -m comment --comment got-\$p -j ACCEPT; done
  iptables -I INPUT -p udp -d 203.0.113.1 --dport 3478 -m comment --comment public -j ACCEPT
  iptables -I INPUT -p udp -d 172.31.0.1 --dport 3478 -m comment --comment private -j ACCEPT
  send() { ip netns exec phone bash -c \"echo x > /dev/udp/\$1/\$2\" 2>/dev/null || true; }
  send 172.31.0.1 3478; send 172.31.0.1 5060; send 203.0.113.1 3478; sleep 1
  count() { iptables -L INPUT -v -n -x | awk -v c=\"\$1\" 'index(\$0, \"/* \" c \" */\") {print \$1}'; }
  [ \"\$(count private)\" = 0 ] || { echo 'FAIL: the address lookup to a private address got through'; exit 1; }
  [ \"\$(count got-5060)\" = 1 ] || { echo 'FAIL: phone traffic was blocked'; exit 1; }
  [ \"\$(count public)\" = 1 ] || { echo 'FAIL: a lookup to a public address was blocked'; exit 1; }
  echo ok
"

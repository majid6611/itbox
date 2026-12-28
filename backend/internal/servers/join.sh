#!/bin/sh
# Makes this machine a worker of an ITBox server. Run as root, with the command
# ITBox shows under Servers: it carries ITBox's keys, so nothing fetched over
# the network decides whom this machine trusts.
set -eu
[ "$#" -eq 6 ] || { echo "Copy the whole command from ITBox." >&2; exit 2; }
url=$1 token=$2 link_ip=$3 main=$4 main_key=$5 ssh_key=$6
[ "$(id -u)" = 0 ] || { echo "Run this with sudo." >&2; exit 1; }

echo "Installing what's needed..."
if command -v apt-get >/dev/null; then
  apt-get update -q >/dev/null
  DEBIAN_FRONTEND=noninteractive apt-get install -y -q wireguard-tools openssh-server curl iproute2 >/dev/null
  command -v docker >/dev/null || curl -fsSL https://get.docker.com | sh
elif command -v apk >/dev/null; then
  apk add -q wireguard-tools openssh curl iproute2
else
  echo "This needs Ubuntu or Debian." >&2; exit 1
fi
command -v docker >/dev/null || { echo "Docker is missing." >&2; exit 1; }
docker compose version >/dev/null

echo "Setting up the encrypted link..."
mkdir -p /etc/wireguard /etc/sysctl.d /root/.ssh
chmod 700 /root/.ssh
(umask 077
 [ -s /etc/wireguard/itbox.key ] || wg genkey > /etc/wireguard/itbox.key
 cat > /etc/wireguard/itbox0.conf <<CONF
[Interface]
PrivateKey = $(cat /etc/wireguard/itbox.key)
Address = $link_ip/24
ListenPort = 51871

[Peer]
PublicKey = $main_key
AllowedIPs = 10.77.0.1/32
Endpoint = $main:51871
PersistentKeepalive = 25
CONF
)
wg-quick down itbox0 >/dev/null 2>&1 || true
# After a restart, modules may start before the link is up: let them.
echo 'net.ipv4.ip_nonlocal_bind=1' > /etc/sysctl.d/90-itbox.conf
sysctl -qw net.ipv4.ip_nonlocal_bind=1 || true
if [ -d /run/systemd/system ]; then
  mkdir -p /etc/systemd/system/docker.service.d
  printf '[Unit]\nWants=wg-quick@itbox0.service\nAfter=wg-quick@itbox0.service\n' > /etc/systemd/system/docker.service.d/itbox.conf
  systemctl daemon-reload
  systemctl enable --quiet wg-quick@itbox0 docker ssh
  systemctl restart wg-quick@itbox0
  systemctl start docker ssh
else
  wg-quick up itbox0
  ssh-keygen -A >/dev/null
  pgrep -x sshd >/dev/null || /usr/sbin/sshd
  sed -i 's/^root:!/root:*/' /etc/shadow
fi

# ITBox may sign in, only through the link.
grep -qF "$ssh_key" /root/.ssh/authorized_keys 2>/dev/null ||
  echo "from=\"10.77.0.1\" $ssh_key" >> /root/.ssh/authorized_keys

# Also where signing in as root is otherwise switched off.
if [ -d /etc/ssh/sshd_config.d ]; then
  printf 'Match Address 10.77.0.1\n    PermitRootLogin prohibit-password\n' > /etc/ssh/sshd_config.d/itbox.conf
  [ ! -d /run/systemd/system ] || systemctl reload ssh
fi

# The network modules expect.
docker network inspect it-platform-edge >/dev/null 2>&1 ||
  docker network create --subnet 10.201.28.0/24 --ip-range 10.201.28.128/25 it-platform-edge >/dev/null

address=$(ip -4 route get "$main" | awk '{for (i = 1; i < NF; i++) if ($i == "src") { print $(i + 1); exit }}')
echo "Telling ITBox..."
curl -fsSk --data-urlencode "token=$token" --data-urlencode "public_key=$(wg pubkey < /etc/wireguard/itbox.key)" \
  --data-urlencode "host_key=$(cat /etc/ssh/ssh_host_ed25519_key.pub)" --data-urlencode "address=$address" \
  "$url/api/join"
echo
echo "Done. This server is now listed in ITBox."

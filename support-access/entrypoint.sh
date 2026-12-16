#!/bin/sh
# Environment (all set by the platform for one session):
#   TUNNEL_URL   https://<vendor>/tunnel/<port>      where to connect out to
#   TUNNEL_AUTH  user:secret                         this session's tunnel login
#   TUNNEL_PORT  the port the relay opens for this session
#   PUBLIC_KEY   the session's SSH public key (the only way in)
#   EXPIRES_AT   unix time at which this container must end
set -eu
: "${TUNNEL_URL:?}" "${TUNNEL_AUTH:?}" "${TUNNEL_PORT:?}" "${PUBLIC_KEY:?}" "${EXPIRES_AT:?}"

left=$(( EXPIRES_AT - $(date +%s) ))
[ "$left" -gt 0 ] || { echo "session already over"; exit 0; }

# Only this session's key can log in, as root, with no passwords.
ssh-keygen -A >/dev/null
mkdir -p /root/.ssh && chmod 700 /root/.ssh
printf '%s\n' "$PUBLIC_KEY" > /root/.ssh/authorized_keys && chmod 600 /root/.ssh/authorized_keys
passwd -u root >/dev/null 2>&1 || true
sed -i 's/^root:!/root:*/' /etc/shadow
/usr/sbin/sshd -o PasswordAuthentication=no -o KbdInteractiveAuthentication=no \
  -o PermitRootLogin=prohibit-password -o AllowTcpForwarding=no -o X11Forwarding=no -o ListenAddress=127.0.0.1

# Connect out and hold the tunnel until the time is up. The client reconnects
# by itself after a network drop; `timeout` is the box's own hard stop.
exec timeout "$left" chisel client --auth "$TUNNEL_AUTH" --keepalive 10s \
  "$TUNNEL_URL" "R:0.0.0.0:${TUNNEL_PORT}:127.0.0.1:22"

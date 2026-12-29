#!/usr/bin/env bash
# One-command setup: installs Docker if it's missing, asks for the handful
# of things only a human can decide (admin login, the domain this is
# reached at), generates everything else, and starts the platform. Safe
# to re-run — an existing .env is left alone unless you explicitly choose
# to redo it, so this also works as "just start the thing" on a box
# that's already set up.
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$REPO_ROOT"

echo "== ITBOX installer =="
echo

# --- 1. Docker -------------------------------------------------------------
if command -v docker >/dev/null 2>&1 && docker compose version >/dev/null 2>&1; then
  echo "Docker is already installed: $(docker --version)"
else
  echo "Installing Docker..."
  "$REPO_ROOT/scripts/install-docker.sh"
  echo
  # The new docker group doesn't apply to this shell, so continue the
  # install in a child that has it instead of making the user log in again.
  if [ -z "${ITBOX_REEXEC:-}" ] && command -v sg >/dev/null 2>&1; then
    echo "Docker installed — continuing the setup..."
    echo
    ITBOX_REEXEC=1 exec sg docker -c "$(printf '%q ' "$0" "$@")"
  fi
  echo "Docker was just installed and your user was added to the docker group."
  echo "That needs a fresh login to take effect. Log out and back in (or run"
  echo "'newgrp docker' in this shell), then run this script again to continue."
  exit 0
fi
echo

# --- Swap on small servers -----------------------------------------------------
# A server with little memory and no swap freezes when it runs out instead of
# just slowing down. 1 GB of swap on disk is cheap insurance; skipped when
# there is already swap, plenty of memory, or no permission to add it.
mem_mb=$(awk '/MemTotal/ {print int($2/1024)}' /proc/meminfo 2>/dev/null || echo 99999)
if [ "$mem_mb" -lt 3000 ] && [ "$(awk '/SwapTotal/ {print $2}' /proc/meminfo)" = "0" ] && [ ! -e /swapfile ]; then
  SUDO=""; [ "$(id -u)" -ne 0 ] && SUDO="sudo"
  echo "This server has little memory and no swap — adding a 1 GB swap file..."
  if $SUDO sh -c 'fallocate -l 1G /swapfile && chmod 600 /swapfile && mkswap /swapfile >/dev/null && swapon /swapfile && echo "/swapfile none swap sw 0 0" >> /etc/fstab' 2>/dev/null; then
    echo "Swap added."
  else
    echo "Couldn't add swap (not essential) — continuing."
  fi
  echo
fi

# --- 2. Configuration --------------------------------------------------------
if [ -f "$REPO_ROOT/.env" ]; then
  read -r -p ".env already exists — keep it and just (re)start? [Y/n] " keep_env
  keep_env=${keep_env:-Y}
  if [[ "$keep_env" =~ ^[Yy] ]]; then
    echo "Keeping existing .env."
    SKIP_CONFIG=1
  fi
fi

if [ -z "${SKIP_CONFIG:-}" ]; then
  echo "-- Admin account --"
  read -r -p "Admin email [admin@example.com]: " admin_email
  admin_email=${admin_email:-admin@example.com}

  while true; do
    read -r -s -p "Admin password (min. 8 characters): " admin_password
    echo
    if [ "${#admin_password}" -lt 8 ]; then
      echo "Too short — try again."
      continue
    fi
    read -r -s -p "Confirm password: " admin_password_confirm
    echo
    if [ "$admin_password" != "$admin_password_confirm" ]; then
      echo "Those didn't match — try again."
      continue
    fi
    break
  done

  echo
  echo "-- Domain --"
  # Every module gets its own subdomain under this, so other computers must be
  # able to resolve it to this server. "localhost" only works on this machine.
  # The server's own address as <ip>.nip.io (a free public name that resolves
  # to the IP inside it) works from any computer on the network with no setup.
  lan_ip=$(ip -4 route get 1.1.1.1 2>/dev/null | awk '{for(i=1;i<NF;i++) if($i=="src") {print $(i+1); exit}}')
  default_domain="localhost"
  [ -n "$lan_ip" ] && default_domain="${lan_ip}.nip.io"
  # A cloud server usually sees only a private address, which nobody outside
  # can reach; its provider knows the public one.
  public_ip=$("$REPO_ROOT/scripts/cloud-ip.sh")
  [ -n "$public_ip" ] && default_domain="${public_ip}.nip.io"
  echo "Every module gets its own subdomain under this name. If you already have a"
  echo "real domain pointed at this server, enter it (e.g. it.yourcompany.com)."
  if [ -n "$public_ip" ]; then
    echo "This looks like a cloud server with the public address ${public_ip}."
    echo "Otherwise press Enter to use ${default_domain}, which works from anywhere."
  elif [ "$default_domain" != "localhost" ]; then
    echo "Otherwise press Enter to use ${default_domain}, which works from any"
    echo "computer on your network. Enter 'localhost' only to try it on this machine."
  else
    echo "Leave this as localhost to try it out on this machine."
  fi
  read -r -p "Base domain [${default_domain}]: " base_domain
  base_domain=${base_domain:-$default_domain}

  echo
  echo "-- Language --"
  echo "The default language of the web pages. Each person can choose their own,"
  echo "and you can change the default later in Settings."
  echo "  en = English   fr = Français   es = Español   fa = فارسی (Persian)"
  while true; do
    read -r -p "Default language [en]: " default_language
    default_language=${default_language:-en}
    default_language=${default_language,,}
    case "$default_language" in
      en|fr|es|fa) break ;;
      *) echo "Type en, fr, es or fa." ;;
    esac
  done

  # Nobody ever needs to know or type this one.
  postgres_password=$(openssl rand -base64 24 | tr -d '/+=' | head -c 32)

  # Holds the admin and DB passwords — owner-only from the first byte.
  umask 077
  cat > "$REPO_ROOT/.env" <<EOF
POSTGRES_PASSWORD=${postgres_password}
BASE_DOMAIN=${base_domain}
DEFAULT_LANGUAGE=${default_language}
ADMIN_EMAIL=${admin_email}
ADMIN_PASSWORD=${admin_password}
EOF
  umask 022
  echo
  echo ".env written."
fi
# Also tightens an .env left by an older install (it used to be world-readable).
chmod 600 "$REPO_ROOT/.env"
echo

# --- 3. Firewall -------------------------------------------------------------
if command -v systemctl >/dev/null 2>&1; then
  echo "-- Firewall --"
  echo "Recommended: the office network and VPN keep full access; the internet"
  echo "can only reach the web panel, VPN and video-call ports. Keeps the phone"
  echo "system and everything else off the internet. (Asks for your password.)"
  read -r -p "Install the firewall? [Y/n] " fw
  fw=${fw:-Y}
  if [[ "$fw" =~ ^[Yy] ]]; then
    "$REPO_ROOT/scripts/install-firewall.sh"
  fi
  echo
fi

# --- 4. Start ----------------------------------------------------------------
# The platform serves the standard web ports. If something else already
# listens on one, say so now instead of failing halfway through the start.
if command -v ss >/dev/null 2>&1; then
  busy=""
  for port in 80 443; do
    if ss -ltn "( sport = :$port )" 2>/dev/null | grep -q LISTEN; then
      busy="$busy $port"
    fi
  done
  if [ -n "$busy" ]; then
    echo "Port(s)$busy on this machine are already in use, and the platform needs them"
    echo "(80 = web, 443 = secure web). Stop whatever is using them and run this again."
    echo "To see what: sudo ss -ltnp 'sport = :80' (or :443)"
    exit 1
  fi
fi

"$REPO_ROOT/scripts/widen-network.sh"

echo "Starting the platform (this pulls/builds images the first time, which"
echo "can take a few minutes)..."
docker compose up -d

echo
echo -n "Waiting for it to come up"
base_domain=$(grep -E '^BASE_DOMAIN=' "$REPO_ROOT/.env" | cut -d= -f2-)
ready=0
for _ in $(seq 1 60); do
  if curl -fsS -o /dev/null "http://localhost/api/health" 2>/dev/null; then
    ready=1
    break
  fi
  echo -n "."
  sleep 3
done
echo

if [ "$ready" -eq 1 ]; then
  echo "== Ready =="
  echo "Open http://${base_domain} (or just http://localhost on this machine) and log in with the admin email/password you just set."
  echo "Settings has a switch for HTTPS when you want encrypted connections."
  # A server reached over the internet sits behind the provider's own firewall,
  # which this script can't change. Say what to open there.
  lan_ip=$(ip -4 route get 1.1.1.1 2>/dev/null | awk '{for(i=1;i<NF;i++) if($i=="src") {print $(i+1); exit}}')
  private='^(10\.|192\.168\.|172\.(1[6-9]|2[0-9]|3[01])\.)'
  if [ -n "$("$REPO_ROOT/scripts/cloud-ip.sh")" ] || { [ -n "$lan_ip" ] && ! [[ "$lan_ip" =~ $private ]]; }; then
    echo
    echo "-- Cloud or internet server: open these in your provider's firewall --"
    echo "  TCP 80, 443   the web panel"
    echo "  TCP 8090      VPN"
    echo "  UDP 3478      VPN"
    echo "  UDP 10000     video calls"
    echo "Keep the phone system closed (UDP 5060 and 20000-20999):"
    echo "phones outside the office connect through the VPN."
  fi
else
  echo "Still starting — 'docker compose logs -f backend' to watch it, or 'docker compose ps' to check container status."
fi

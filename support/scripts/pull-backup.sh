#!/bin/sh
# Copies a fresh, consistent backup of the support database from the server to
# THIS machine, so losing the server does not lose the customer logs.
#
#   SUPPORT_HOST=user@server ./pull-backup.sh [local-dir]
#
# Run it from a machine you control. On a laptop that is not always on, run it
# hourly from cron with ONLY_IF_OLDER_HOURS=20: it does nothing while the newest
# local copy is fresh, and catches up as soon as the machine is on again.
# The receiver already keeps 14 daily copies on the server; this is the copy
# that lives somewhere else. Needs SSH access and Docker on the server.
set -eu
: "${SUPPORT_HOST:?set SUPPORT_HOST=user@server}"
CONTAINER="${SUPPORT_CONTAINER:-itbox-support-itbox-support-1}"
DEST="${1:-$HOME/itbox-support-backups}"
KEEP="${KEEP:-30}"
ONLY_IF_OLDER_HOURS="${ONLY_IF_OLDER_HOURS:-0}"

umask 077
mkdir -p "$DEST"

# optionally skip while the newest local copy is recent enough
if [ "$ONLY_IF_OLDER_HOURS" -gt 0 ]; then
  newest=$(ls -1 "$DEST"/support-*.db 2>/dev/null | sort | tail -n 1 || true)
  if [ -n "$newest" ] && [ -z "$(find "$newest" -mmin +$((ONLY_IF_OLDER_HOURS * 60)) 2>/dev/null)" ]; then
    exit 0
  fi
fi

# 1. ask the running receiver for a fresh copy; it prints the file's path
REMOTE=$(ssh "$SUPPORT_HOST" "docker exec $CONTAINER server backup 2>/dev/null")
case "$REMOTE" in
  /data/backups/support-*.db) ;;
  *) echo "unexpected answer from the server: $REMOTE" >&2; exit 1 ;;
esac
NAME=$(basename "$REMOTE")

# 2. copy it and prove the copy matches what the server holds
WANT=$(ssh "$SUPPORT_HOST" "docker exec $CONTAINER sha256sum $REMOTE" | cut -d' ' -f1)
ssh "$SUPPORT_HOST" "docker exec $CONTAINER cat $REMOTE" > "$DEST/$NAME.partial"
GOT=$(sha256sum "$DEST/$NAME.partial" | cut -d' ' -f1)
if [ "$WANT" != "$GOT" ] || [ "$(head -c 15 "$DEST/$NAME.partial")" != "SQLite format 3" ]; then
  rm -f "$DEST/$NAME.partial"
  echo "copy does not match the server's file; nothing kept" >&2
  exit 1
fi
mv "$DEST/$NAME.partial" "$DEST/$NAME"

# 3. keep the newest $KEEP copies here
ls -1 "$DEST"/support-*.db 2>/dev/null | sort | head -n "-$KEEP" | xargs -r rm -f
echo "saved $DEST/$NAME ($(wc -c < "$DEST/$NAME") bytes, checksum verified)"

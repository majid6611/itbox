#!/usr/bin/env bash
# Updates the platform in DIR to release TARGET. Run by the platform, in a
# container of its own with the folder mounted at the same path as on the host.
#
# Order matters: nothing that is running is touched until the new files are in
# place and the new images are downloaded. If either fails, the files are put
# back and the old version keeps running.
set -uo pipefail

: "${DIR:?}" "${TARGET:?}" "${PROJECT:?}" "${REPO_URL:?}" "${DUMP:?}" "${FROM_VERSION:?}"
IMAGES=${IMAGES:-majidphp/itbox}
cd "$DIR" || exit 1
STATUS=data/snapshots/update-status.json
OWNER=$(stat -c %u:%g .)

status() { # state message
  local text=${2//\\/\\\\}
  text=${text//\"/\\\"}
  text=${text//$'\n'/ }
  mkdir -p "$(dirname "$STATUS")"
  printf '{"state":"%s","target":"%s","message":"%s"}\n' "$1" "$TARGET" "$text" > "$STATUS"
  echo "$1: $2"
}

# As the folder's owner, so a later "git pull" by hand still works.
g() { su-exec "$OWNER" env HOME=/tmp git -c safe.directory="$DIR" -c core.hooksPath=/dev/null "$@"; }

version_in() { grep -m1 '^version:' | sed 's/^version:[[:space:]]*//; s/["'\'']//g'; }
newer() { [ "$1" != "$2" ] && [ "$(printf '%s\n%s\n' "$1" "$2" | sort -V | tail -1)" = "$1" ]; }

kept=""  # module folders set aside: the Module Store put newer ones there
old=""   # where the files were before
# A module folder as the files we are on have it (gone, if they don't).
pristine() {
  rm -rf "modules/$1"
  if g cat-file -e "HEAD:modules/$1/manifest.yaml" 2>/dev/null; then g checkout -q HEAD -- "modules/$1"; fi
}
undo() {
  if [ -n "$old" ]; then
    # git won't go back over folders that differ, so they step aside first.
    for id in $kept; do pristine "$id"; done
    g reset -q --keep "$old"
  fi
  for id in $kept; do rm -rf "modules/$id"; cp -a "$KEEP/$id" "modules/$id"; done
}
fail() {
  undo
  status failed "$1"
  exit 1
}

status running "Getting the new release"
[ -d .git ] || fail "This server wasn't installed with git clone, so it can't be updated from here."
g fetch -q "$REPO_URL" "+refs/tags/v$TARGET:refs/tags/v$TARGET" || fail "Couldn't download release $TARGET. Check the server's internet connection."

# What scripts/undo-update.sh needs to go back. It replaces the last update's
# only once this one gets as far as restarting.
BACK=data/snapshots/before-update
NEXT=$BACK.next
rm -rf "$NEXT"
mkdir -p -m 700 "$NEXT"
{
  # Its own copy: later module updates push old dumps out of data/snapshots.
  cp "data/snapshots/$DUMP" "$NEXT/database.dump" &&
  cp -a modules "$NEXT/modules" &&
  cp -a data/modules "$NEXT/rendered" &&
  docker ps --format '{{.Label "com.docker.compose.project"}}' | { grep '^itp-' || true; } | sort -u > "$NEXT/running" &&
  printf 'FROM_VERSION=%s\nFROM_COMMIT=%s\n' "$FROM_VERSION" "$(g rev-parse HEAD)" > "$NEXT/info"
} || fail "Couldn't set aside a way back (is the disk full?). Nothing was changed."

# The Module Store writes as root; git below runs as the folder's owner.
chown -R "$OWNER" modules .git

merge=yes
if g merge-base --is-ancestor "v$TARGET" HEAD; then
  merge=no # the files are already this release or newer
elif ! g merge-base --is-ancestor HEAD "v$TARGET"; then
  fail "This server has changes of its own committed, so it can't be updated from here."
fi

edited=$(g status --porcelain --untracked-files=no | cut -c4- | grep -v '^modules/' | head -5 | paste -sd ' ' -)
[ -z "$edited" ] || fail "These files were edited on this server: ${edited}. Undo the edits, or update by hand."

if [ "$merge" = yes ]; then
  KEEP=data/snapshots/modules-before-$TARGET
  # Folders under modules/ that differ from the files the server came with.
  for id in $(g status --porcelain --untracked-files=all -- modules | cut -c4- | cut -d/ -f2 | sort -u); do
    [ -f "modules/$id/manifest.yaml" ] || fail "modules/$id was edited on this server. Undo the edits, or update by hand."
    here=$(version_in < "modules/$id/manifest.yaml")
    if g cat-file -e "HEAD:modules/$id/manifest.yaml" 2>/dev/null; then
      # The Module Store only ever installs a higher version.
      newer "$here" "$(g show "HEAD:modules/$id/manifest.yaml" | version_in)" ||
        fail "modules/$id was edited on this server. Undo the edits, or update by hand."
    fi
    rm -rf "${KEEP:?}/$id"; mkdir -p "$KEEP"; cp -a "modules/$id" "$KEEP/$id" || fail "Couldn't set modules/$id aside."
    kept="$kept $id"
    pristine "$id"
  done

  old=$(g rev-parse HEAD)
  g merge -q --ff-only "v$TARGET" || fail "Couldn't put the new files in place."
  for id in $kept; do
    # Keep the Module Store's copy unless the release has one at least as new.
    if [ ! -f "modules/$id/manifest.yaml" ] || newer "$(version_in < "$KEEP/$id/manifest.yaml")" "$(version_in < "modules/$id/manifest.yaml")"; then
      rm -rf "modules/$id"; cp -a "$KEEP/$id" "modules/$id"
    fi
  done
fi

status running "Downloading the new version"
# Compose reads .env itself; a version pinned there has to move with us.
for name in backend frontend; do
  docker pull -q "$IMAGES-$name:$TARGET" >/dev/null || fail "Couldn't download the new version. Nothing was changed."
done

status running "Restarting"
# Keep the running images under their version, so going back needs no download.
for name in backend frontend; do
  id=$(docker compose -p "$PROJECT" ps -q "$name" | head -1)
  [ -z "$id" ] || docker tag "$(docker inspect -f '{{.Image}}' "$id")" "$IMAGES-$name:$FROM_VERSION"
done
rm -rf "$BACK" && mv "$NEXT" "$BACK" || fail "Couldn't set aside a way back. Nothing was changed."
if grep -q '^ITBOX_VERSION=' .env 2>/dev/null; then
  sed -i "s/^ITBOX_VERSION=.*/ITBOX_VERSION=$TARGET/" .env
else
  # "latest" is what the setup files ask for, so a later "docker compose up" by
  # hand must find this version under that name, not the old one.
  for name in backend frontend; do docker tag "$IMAGES-$name:$TARGET" "$IMAGES-$name:latest"; done
fi
# From here the new files and images stay: the database may already be upgraded,
# and the old version can't run on it.
old="" kept=""
compose() { docker compose -p "$PROJECT" "$@"; }
help="To go back to $FROM_VERSION, run this on the server: cd $DIR && sudo ./scripts/undo-update.sh"
compose up -d --no-build || fail "The new version didn't start. $help"
compose up -d --no-build --no-deps --force-recreate nginx || fail "The web server didn't start. $help"

for _ in $(seq 1 "${WAIT_TRIES:-100}"); do
  if compose exec -T backend wget -q -O /dev/null http://localhost:8080/api/health 2>/dev/null; then
    status done "Updated to $TARGET"
    exit 0
  fi
  sleep 3
done
fail "The new version didn't answer. $help"

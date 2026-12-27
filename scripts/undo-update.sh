#!/usr/bin/env bash
# Goes back to the version that ran before the last update made from Settings:
# program, modules and database. Run it on the server with sudo:
#
#   sudo ./scripts/undo-update.sh
#
# Anything saved in the database since that update (users, settings, wiki, chat,
# tasks...) goes back too; a copy of it is kept first. Shared files are not
# touched.

# All in one function: going back replaces this very file.
main() {
  set -euo pipefail
  cd "$(dirname "$0")/.."
  local back=data/snapshots/before-update
  [ "$(id -u)" = 0 ] || { echo "Run it with sudo: sudo $0"; exit 1; }
  [ -f "$back/info" ] && [ -f "$back/database.dump" ] || { echo "There is no update to undo."; exit 1; }
  local FROM_VERSION FROM_COMMIT owner id
  . "$back/info"
  owner=$(stat -c %u:%g .)

  echo "This goes back to version $FROM_VERSION, as it was on $(date -r "$back/info" '+%Y-%m-%d %H:%M')."
  echo "Changes made in the panel, wiki, chat and tasks since then will be undone."
  if [ "${1:-}" != --yes ]; then
    local answer
    read -r -p "Type yes to continue: " answer
    [ "$answer" = yes ] || { echo "Nothing was changed."; exit 0; }
  fi

  psql() { docker compose exec -T postgres psql -q -v ON_ERROR_STOP=1 -U itplatform -d postgres "$@"; }
  git_() { git -c safe.directory="$PWD" -c core.hooksPath=/dev/null "$@"; }

  echo "Stopping..."
  docker compose stop backend
  for id in $(docker ps --format '{{.Label "com.docker.compose.project"}}' | grep '^itp-' | sort -u || true); do
    docker ps -q --filter "label=com.docker.compose.project=$id" | xargs -r docker stop >/dev/null
  done
  docker compose up -d --wait postgres

  echo "Keeping a copy of the current database..."
  docker compose exec -T postgres pg_dump -Fc --no-owner -U itplatform itplatform > "$back/after-update.dump"

  echo "Restoring the database..."
  # Into a new database first: if that fails, the current one is still there.
  psql -c 'DROP DATABASE IF EXISTS itplatform_back WITH (FORCE)'
  psql -c 'CREATE DATABASE itplatform_back'
  docker compose exec -T postgres pg_restore --no-owner --exit-on-error --single-transaction \
    -U itplatform -d itplatform_back < "$back/database.dump"
  psql -c 'DROP DATABASE itplatform WITH (FORCE)'
  psql -c 'ALTER DATABASE itplatform_back RENAME TO itplatform'

  echo "Putting the old files back..."
  # git won't go back over module folders that differ from it, so they are
  # reset first and then replaced by the ones saved before the update.
  git_ checkout -q HEAD -- modules
  git_ clean -qfd -- modules
  git_ reset -q --keep "$FROM_COMMIT"
  rm -rf modules
  cp -a "$back/modules" modules
  find data/modules -mindepth 1 -maxdepth 1 -type d -exec rm -rf {} +
  cp -a "$back/rendered/." data/modules/
  chown -R "$owner" modules .git
  if grep -q '^ITBOX_VERSION=' .env; then
    sed -i "s/^ITBOX_VERSION=.*/ITBOX_VERSION=$FROM_VERSION/" .env
  else
    echo "ITBOX_VERSION=$FROM_VERSION" >> .env
  fi

  rm -f data/snapshots/update-status.json
  echo "Starting version $FROM_VERSION..."
  docker compose up -d --no-build
  docker compose up -d --no-build --no-deps --force-recreate nginx
  # From inside the platform's own image, where the module folders are at the
  # paths their setup expects.
  while read -r id; do
    [ -n "$id" ] || continue
    docker compose exec -T backend sh -c "cd /app/data/modules/${id#itp-} && docker compose -p $id up -d" ||
      echo "Couldn't start ${id#itp-}; start it from the panel."
  done < "$back/running"
  echo "Done. This server is on $FROM_VERSION again."
}

main "$@"
exit

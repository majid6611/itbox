# ITBox support receiver

The vendor-side service that licensed ITBox installs report to
(`https://itboxmonitor.yycit.net`). Go, one SQLite file, one container.

## Run the tests

    docker run --rm -v "$PWD":/src -w /src golang:1.25-alpine go test ./...
    test/run.sh        # dashboard in a real browser (needs the Playwright image)

## Alerts

Set `ALERT_WEBHOOK_URL` in the receiver's environment to a Slack or Discord
webhook, or to a Telegram bot link:
`https://api.telegram.org/bot<TOKEN>/sendMessage?chat_id=<CHAT_ID>` (create the
bot with @BotFather, send it a message, then read the chat id from
`/bot<TOKEN>/getUpdates`). It then gets one message when a client turns **bad** or **offline**
and one when it is healthy again. Nothing repeats while a client stays down,
warnings do not alert, and switching alerts on does not announce clients that
are already down. A message that cannot be delivered is retried the next
minute. The Licences tab has a "Send a test alert" button.

## Backups

The database holds customer logs, so it is backed up two ways:

1. **On the server, automatically.** The receiver writes an integrity-checked
   snapshot to `/data/backups` once a day and keeps the newest 14. It is a
   consistent copy taken while the service runs. A failure is logged as
   `BACKUP FAILED`.
2. **Off the server, by you.** A copy on the same disk does not survive losing
   the machine. From a machine you control:

       SUPPORT_HOST=user@server support/scripts/pull-backup.sh

   It takes a fresh snapshot, copies it, verifies its checksum and keeps the
   newest 30 locally. For a laptop that is not always on, run it hourly from
   cron with `ONLY_IF_OLDER_HOURS=20`: it does nothing while the newest local
   copy is fresh and catches up when the machine is back.

A manual snapshot on the server: `docker exec <container> server backup`.

## Restore

Stop the receiver, put the backup in place as the database, start it:

    docker compose stop
    docker run --rm -v itbox-support_data:/data -v "$PWD":/in alpine \
      sh -c 'cp /in/support-YYYYMMDD-HHMMSS.db /data/support.db && rm -f /data/support.db-wal /data/support.db-shm && chown -R 10001 /data'
    docker compose start

Licence keys are stored only as hashes, so restored licences keep working with
the keys customers already have. Reports sent while the receiver was down are
re-sent by the platforms on their next cycle.

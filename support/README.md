# ITBox support receiver

The vendor-side service that licensed ITBox installs report to
(`https://itboxmonitor.yycit.net`). Go, one SQLite file, one container.

## Run the tests

    docker run --rm -v "$PWD":/src -w /src golang:1.26-alpine go test ./...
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

## Support access (sessions)

A client's admin can let support into their box for a while (design:
`SUPPORT_ACCESS_PLAN.md`). The receiver keeps the sessions:

- The box (licence key + `X-Install-Id`, and it must be the licence's live
  install) calls `POST /api/access/open` and gets a one-time **code**, a tunnel
  login and port for the relay, and a per-session public key. It polls
  `GET /api/access` and closes with `POST /api/access/close`.
- Support enters the code (`POST /admin/api/access/claim`) and gets the
  session's private key and port. A code works once and only for 15 minutes.
  Five wrong codes in a minute pause claiming.
- A session lasts 2 hours, one per licence (opening again replaces it), at most
  one per minute and 10 a day. Revoking the licence ends it. When a session
  ends its secrets are wiped; the row stays as the record of who was let in.
- The relay fetches the live tunnel logins from `GET /relay/api/tunnels` with
  `Authorization: Bearer $RELAY_TOKEN`. With `RELAY_TOKEN` unset the route is off.

### The relay

`cmd/relay` (image from `Dockerfile.relay`, includes chisel) runs next to the
receiver. Every 5 seconds it asks the receiver for the live sessions and runs
**one chisel server per session**, so a tunnel exists exactly as long as its
session: the process is killed when the session ends or its time is up, even if
the receiver cannot be reached. A session's login may open one reverse port, its
own (20001-20020), and nothing else.

Run it with the same `RELAY_TOKEN` as the receiver (20+ characters, in the
receiver's `.env`, never in the repo):

```yaml
  relay:
    image: itbox-support-relay
    restart: unless-stopped
    mem_limit: 48m
    environment:
      RECEIVER_URL: http://itbox-support:8095
      RELAY_TOKEN: ${RELAY_TOKEN}
    ports:                       # tunnel ports: loopback only, never public
      - "127.0.0.1:20001-20020:20001-20020"
```

nginx forwards boxes' WebSocket connections on the receiver's hostname
(port 443 for the client, so strict firewalls let it through) to the relay:

```nginx
    location ~ "^/tunnel/2(?<rest>\d{4})$" {
        resolver 127.0.0.11 valid=5s;   # Docker's DNS, so the relay can restart
        proxy_pass http://relay:3$rest;  # tunnel port 2NNNN -> chisel on 3NNNN
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_read_timeout 3600s;
    }
```

Support reaches a box through the host's loopback, so tunnel ports are not
exposed: `ssh -J <you>@<relay host> -i session.key -p <port> -o UserKnownHostsFile=/dev/null -o StrictHostKeyChecking=no -o LogLevel=ERROR sup@127.0.0.1`
(each session's helper has a new host key and tunnel ports are reused, so the loopback hop
isn't pinned; the jump host still is).
`test/relay.sh` runs the whole path with throwaway containers.

Set `SUPPORT_SSH_JUMP` (for example `ubuntu@<relay host>`) on the receiver so the
dashboard's connect command has the right jump host. Support opens the
dashboard's **Support access** tab, enters the client's code, downloads the key
and runs the command shown.

## Support tickets

A licensed client's admin can open a ticket from ITBox (Settings → Support
tickets). It needs a valid licence key; the receiver checks it again. The
dashboard's **Tickets** tab lists them (the count in the tab is how many wait on
support). Support replies there, and can close or reopen a ticket; the client
sees the answers in ITBox (it checks every 30 seconds). A client reply on a
closed ticket reopens it.

- A new ticket can attach the client's diagnostic file (sent along when the box is
  asked to); it shows as a download link in the ticket.
- Limits: 5 new tickets per licence per hour, 120 characters of subject, 5000 of
  text. Clients only ever see their own licence's tickets.
- The alert channel (Telegram/webhook) gets a message for every new ticket and
  every client reply.

## Billing: invoices and Stripe payments

Support issues invoices to a licence from the dashboard's **Billing** tab. The
client's admin sees them in ITBox (Settings → Billing) and pays with **Pay now**,
which opens a Stripe Checkout page. The dashboard lists every invoice and every
payment; **Mark paid** records one that came another way (e-transfer, cheque).

- Amounts are whole cents in one currency (`INVOICE_CURRENCY`, default `cad`),
  with tax added at `INVOICE_TAX_PERCENT` (default 5, GST) unless a form says
  otherwise. Numbers run `INV-<year>-<nnnn>`.
- A client can only see and pay its own invoices. The amount sent to Stripe is
  the invoice's total from the database; the client chooses nothing but which
  of its open invoices to pay.
- **An online payment is believed only through Stripe's signed webhook**, and
  only if its amount and currency equal the invoice's. Anything else is
  recorded as a payment with a note, leaves the invoice open, and sends an alert
  ("CHECK A PAYMENT"). Money is never dropped: a second payment, or one on a
  voided invoice, is recorded with a note. Stripe repeating an event does not
  record it twice (one payment per checkout session).
- When a payment arrives, the alert channel (Telegram, see Alerts) gets a message.
- Without a Stripe key everything else works. Clients see "To pay, contact
  support@yycit.net" and support marks invoices paid by hand.

### Turning on Stripe (in `~/itbox-support/.env` on the box)

1. In Stripe (test mode first): Developers → API keys → copy the **secret key**
   (`sk_test_...`, later `sk_live_...`).
2. Developers → Webhooks → Add endpoint:
   `https://itboxmonitor.yycit.net/api/stripe/webhook`, events
   `checkout.session.completed` and `checkout.session.async_payment_succeeded`.
   Copy its **signing secret** (`whsec_...`).
3. Put both in `.env`, then `docker compose up -d itbox-support`:

```
STRIPE_SECRET_KEY=sk_test_...
STRIPE_WEBHOOK_SECRET=whsec_...
# optional: PUBLIC_URL=https://itboxmonitor.yycit.net  INVOICE_CURRENCY=cad  INVOICE_TAX_PERCENT=5
```

4. The **Billing** tab's "Online payments" tile turns to *Stripe on*. Create a
   test invoice and pay it with Stripe's test card `4242 4242 4242 4242`.
   Keys never go in the repository.

Tests: `go test ./...` here uses a fake Stripe server and real signature checks;
`test/run.sh` drives the Billing tab in a browser.

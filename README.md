# ITBOX

Self-hosted, web-based, dockerized IT platform for small companies. Services
(VPN, LDAP, fileshare, S3, wiki, chat, video calls, call transcripts,
office phone system, calendar, task boards, remote power management) are installed as independent modules
from a built-in Module Store, so a company only runs what it needs. The
phone system can also run on a [second server](#second-servers), managed from
the same panel.

## Installation

For a real deployment (a fresh Ubuntu/Debian server, or your own machine):

```sh
git clone https://github.com/majid6611/itbox.git
cd itbox
./install.sh
```

`install.sh` installs Docker if it isn't already there, asks for the
admin account (email + a password, entered twice and hidden), the
domain this deployment is reached at (`localhost` is fine for trying it
out — no setup needed, `*.localhost` resolves to your own machine
automatically) and the default language of the web pages (see
"Languages"), then starts everything. That's the whole install — no
manual `.env` editing, no compiler, nothing else to configure first.

Safe to re-run: if `.env` already exists, it's left alone by default, so
running `./install.sh` again on an already-set-up machine just
(re)starts the platform.

Once it's up, open the domain you gave it and log in with the admin
account you just set — then use the Module Store to turn on whatever the
company actually needs (Identity/LDAP is required by almost everything
else, so that's a good first install).

## Stack

- Backend: Go (Huma v2 + chi), talks to the Docker Engine via the `docker`
  CLI (shelled out from inside the backend container, socket-mounted).
- Frontend: Vue 3 + TypeScript.
- Database: one PostgreSQL for the platform's own state (admin users,
  sessions, which modules are installed and their config) and for the tables
  of modules that need it, each behind its own limited login (see
  [Database access](#database-access)).
- Edge proxy: nginx — see "Routing" below. The backend owns routing: it
  writes/removes per-module vhost files into a shared conf.d directory and
  tells nginx to reload, so modules become reachable at their own
  hostname on install without any manual proxy config.
- Second servers: the backend drives their Docker over SSH, inside a WireGuard
  link kept by the `link` service (see [Second servers](#second-servers)).

## Running (development)

For working on the platform itself, rather than installing it — builds
from source instead of using `install.sh`'s Docker-only path:

```sh
cp .env.example .env   # fill in real secrets, set BASE_DOMAIN
docker compose up --build
```

Frontend: http://localhost (Host header `localhost`, routed through the edge nginx)
Backend health check: http://localhost/api/health

The platform serves the standard ports 80 (HTTP) and 443 (HTTPS), so nothing
else on the machine may use them. The development stack
(`docker-compose.dev.yaml`) serves HTTP on 8000 instead, since port 80 is
often taken on a development machine.

For local development with hot reload:

```sh
docker compose -f docker-compose.yaml -f docker-compose.dev.yaml up --build
```

Dev mode talks to the Vite dev server directly at http://localhost:5173
(bypassing the edge nginx, to avoid routing HMR websockets through it);
the edge nginx still runs and will route to any installed module normally.

The `link` service for second servers is off in the development stack. To work
on it, run the built stack (`docker compose up --build`), which includes it.

## Module system

Each module lives under `modules/<id>/` as:

- `manifest.yaml` — metadata, a `config_schema` that drives the dynamic
  install form in the frontend, and optional `soft_dependencies` on other
  modules (e.g. VPN offering SSO if the identity module is installed).
  A module with no `compose_file` is a catalog stub ("coming soon").
  `remote: true` lets it be installed on a second server; set it only after
  trying the module there, and only for one with no hostnames of its own
  (`routes`) and no `requires`.
- `docker-compose.yaml` — the module's stack. `${VAR}` placeholders are
  filled from the resolved config at install time.

A `config_schema` field with `type: secret` and no `default` is
auto-generated (32 random bytes, hex-encoded) at install time instead of
being asked for — for things like internal RPC/admin tokens a non-IT user
shouldn't have to invent. Add `hidden: true` to also keep it out of the
install form entirely (the frontend never renders it); omit `hidden` for
secrets the user might reasonably want to see/set, like an S3 access key
(see `modules/s3-storage/manifest.yaml` for both cases).

On install, the backend copies the module's compose file plus a generated
`.env` into `data/modules/<id>/` and runs `docker compose up -d` against it
under project name `itp-<id>`. Disable/uninstall run `docker compose down`
(named volumes are preserved; only the rendered compose/.env is removed on
uninstall). See `internal/modules/lifecycle.go` and `internal/docker/`.

**Constraint on module compose files:** the backend runs `docker compose`
from inside its own container against the *host's* Docker socket
(docker-outside-of-docker). Relative bind-mount paths in a module's
`docker-compose.yaml` will not resolve correctly this way — **use named
Docker volumes for module data**, not host bind mounts.

**Modules that ship their own code are built from source.** Their compose
file has `build: ${MODULE_DIR}/service` (the platform fills in where the
module's files are and its version), and the image is tagged with the
module's version, e.g. `it-wiki:1.0.0`. Installing or updating a module
therefore compiles it on the host, which takes a few minutes the first
time; the previous version's image stays behind so an update can roll back.
**Bump `version` in the module's `manifest.yaml` whenever its code changes**
— an unchanged version reuses the already-built image.

### Database access

All modules share the platform's one PostgreSQL, but each signs in with its own
login (`itm_<module>`) that can read and write only what its manifest lists:

```yaml
needs_database: true
database:
  tables: [chat_messages]        # its own: read and write
  read: [transcripts]            # another module's: read
  append: [chat_messages]        # another module's: read and add
  settings: [ldap-openldap]      # modules whose settings it may read
  alert_webhook: true
```

- A login can create, change or drop nothing. **The platform applies the
  module's migrations** (from `service/internal/dbx/migrations`) before
  starting it.
- Every login can check a session token (through database functions, so it
  cannot read the session tables), see which users are disabled, and write to
  the system log.
- Permissions are set again after installs, updates, restores and at start.
  Passwords are derived from the platform's database password, so there is
  nothing to configure or back up.
- A new table must be added to `tables`. `go test ./internal/moduledb` checks
  every module's SQL statements against its own login.
- A module version without a `database:` block keeps the platform's login, so
  rolling back keeps working. **Update the platform before publishing module
  versions that have the block**: an older platform lacks the functions they use.

Not covered: modules that look people up still receive the directory password,
and all modules share one Docker network. Design:
`docs/superpowers/specs/2026-12-28-module-db-logins-design.md`.

## Routing

The edge nginx (`docker-compose.yaml`, container `itplatform-nginx`) is the
single entrypoint (host ports 80 and 443; 8000 → 80 in the dev stack). Unlike a
label-discovery proxy, it doesn't know about modules on its own — the
**backend owns routing**:

1. A module's manifest declares zero or more `routes: [{ name, service,
   port }]` — the compose service name and container port to expose for
   each. `name` is optional: the primary route (no name, or the first one
   in a module with just one) is published at `<module-id>.${BASE_DOMAIN}`;
   any additional named route at `<name>.<module-id>.${BASE_DOMAIN}` (e.g.
   `modules/s3-storage/manifest.yaml` routes both its web console at
   `s3-storage.${BASE_DOMAIN}` and its raw S3 API at
   `api.s3-storage.${BASE_DOMAIN}`). Modules with no web UI declare none.
2. Every routed service still needs to be reachable over the network —
   attach it to the external `it-platform-edge` network (see
   `modules/s3-storage/docker-compose.yaml`).
3. On install/enable, the backend (`internal/proxy`) writes one small
   nginx server block per route into a conf.d directory shared
   (bind-mounted) with the nginx container, pointing at the module's
   container by `docker compose`'s deterministic naming
   (`itp-<module-id>-<service>-1:<port>`), then runs
   `docker exec itplatform-nginx nginx -s reload` once. Disable/uninstall
   delete all of that module's vhost files and reload again.

The `/api/modules` response includes a `links` map (module id -> `[{name,
hostname}]`) so the frontend can render clickable links for each running
module's routes without re-deriving the hostname convention itself — see
`ModuleStore.vue`.

The main platform UI is served by a static template
(`nginx/templates/default.conf.template`, using nginx's built-in
envsubst-on-start) at the bare `${BASE_DOMAIN}` — its own nginx still
proxies `/api` to the backend internally, unchanged.

HTTPS is an optional mode, see "HTTPS" below.

Modules currently in the catalog:

| id | status |
|---|---|
| `s3-storage` | implemented — S3-compatible object storage (Garage + web console) |
| `fileshare-webdav` | implemented — network file share (WebDAV), mounts as a drive in Explorer/Finder |
| `ldap-openldap` | implemented — company directory (OpenLDAP), managed from our own Users panel |
| `vpn-netbird` | implemented — self-hosted WireGuard mesh VPN (Netbird); optionally lets VPN users reach the whole office network |
| `wiki` | implemented — feature module, employee wiki with revision history and per-page permissions |
| `chat` | implemented — feature module, live group/DM chat with file sharing and presence |
| `video-jitsi` | implemented — feature module, self-hosted video calls (Jitsi Meet), linkable from chat |
| `tasks` | implemented — task boards for small teams: columns, cards with an assignee and due date, drag and drop (needs `ldap-openldap`; see [Tasks](#tasks)) |
| `meeting-transcripts` | implemented — turns a video call into text with who said it, on this server (needs `video-jitsi`; English only; see [Meeting transcripts](#meeting-transcripts)) |
| `compute-mesh` | implemented — remote power control (Intel AMT: on/off/cycle) via a self-hosted MeshCentral engine behind our own UI |
| `calendar-radicale` | implemented — feature module, shared company calendar + a personal one per employee, via a self-hosted Radicale (CalDAV) engine; also subscribable from native calendar apps |
| `contacts-radicale` | implemented — feature module, shared company address book + a personal one per employee, via a self-hosted Radicale (CardDAV) engine; searchable on the Contacts page and also addable to phone and desktop contacts apps. Edits made in the portal keep everything else a phone put on a card |
| `assets` | implemented — admin-only Equipment list (our own small service on the shared Postgres): who has which laptop, phone or printer, serial numbers, and warranty end dates with ended/soon-ending ones flagged |
| `network-devices` | implemented — watches the office LAN (arp-scan in a host-network container, handing results to the web half through a file) and lists every device that has connected; unapproved ones show as New and alert after ten minutes |
| `voip` | implemented — feature module, office phone system (Asterisk): extensions, a main number that rings a group, one SIP outside line, voicemail, call log — all managed from our own panel; employees get their phone setup + a directory in the portal |
| `office` | implemented — edit Word, Excel and PowerPoint files from the portal Files page, together, via ONLYOFFICE (needs `fileshare-webdav`); saved back to the share once a minute |
| `email` | implemented — read and send company email bought from an outside provider (Migadu, Zoho Mail, Atriomail or any IMAP/SMTP one) (needs `ldap-openldap`; see [Email](#email)). Not yet tried against a real provider account, so it is **hidden** from the Module Store (`hidden: true` in its manifest) |

**Why Garage, not MinIO:** MinIO was the original pick, but its
community edition's web console was stripped out in mid-2025 and the
whole project went source-only, then archived in April 2026 — no more
releases, patches, or official images. Garage (Deuxfleurs) is the actively
maintained replacement, paired with the third-party `garage-webui` for
the admin console.

**Why OpenLDAP, not Authentik:** Authentik was the original pick but is a
full-featured enterprise IdP (its own Postgres + worker process, a ~2GB
image, a deep admin UI) — a lot of moving parts for "create a user, put
them in a group, reset a password." OpenLDAP has *no* web UI of its own;
the backend talks to it directly over the LDAP protocol
(`internal/directory`, using `go-ldap/ldap`), and the platform's own Users
panel is the only UI — consistent with this project's rule that
third-party admin UIs get replaced with ones we build ourselves, services
get installed as-is. Image: `vegardit/openldap` — the once-dominant
`osixia/openldap` has been unmaintained since 2021 and Bitnami's is now
paywalled (same pattern as the MinIO situation above).

## Second servers

A module can run on a second machine on the office network while it is still
installed, watched, backed up and updated from the one panel. Today that is the
Phone System (`remote: true` in its manifest).

**Adding one.** *Servers → Add server*, give it a name, and run the command
ITBox shows on a fresh Ubuntu or Debian machine. The code in it works once, for
15 minutes. The command installs Docker and WireGuard, links the two machines
and lets ITBox manage the new one. Then choose it under **Run on** when
installing the module.

**Where things live.** There is still one database, on the main server. The
second server holds only the module's own files (for Phone: voicemail,
greetings, call log). Phones register to the second server's address. Calls
keep working while the main server is off; the panel does not.

**What can reach what.**

- The two machines talk over WireGuard (UDP 51871, both ways). The main server
  uses `10.77.0.1`, second servers `10.77.0.2` and up.
- The `link` service passes a second server's database connections on to
  Postgres, and only for the logins of modules installed on it. The platform's
  own login is refused.
- ITBox has full control of a second server (SSH, over the link only). A second
  server has no way to control ITBox.

**Good to know.**

- Both machines need a fixed address on the same office network.
- The join command trusts the office network when the panel is on plain HTTP:
  someone listening there could use the code first. Turn on HTTPS to close that.
- To move a module, uninstall it and install it on the other server. Its files
  stay on the old one.
- A server that died can still be let go: uninstall its modules, then remove it.
- The link's keys (`data/link/`) are not part of backups. After restoring onto
  new hardware, press **New join command** for each second server, run it
  there, and restore again.

## VPN and the office network

The platform's own always-on NetBird peer, the **internal gateway**
(`internal-gateway` in `docker-compose.yaml`), is what VPN users' traffic
is routed through. It advertises:

- **Always:** nginx's fixed edge address (`10.201.28.2/32`) — how
  "private" modules are reached over the VPN. (Private modules are also
  served at their normal hostname on the office network: the vhost only
  admits private and VPN source addresses and refuses the internet. So
  "private" means "not on the internet", not "VPN required".)
- **Optionally:** the office LAN (e.g. `192.168.1.0/24`), when an admin
  turns on "VPN users can reach the office network" on the VPN page. The
  subnet is auto-detected from the host's routing table and must be a
  private range. With it on, a remote laptop or phone reaches office
  computers, printers, file shares and the phone system as if it were
  plugged in at the office. Off by default — with it off, VPN users reach
  only other VPN devices and the platform's own private modules.

Both routes are owned by `syncGatewayRoutes` (`internal/api/gateway.go`),
which converges NetBird's routes to what they should be at VPN install,
at **every backend start**, and on each settings save — so a route left
pointing at an old address (e.g. after the edge subnet changed) is
repaired automatically rather than staying broken.

Note: NetBird's default access policy lets every VPN device reach every
other one, so the office-network setting applies to all VPN users alike.

## Phone system (voip)

Two containers: **Asterisk** (the engine — Asterisk 20 LTS from Alpine's
own package, only the ~60 modules it uses loaded, ~5 MiB RAM idle) and
our own **voip** service, which stores extensions/settings in the shared
Postgres, generates Asterisk's config files into a shared volume, and
reloads Asterisk over its manager port (AMI). Admins manage it at `/voip`;
employees see their own phone setup and a company directory at
`/portal/phone`.

What callers dial: an extension (e.g. `101`) for a colleague, `0` for the
main number (rings everyone ticked for it, then a shared mailbox), `9` +
number for an outside call (needs a SIP provider configured), `*97` for
their voicemail, `*98` for the main mailbox, `*43` for an echo test.

Things to know when deploying it:

- **Ports:** Asterisk runs on the host's network (`network_mode: host`),
  so UDP **5060** (SIP) and **20000–20999** (audio) must be free on the
  server. Host networking is deliberate — behind Docker's NAT, SIP
  advertises the container's internal address and calls connect with no
  audio.
- **It binds to the server's LAN IP**, detected at container start, not
  `0.0.0.0`. The host sits on several networks (LAN + Docker bridges) and
  a `0.0.0.0` UDP socket answers from whichever address the route picks —
  VPN phones then got replies from the Docker-bridge address, which the
  VPN gateway's NAT drops. Consequence: **give the server a fixed LAN IP**
  (a DHCP reservation on the router); if its IP changes, restart the voip
  module. `SERVER_IP` can be set explicitly on the asterisk container if
  detection picks the wrong interface.
- **Phones outside the office** work over the VPN once "VPN users can
  reach the office network" is on (see above) — they register to the same
  LAN IP as office phones.
- **Security:** extensions may only register from private and VPN address
  ranges, passwords are generated (32 hex chars), and international
  outside calls are blocked unless an admin allows them.

**Why Asterisk, not FreePBX:** FreePBX is a heavy PHP admin UI layered on
Asterisk — exactly the kind of third-party admin UI this project replaces
with its own. Plain Asterisk with generated config files is lighter and
keeps our panel the only UI. FreeSWITCH was heavier and more complex for
5–50 users; Kamailio/OpenSIPS are SIP proxies, not PBXs (no voicemail or
call logic).

### Phone menu ("press 1 for IT")

One level, no sub-menus. Outside callers hear a recorded greeting and press
a key; each key (1–9) rings one or more extensions together, and falls back
to that person's voicemail (or the shared one for a group). Pressing `0`, a
key that isn't on the menu twice, or nothing, rings the main number. Staff
dialing `0` skip the menu; dialing `*50` plays it, so an admin can hear what
callers hear.

The greeting is either uploaded in the panel (any mp3/m4a/wav/ogg/flac; the
voip service converts it with ffmpeg to the 8 kHz mono WAV Asterisk plays) or
recorded by phone: the admin picks one extension and dials `*99` from it (only
that extension may — Asterisk checks which account the phone logged in as).
It lives on the `asterisk_sounds` volume, which is part of the platform
backup. Menu keys and settings are stored in `voip_ivr_options` and
`voip_settings`; `pbx.Render` turns them into the `[itp-ivr]` dialplan.

## Testing with real phones

`scripts/test-voip.sh [url] [admin-email] [admin-password]` registers two
softphones (baresip, in a container), calls between them, checks audio flows
both ways, that a wrong password is refused and that an unanswered call lands
in voicemail, then removes its test extensions. About a minute; run it on the
server or on a machine on the same network as the phone system.

## HTTPS

Off by default (plain HTTP works on a trusted office network). Switch it with
`POST /api/settings` `{"https": true}` (Settings screen). Turning it on:

- creates the platform's own **certificate authority** (once; kept in the
  database, so it is in every backup and survives a restore) and issues a
  certificate from it for the platform's address and for every module's
  address (700 days, renewed at each backend start — Apple devices reject
  longer);
- makes nginx listen on 443 with those certificates and send plain HTTP to
  HTTPS — except `/api/ca.crt`, which stays reachable over HTTP;
- session cookies become `Secure`.

Devices must trust the authority once, or browsers warn: download
`/api/ca.crt` and install it (the file is public; nothing secret is in it).
Without HTTPS, browsers also refuse camera/microphone for video calls on any
address other than `localhost` — video-jitsi therefore always has its own
HTTPS listener.

### Where the certificate comes from

`PUT /api/settings/certificate` (Settings → Connection, once HTTPS is on)
picks the source; all four feed the same nginx config:

| `mode` | What it is | Needs |
|---|---|---|
| `local` | the platform's own authority (default) | each device installs `/api/ca.crt` once |
| `upload` | a certificate + key you paste (must cover the platform address and every module address, or be a wildcard) | — |
| `acme-dns` | Let's Encrypt via DNS challenge: one certificate with `*.domain` (and `*.<module>.domain` for modules with named sub-addresses) | a real domain, an API key from its DNS provider (Cloudflare, Route 53, DigitalOcean, DuckDNS); **no open ports** |
| `acme-http` | Let's Encrypt via HTTP challenge, one name per installed module | a real domain resolving here, port 80 open from the internet |

Let's Encrypt modes get the first certificate while you click (so a wrong key
or closed port is reported immediately and nothing changes); renewal runs
daily and starts when a third of the lifetime is left. A failed renewal keeps
the current certificate and shows in the health report. Certificate, account
and DNS credentials are stored in the database (credentials are never sent
back to the browser). The challenge path `/.well-known/acme-challenge/` is
served over plain HTTP on every address.

Tests against a local Let's Encrypt-compatible server (Pebble):
`scripts/test-acme.sh`.

The main site's nginx config is rendered from a template when the nginx
container starts; the backend restarts nginx once itself if it finds an older
render without the `server/*.conf` include.

## Keeping it running

What the platform does on its own, and what it tells people:

- **Module recovery** runs at startup and five minutes after each pass
  finishes. It checks modules marked running, directory first, one at a time.
  It starts missing or stopped services, leaves completed setup jobs alone,
  and skips projects that are paused, restarting or still starting. Health
  check failures on running containers are reported for investigation.
  Use Disable in the admin panel to keep a module stopped. A manual Docker
  stop can be reversed by the next pass. The development stack sets
  `RECONCILE_MODULES=off` to opt out.
- **Shutdown** stops new HTTP requests and gives active requests up to
  25 seconds to finish. The backend has a 40-second Compose stop window.
  Background transfers receive a cancellation signal. Check backup history
  after restarting and repeat interrupted operations. Avoid planned restarts
  during full restores or module changes.
- **Transfers** share one slot per backend process. A second backup or
  restore receives HTTP 409 while the first is active, even after 12 hours.
  This deployment is designed for one backend instance.
- **What the screens show:** the Module Store and the employee portal show
  what the containers are doing now, not just the saved "should be running"
  status. A dead module shows as stopped (with Enable) and disappears from
  the portal.
- **Alerts:** set an alert address (Slack, Teams, Mattermost or Discord
  webhook) in Settings (`alert_webhook`). When a health check turns bad or
  warns, or recovers, one message is posted. Without one, the Dashboard and
  the system log are the only places a problem shows.
- **Backups:** on by default (daily) unless someone chose otherwise. The
  Dashboard turns red when the last backup is overdue, failed, or — with
  automatic backups off — older than a week. The default destination is the
  Backup Storage module *on the same server*; add an SFTP or AWS destination
  to survive losing the machine.
- **Encrypted backups:** files and their names are encrypted before they leave
  the server, with a backup key that ITBox creates. The Backup page shows it
  until you confirm you have saved it, and **no backup runs before that**,
  including after an update from a version without encryption. Keep the key
  somewhere other than the server: if both are lost, nobody can open the
  backups. The server itself holds the key, so this protects the backup
  storage, not a server someone has broken into. Everything is written under
  `encrypted/` at the destination. A backup made before encryption is left
  there unencrypted until you delete it (the `webdav`, `versions`, `platform`
  and `attachments` folders); after the first encrypted backup the Backup page
  no longer shows it or its older file versions. Over SFTP, file names longer
  than about 175 bytes are too long once encrypted and are reported as failed.
- **Opening a backup without ITBox:** with [rclone](https://rclone.org), and
  the key typed in capitals without dashes:

  ```sh
  export RCLONE_CONFIG_B_TYPE=crypt RCLONE_CONFIG_B_FILENAME_ENCODING=base64
  export RCLONE_CONFIG_B_REMOTE=/path/to/the/backup/encrypted
  export RCLONE_CONFIG_B_PASSWORD="$(rclone obscure YOURBACKUPKEY)"
  rclone copy b: ./decrypted
  ```
- **Module access by group:** on the Users page, **Access** sets which of
  Files (with office documents), Calendar, Contacts, Wiki, Chat, Tasks and
  Meeting transcripts each group may use. The server refuses the rest, in the
  portal, the desktop chat app, phone sync and the network drive; no login is
  removed, so ticking a box again works at once. Someone in several groups gets
  a module if any of them has it; someone in no group gets everything. Video
  calls are not covered, because guests join by link without signing in.
  Taking chat away restarts the Chat module, to cut off open windows.
- **Wiki and chat attachments** are copied to `attachments/` at the backup
  destination and put back by "Restore everything". A file deleted since the
  last backup stays in the backup. With the default destination this keeps a
  second copy on the same disk.
- **Older file versions:** when a file share backup finds a file changed, the
  copy it is about to replace is kept for 30 days. In Backup, **Versions** →
  **Restore a copy** puts it next to the current file, with the date in its
  name, so nothing is overwritten. Admin only. There is one version per backup
  run, not per save: with daily backups, work done since the last run has no
  earlier copy.
- **Admin password:** the admin can change it (`POST /api/auth/password`).
  While an admin still has a placeholder password (`change-me` and a few
  others) the Dashboard shows a red "Admin password" check.
- **Support file:** `GET /api/diagnostics` (admin) downloads one text file —
  versions, health, recent problems, log tails — with passwords/keys and email
  addresses masked. Look through it before sending it on. **Send to support**
  uploads the same file to the vendor.
- **Support access:** Settings → Support → *Let support connect*. For 2 hours
  the vendor's support team can open a shell on this server through a helper
  container that connects **out** to the vendor (nothing to open on your
  router). Only an admin can turn it on, it shows a code to read to support,
  it ends by itself or with *Stop*, a reboot ends it, and each use is in the
  audit log. Once someone uses the code, the card shows that technician's name
  and the log keeps it. While it is on, support can see logs and manage the server's
  containers. Needs a licence key.
- **Billing:** Settings → Billing lists the invoices the vendor has issued to
  this installation's licence, with a **Pay now** button that opens a secure
  Stripe payment page in a new tab. ITBox never sees card details; paid
  invoices update by themselves. Needs a licence key.
- **Limits:** every service sets a memory ceiling (`mem_limit`) and a log size
  cap, and restarts unless stopped. Every image is pinned to a version or
  digest. `go test ./internal/modules/` fails if a module's compose file
  breaks any of these.

To move a pinned image forward: pull the new one, copy its digest
(`docker image inspect <image> --format '{{index .RepoDigests 0}}'`) into the
compose file, bump the module's `version`, and test an install.

## Light and dark

Every person, admin or staff, can switch the pages between light and dark with
the button above **Log out**. It is saved on their account. The company colour
theme in Settings works with both.

## Languages

The web pages come in English (`en`), French (`fr`), Spanish (`es`) and Persian
(`fa`, laid out right to left, with Persian digits and dates).

**Choosing one**

- At install, `install.sh` asks for the default. It is stored as
  `DEFAULT_LANGUAGE` in `.env` (English if unset).
- The admin can change it for the whole company under **Settings → Company
  language**. This also changes the sign-in pages.
- Each person can pick their own: employees on their **Account** page, the
  admin in the **Language** box in Settings. Choosing "Company default" there
  goes back to following the company.

A person's own choice wins over the company language, which wins over
`DEFAULT_LANGUAGE`. The sign-in pages have no language menu: they show the
language last used in that browser, otherwise the company's.

**What stays English:** server error messages, the desktop chat app, alert
messages, phone voice prompts, calendar invitations, log and audit entries, and
the vendor-side support pages. In Persian the calendar keeps a Gregorian month
grid, and date pickers are the browser's own.

The French, Spanish and Persian texts have not been reviewed by native
speakers yet.

**Changing or adding texts**

- All texts are in `frontend/src/locales/<code>.json`. A new text needs an entry
  in all four files; `npm test` fails on a missing key or a placeholder or plural
  form that doesn't match. Write a literal `@` as `{'@'}`.
- Use `t()`, `tn()` (plurals) and the date, number and size helpers from
  `frontend/src/i18n`, not `toLocaleString`.
- Module names and descriptions are translated under `modules.<id>` in the
  locale files. A module without an entry shows the English text from its
  manifest.
- In CSS use `margin-inline-start`, `text-align: start` and the like, not left
  and right, so Persian lays out correctly. Put class `flip` on arrows that
  should mirror.

**Adding a language:** add it to `LANGUAGES` and `loaders` in
`frontend/src/i18n/index.ts`, add its locale file, and add its code to
`backend/internal/api/language.go` and the language question in `install.sh`.

## Sign-in and permissions

The dashboard and employee portal use separate seven-day sessions. Logging
out of one leaves the other signed in. Changing your own password keeps your
current session and revokes the others. An administrator resetting a user's
password signs that employee out everywhere that checks the shared session
table. Enable a disabled employee before resetting their password.

Chat, wiki, phone and portal requests check disabled accounts when validating
sessions. After updating the platform, update those modules too. Changes made
directly in LDAP do not automatically revoke sessions in PostgreSQL. Use the
Users panel for account lifecycle operations.

Full platform backups omit session rows. Restoring through the Backup panel
also ignores old session rows from previous archives. Sign in again after a
restore. Local safety snapshots are full database dumps and include sessions.

## Checks

- In `frontend/` with Node 24, run `npm ci`, `npm test` and `npm run build`.
  Install the Chromium test browser with `npx playwright install --with-deps chromium --only-shell`
  and run `npm run test:browser`. Playwright serves the latest build on
  `127.0.0.1:4173` and intercepts API calls with synthetic accounts.
  Rebuild after changing frontend code. These tests cover browser behavior.
  Use the integration and smoke checks below to exercise the actual services.

- Run `go vet ./...` and `go test -race -cover -v -count=1 ./...` in
  `backend/` and each of `modules/{wiki,chat,voip}/service`. The race
  detector requires a C compiler. Set `TEST_DATABASE_URL` to a disposable
  PostgreSQL 16 database for backend and module integration tests. Backend
  tests create and remove individual schemas, so the test role needs
  permission to create schemas, and to create roles for the module login
  tests. Module tests use temporary tables and schemas.
- Run `scripts/test-browser-live.sh --load` to measure portal API reads with
  10, 20 and 30 simultaneous employees in the disposable environment.
- Run `scripts/test-browser-live.sh` with Docker to exercise the built UI,
  Go server, PostgreSQL and OpenLDAP in Chromium. The script registers the
  Identity module in a fresh database, creates a group and employee through
  the UI, and checks login, session persistence and revocation. Vite proxies
  the API on private loopback. No host ports or Docker socket are exposed
  to the test services. The script removes test containers and volumes on exit.
- From `backend/`, run `TEST_DOCKER=1 go test -count=1 -v -run '^TestDockerFileRecovery$' ./internal/api`
  to exercise file recovery using rclone, an isolated Docker volume and
  temporary MinIO storage. No production credentials are needed.
- Run `scripts/test-resource-recovery.sh` with Linux Docker to exercise
  configuration writes on a 1 MiB temporary filesystem, a simulated
  128 MiB listing in a 64 MiB container, and backend recovery after SIGKILL
  with a disposable PostgreSQL instance. The test publishes no ports.
- Run `scripts/test-stateful-updates.sh` on a Linux Docker host with Compose.
  The test uses private Compose projects and loopback HTTP ports for WebDAV
  and Wiki. It recreates the services with new version labels and an unhealthy
  candidate using the same application images. It verifies file contents,
  revision history and rollback, then restores a dump into another database.
- Run `scripts/test-ldap.sh` with Go and Docker to exercise the admin and
  portal APIs against disposable OpenLDAP and PostgreSQL containers.
- Set `TEST_DOCKER=1` to include the container log, module recovery and
  PostgreSQL restore tests. They need Docker Compose and a running daemon.
  With `TEST_DATABASE_URL` also set, run
  `go test -count=1 -v -run '^TestDockerGateway$' ./internal/modules` from
  `backend/` to exercise installation, upgrade, failed update rollback,
  recovery and uninstall through Nginx. Run on the Docker host so the
  daemon can mount the temporary Nginx configuration directory. The test
  uses a private network and a disposable module with no published ports.
  Run `scripts/test-acme.sh` separately
  for the certificate tests. These integration tests skip without their
  respective environments.
- `scripts/smoke.sh [base-url]` — logs in and checks the running platform's
  basics. CI (`.github/workflows/ci.yml`) runs all of it, including a smoke
  run against the real compose stack, on every push.
- Release: pushing a `v*` tag publishes the backend and frontend images and
  each module's service image at the version in its manifest. Compose files
  pull those when they exist and build from source when they don't.

## Audit log

**Logs** in the admin panel shows who did what. Every request that changes
something (install a module, create a user, change a setting, ...) is recorded
automatically by one middleware (`backend/internal/api/audit.go`) — a new
endpoint is covered without anyone remembering to add a call. Sign-ins, failed
sign-ins and lockouts (admin and employee portal) are recorded by their own
handlers, with the name that was tried. Request bodies are never stored: they
carry passwords and keys.

- **Append-only.** The database refuses edits, and refuses deletes of anything
  younger than one year (`0017_audit_log.sql`). Entries older than a year are
  pruned daily.
- **Tamper-evident.** Each entry holds the hash of the one before it; "Check
  the log is intact" re-walks the chain and names the first entry that was
  changed or removed. This shows tampering; it can't prevent it by someone with
  full control of the server.
- **Restore never rewinds it.** `audit_log` is in `backupKeepTables`, so
  "Restore everything" leaves it alone (and it isn't part of the backup dump).
- Downloads (CSV) are recorded too.

Tests that need a real Postgres skip unless `TEST_DATABASE_URL` is set.

## System log

The **System** tab under Logs shows what the platform and its modules *did*
(as opposed to the audit log's who-did-what): a module went down or came back,
an install or update succeeded, failed or was rolled back, a backup finished or
failed, disk or backups turned bad, a backend error. Kept 90 days, CSV export.

- **Platform events** are written in-process (`internal/syslog`: `syslog.Info /
  Warn / Error(source, format, ...)`). A background watcher
  (`internal/api/watch.go`) re-checks the health list every minute and writes
  only *changes* — a module that stays down is one entry, not one a minute.
- **Modules report with a plain `INSERT`** into the shared database — no API
  to call, so it works while the core backend is down:

  ```sql
  INSERT INTO system_log (level, source, message) VALUES ('error', '<module id>', '...');
  ```

  `level` is `info`, `warn` or `error`. The Go modules (wiki, chat, voip) have
  `internal/dbx/systemlog.go` for this; it throttles identical messages to one
  a minute so a failure that repeats per request can't flood the table. Modules
  that are just third-party containers (WebDAV, Jitsi, ...) have no code to
  report with; the platform writes their install/update/health events itself.

**Module output** (third tab) shows the last lines a module's containers wrote
(`docker logs`, stdout and stderr merged by timestamp), with a download button.
Values that look like passwords, tokens or keys are masked
(`internal/api/modulelogs.go`) — a best-effort pattern match, so the page tells
people to look before sending. Reading it is recorded in the audit log.

**Log size.** Every service in `docker-compose.yaml` and each module's compose
file sets `logging: *logging` — 3 files of 10 MB per container — so a chatty
container can't fill the disk. New module compose files should do the same
(copy the `x-logging` block). An already-running container keeps its old limit
until it is recreated (a module update does that).

A licensed server's **monitoring report** (About; can be switched off) holds no
text filled in at run time: a log line is reported as its wording in the code,
with `…` where names, paths and error details go, and a line written by a module
is only counted as one from that module. Health checks that name devices or
quote an outside error are shortened the same way. When adding a log line, put
names and errors in the arguments, never in the format string. The **support
file** is different: a person sends it, and it holds recent logs as written,
with secrets and email addresses masked.

## Firewall

`install.sh` offers to install a host firewall (`scripts/firewall.nft`,
loaded at boot by `scripts/install-firewall.sh`). One rule: the office
network and the VPN are trusted; the internet can only reach the ports
remote users need — SSH, the web panel (80/443), the VPN (8090,
3478/udp) and video calls (10000/udp). Everything else, notably the phone
system's SIP and audio ports, answers to inside addresses only.

It needs two hooks because Docker bypasses a normal host firewall:
`input` guards services on the host's own network (Asterisk), `forward`
guards published container ports, judged by the port the client dialed
rather than the container's internal one. To open or close a port, edit
the two `public_*` sets in `firewall.nft` and re-run
`scripts/install-firewall.sh`. Remove it with
`sudo systemctl disable --now itbox-firewall`.

Caveat: an outside SIP trunk provider that dials *in* without our server
registering to it first (IP-authenticated) is blocked too — add its address
to `internal4`, or open 5060/udp and the RTP range, if a customer needs
that.

A cloud server also has its provider's own firewall (an AWS security group,
for example). Open TCP 80, 443 and 8090 and UDP 3478 and 10000 there; leave the
phone system closed. On AWS, Google Cloud and Azure the installer finds the
public address by itself and prints this list.

A second server's link (UDP 51871) comes from an office-network address, so it
needs no opening.

## File Share uploads

File Share 1.0.5 builds the pinned hacdias/webdav v5.15.0 source with an
ITBox change for single-directory volumes. Each PUT or PATCH writes to an
unnamed file on the destination filesystem. Readers see the previous version
until the complete replacement has been synced and published. A full disk
returns HTTP 507. Free space and retry from the original local copy.

Use Linux with `openat2`, `O_TMPFILE`, hard links and directory sync support
on the Docker data volume. Test the storage driver before deployment.
Unsupported storage can reject uploads. Keep room for the full replacement
alongside the original, even for a small range edit. Atomicity applies per
HTTP request. A client that first deletes the original or splits one upload
across multiple requests can still expose intermediate versions.

## File Share in the browser

Employees open **Files** in the portal and work with the company files without
connecting a drive: browse folders, search by file name, upload (button or
drag and drop, many files at once, whole folders too), download, make folders, rename and delete. **Connect as a
drive** is the second tab, with the Windows/Mac/Linux/phone guide.

- **Who sees what** is the same as on the drive: your own folder, your
  group's folder and `shared`. The browser never shows anyone else's, and a
  path outside those three answers "not found". The rule is one function
  (`webdavfs.Resolve`) used by every call, and a test compares it with the
  drive's rules (`rulesFor`) so the two can't drift apart.
- **Delete goes to a Trash**, not into thin air. Items stay 30 days (daily
  purge, `PurgeTrash`) and can be restored from the Trash view, to where they
  were if that folder still exists, otherwise into the person's own folder.
  The Trash lives in a hidden `/.trash` folder that drive users are denied
  access to. The folder *name* may still show at the top of a mounted drive;
  it can't be opened. Installs from before this feature get the deny rule
  when the backend starts (only if it is missing, since adding it restarts
  the File Share container once).
- **Search** matches names only (case-insensitive, up to 100 results) over
  the person's three folders, with a 30-second cache that any change made
  through the browser drops. Very large folders are read only partway and the
  page says so.
- **Drag and drop** works inside a folder (the top-level lists explain "open My
  files or a team folder first"). Dropped or picked folders (**Upload folder**
  button) keep their structure: sub-folders are created first, an existing
  folder is merged into, and one failing file doesn't stop the rest. Progress
  shows "Uploading 2 of 5", and a drop is capped at 1000 files. Empty folders
  come through drops only; the folder picker skips them.
- **Uploads** stream straight through to the file share and never overwrite:
  an existing name becomes `name (2).ext`. The limit is 4 GB per file (nginx
  `location = /api/portal/files/upload` and the backend's `maxUploadBytes`).
  The edge nginx change reaches an existing install when its nginx container
  is next recreated.
- Files are read and written with the File Share module's admin login, so the
  module has to be installed and running ("The file share isn't available
  right now" otherwise).

## Updating the platform

Settings → Updates shows when a newer release (a `vX.Y.Z` tag) exists. Update
backs up the database, then a helper container (`updater/`) fetches the release
into the install folder, downloads its images and restarts. It takes a minute
or two. Only releases are installed, never unreleased work from `main`.

It stops without changing anything if the images can't be downloaded, or if
setup files were edited or commits made on the server. Module folders that the
Module Store updated are kept unless the release has a newer version of them.
After the restart, installed modules whose files are now newer are updated too,
with the usual database and configuration backups.

There is no automatic way back once the new version has started, because it may
already have upgraded the database.

### Going back after a failed update

On the server, in the install folder:

```
sudo ./scripts/undo-update.sh
```

Use it too if the panel does not come back after an update. It asks for confirmation, then puts back the program, the modules and the
database as they were before the last update made from Settings. Changes made
in the panel, wiki, chat and tasks since then are undone (a copy of that newer
database is kept as `data/snapshots/before-update/after-update.dump`). Shared
files are not touched, and neither is data that modules keep in their own
volumes. `data/snapshots/before-update` holds passwords: keep it private.

An install older than this feature needs one last update by hand:
`git pull && docker compose pull && docker compose up -d`.

## Restoring a lost server

Install ITBox on the new server **under the same address** (`BASE_DOMAIN`):
staff devices, phones and the VPN know the server by it. Open Backup, enter the
same destination details, Save, choose **I already have a key** and enter your
backup key, then **Restore everything**. This needs a backup kept on another
machine (SFTP or AWS).

`scripts/full-restore/run.py` tests exactly this: every module is installed and
given data, backed up to an SFTP server, destroyed, restored onto an empty
server and compared, including a laptop that was on the VPN beforehand. It
needs about 6 GB of free memory and takes around 15 minutes. It also runs on
GitHub for every release (`.github/workflows/restore-test.yml`). A new module,
or new data in one, needs its `seed` and `facts` in
`scripts/full-restore/modules.py`, or the test doesn't cover it. AWS as a
destination is not covered.

## Upgrades and data safety

**Installs made before the wider internal network** (fewer than 20 addresses:
backups lose the database once about 13 modules are installed, and no further
module can be installed). After pulling the new code, run this once:

```
./scripts/widen-network.sh
```

The platform and its modules are down for a few minutes while it rebuilds the
network and containers. Data is in volumes and is not touched. Close open
documents first. A plain `docker compose up -d` changes nothing until then.

A version change must never delete customer data. Four rules enforce it:

- **Snapshot first.** Before applying any pending database migration (and
  before a module update that migrates the shared database, and before
  "Restore everything" replaces it), the platform saves a full `pg_dump` to
  `data/snapshots/` and refuses to continue if that fails. Each dump is loaded
  into a throwaway database straight away, and only kept if that works; module
  volume copies are read from start to end. The last 5 are
  kept. A dump is published only after pg_dump succeeds. Failed retries
  leave completed snapshots in place. To go back: `pg_restore --clean --if-exists --single-transaction`
  that file into the `postgres` container.
- **All or nothing.** Every migration runs in its own transaction.
- **No downgrades.** If the database was upgraded by a newer version, older
  code refuses to start instead of running against a schema it doesn't
  know. Restore a snapshot or install the newer version.
- **No destructive migrations by accident.** `go test ./internal/db/` fails
  on `DROP TABLE/COLUMN`, `TRUNCATE`, `DELETE FROM` or a column type change
  in any core or module migration, unless the file carries a
  `-- allow-destructive: <why no data is lost>` line. Prefer adding columns
  and tables; keep the old ones until a later version has stopped using them.

**Full restore** needs temporary free space on the Docker host for one
compressed database archive. The restore container reads the archive's
object list before applying it in a single transaction. It preserves the
live audit trigger and its function, audit history, backup runs and backup
settings. If a module's data transfer fails, its status becomes an error
and restore skips starting it. Resolve the transfer failure and repeat
the restore on a clean recovery host before using that module.

**Resource limits and recovery.** Keep the generated directories under
`data/modules/` for ITBox alone. Each contains `docker-compose.yaml` and
`.env`. ITBox stages both files before replacing the directory with a
Linux atomic rename. If additional files are present, move them to a safe
location outside that directory before retrying. A failed write preserves
the previous configuration. A forced stop may leave a private
`.render-*` staging directory containing credentials.

The backend has a 512 MiB Go memory target within its 768 MiB container
limit. Backup browsing rejects folder listings larger than 16 MiB to bound
memory use. The limit applies to the listing, irrespective of file sizes.
The full **Restore files** operation streams files independently.

**Module updates** validate the manifest ID, version and Compose file
before publishing a bundle. Existing module directories are exchanged
atomically using Linux renameat2 with RENAME_EXCHANGE. If the filesystem
does not support this operation the update fails before replacing the
old directory. Stopped modules stay stopped during updates and restores.

Before applying a live module update, the platform saves the current module
files under `data/snapshots/module-files` and copies the volumes listed in
the manifest’s `backup_volumes` under `data/snapshots/volumes`. Publishing a
volume archive requires hard-link support in the snapshot directory. A
missing declared volume or a failed snapshot stops the update. Modules
that use PostgreSQL also trigger a database dump.

**WebDAV update snapshots cover configuration only.** Back up shared files
separately using the file share backup feature before upgrading.

If the candidate fails its health checks, the platform restores the previous
module files and starts the previous version. The database and named volumes
retain their current contents so that writes made during the update survive.
Migrations must remain compatible with the previous version. If a faulty
release changes data, recovery from a snapshot is a separate manual step.

Never bump the pinned `postgres:16` image casually: a major Postgres
version can't open the previous version's data directory.

## Repo layout

```
backend/    Go control-plane API
frontend/   Vue 3 admin UI
modules/    module catalog (manifest + compose fragment per module)
data/       per-install rendered compose files and the link's keys (gitignored)
nginx/      edge nginx: static template (platform UI) + conf.d (module vhosts, gitignored)
```

## Employee Home page

Home shows what needs the person first — unread chats and today's calendar events — then what's new: the latest wiki pages they may read and the files changed most recently in their own, team and shared folders (`GET /api/portal/files/recent`). Each section only appears when its module is installed, and loads on its own, so one module being down never blanks the page. The module cards sit below as shortcuts.

## Chat

Besides direct messages, channels and private groups, chat supports: **@mentions** (typing `@` offers people; a mention counts as unread and notifies you even in a muted conversation), **mute** per conversation, conversations **sorted by latest activity**, **reactions** (👍 ❤️ 😂 🎉 😮 🙏), **images shown inline** (paste or drop one to send it), and **safe sending** — a message that can't be sent stays in the thread as "Not sent" with Retry/Discard, and a bar shows while the live connection is reconnecting. Mentions are not stored: the unread count looks for `@name` as its own word in unread messages.

The chat sidebar ends with a **Download for Windows / macOS / Linux** link for the desktop app (phones get "Get the desktop app"). A click asks GitHub for the newest `desktop-v…` release and downloads the installer matching the visitor's computer; if GitHub can't be reached (for example an office with no internet) it opens the releases page instead.

## Tasks

Any employee can make a board from **Tasks** and becomes its admin. Board
admins choose the members and add, rename, reorder and remove columns. Members
create cards, drag them, assign them and set due dates. Cards can be archived
and restored; only a board admin can delete one for good.

Other people's changes appear within about 5 seconds; if two people edit one
card, the second save is refused rather than overwriting the first. Removing
the module keeps the boards in the database.

A board is visible to its members only. The administrator sees which boards
exist and who runs them, and can give one a new admin or delete it, but cannot
read the cards.

Tested with 500 cards and 10 people; the service is limited to 64 MB
([results](docs/superpowers/plans/2026-12-26-tasks-module-results.md)). Not yet
tried on a real phone. There are no comments, attachments, labels or
notifications, and due dates do not show in the calendar.

## Meeting transcripts

Install **Meeting Transcripts** from the Module Store (it needs Video
Conferencing, which is updated to add the button).

1. In a call, the moderator chooses **More actions → Closed captions → Start
   closed captions**, then **Start recording**. Everyone in the call sees that
   it is being transcribed. No captions appear during the call.
2. After the call the server turns the audio into text. On a 4-core laptop this
   took about as long as the speech itself; waiting calls are done one at a
   time.
3. A call started from a chat conversation is posted back there, and that
   conversation's members can read it under **Transcripts**. Any other call is
   readable by the admin only. The admin can delete any transcript but cannot
   read the text of a group's call.

The audio is deleted once the text is made. If transcribing fails three times,
the audio is deleted after a week. Audio and text never leave the server, and
the speech model is inside the image, so only installing needs the internet.

Allow about 2.5 GB of disk and up to 2.75 GB of memory while a call is being
transcribed. Removing the module takes the button out of calls.

Limits: English only. Tried so far with computer-generated voices; a call
between two separate computers, accuracy on real voices and long meetings have
not been checked yet.

Video calls no longer ask an outside (Google) STUN server for the server's
address; callers are given `HOST_IP`.

## AI Assistant

An optional module (`modules/ai-assistant`) that runs a small language model on
the company's own server, with no graphics card. Nothing is sent outside; the
internet is only needed once, to download the chosen model.

- **Admin (`/ai`)** sees the server's memory, processor and disk, gets a
  recommended model and chooses one. Models that don't fit are greyed out.
- **Staff (`/portal/assistant`)** ask questions and get answers from the wiki
  pages they may read, with links to those pages.
- **Adding a contact by chat**: "add Sara from Acme, 403 555 0100" shows a
  card with **Save** and **Cancel** in the chat. Nothing is stored until Save,
  which uses the Contacts page's own route with the person's session. Phone
  numbers and emails are taken from the sentence by ordinary code, and a name the
  model gives is dropped unless it was typed.
- **Events and tasks by chat**: "meeting with Sara Friday at 3pm" or "remind me to order toner tomorrow" shows a card; it can be corrected there, and nothing is saved until Save. A reminder with a time goes to the calendar. Dates and times are read in English only.
- **Files** get an **Ask** button on PDF, Word (`.docx`) and text files: answers
  come from that file only, with the paragraphs it read and their page. The file
  is read with the person's own access each time. Only the parts that match the
  question are read, so it suits "what is the notice period?", not "find every
  risk". Scanned documents have no text and are not read.
- **Meeting transcripts** get a button for a draft summary that can be edited.
- **Groups** are switched on and off on the Users page, under Access.

It never reads wiki pages or transcripts from the database itself. It asks those
modules with the person's own session, so their permissions apply unchanged.

| Model | Download | Memory in use | Recommended from |
|---|---|---|---|
| Light (Qwen3.5 2B) | 2.7 GB | about 3 GB (measured) | 8 GB server |
| Standard (Qwen3.5 4B) | 3.4 GB | about 6 GB (estimate) | 16 GB, 8 threads |
| Better (Qwen3.5 9B) | 6.6 GB | about 11 GB (estimate) | 32 GB, 16 threads |

On a 4-core Ryzen 3 5300U the light model answered from the wiki in 4–10 s,
summarised a short meeting in about 20 s and a long one in about 80 s. It does
make mistakes, above all about who was to do what in a meeting, which is why
answers link their sources and summaries are marked as drafts.

The engine image holds only Ollama's processor libraries (about 230 MB). Not
covered yet: installing a model on a server without internet.

## Email

The company buys its mailboxes from a provider and pays it directly. ITBox runs
no mail server: the Email module (`modules/email`) is a mail program with a copy
of each connected mailbox on this server.

- **Admin (`/email-admin`, "Manage" in the Module Store)** chooses the provider
  and sees which mailboxes are connected, never anyone's mail. With a Migadu or
  Atriomail API key, mailboxes, passwords and aliases can also be managed here
  and given to people. Domains are added on the provider's website.
- **Staff (`/portal/mail`)** connect their mailbox with its address and
  password, then read, write, search and sort mail, keep drafts, and move
  attachments to and from Files. Messages are plain text when written here.
- **AI Assistant** (optional) summarises a message, suggests a reply, lists key
  facts and turns a question into search words. It only writes text; a person
  sends. With the light model, summaries have been good but replies and facts
  are sometimes wrong, more so in Persian.

| Provider | Manage from ITBox | Note |
|---|---|---|
| Migadu | yes | list answers in their API are assumed, not yet checked |
| Zoho Mail | no | IMAP must be switched on in Zoho; needs a paid plan |
| Atriomail | yes | app passwords, so ITBox never needs the person's own |
| Other | no | any provider with IMAP and SMTP over TLS or STARTTLS |

Another provider is a preset in `service/internal/provider/provider.go`; one with
an admin API also implements `Admin` in the same folder.

**What is stored.** Mail passwords and the API key are encrypted; the key is in
its own volume on this server. Copied mail and attachments are not encrypted.
Neither is backed up, and database backups leave mail out: after restoring onto
a new server, people enter their mail password again (and the admin the API
key), and the mail is copied from the provider again.

Google and Microsoft mailboxes (they need OAuth), shared mailboxes, mail rules
and conversation threading are not supported.

## Licence

ITBox is free software under the GNU Affero General Public License v3.0 (see
`LICENSE`). The modules it installs (Radicale, Jitsi, Asterisk and others) are
separate projects and keep their own licences.

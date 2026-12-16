# Support access plan

Goal: when a licensed client has a problem the health reports and support file cannot explain, support can get a shell on their box **without the client opening any router port**, only while the client allows it.

This is a design, not built yet. Nothing here connects to a client unless the client turns it on.

## 1. Rules

- Off by default. Only the client's admin can turn it on, from Settings → Support.
- The box connects **out** to our relay. No inbound port, no router change on the client's side.
- Time-limited: 2 hours, then it closes on its own. The client can close it sooner with one click.
- Visible: the Support page shows "Support access is ON until 14:35" while open, and every session is recorded in the platform's audit log.
- One session per licence at a time. A new request replaces the old one.
- Support gets a shell in a container with the platform's tools, not a free root shell on the customer's host (see section 4).

## 2. How it works

1. Client admin clicks **Allow support access**. The platform shows a short code (for example `K7M-4QX`) and sends a "session opened" note to the receiver at itboxmonitor.yycit.net, signed with the licence key.
2. The box opens an outbound TLS connection to the relay on **port 443** (not 22, so strict firewalls do not block it) and keeps it open.
3. The client reads the code to support (phone or email). Support enters it in the support dashboard and gets a connection command that goes through the relay to that box only.
4. At expiry, or when the client clicks **Stop**, the box closes the connection and the relay forgets the session.

## 3. Pieces to build

- **Relay (vendor side).** A small service next to the receiver, behind the same nginx on 443, on the receiver's own hostname at the path `/tunnel/<port>` (no new DNS record or certificate). It only accepts a tunnel from a box that holds a valid, currently allowed session, and only lets support in with the matching code. It uses chisel (chosen in step 1) rather than our own protocol.
- **Receiver changes.** Session table (licence, code hash, opened at, expires at, closed by), "Open sessions" list in the support dashboard, a "Connect" button that shows the command, and a session log.
- **Platform changes.** Support page toggle with the countdown, a background task that holds the tunnel and closes it at expiry or on Stop, audit-log entries, and an off switch that survives restarts (a restart must not reopen the tunnel by itself).
- **Support dashboard.** Code entry, command to copy, a list of past sessions.

## 4. What support can reach

Default: a shell inside a helper container with `docker` access to read logs, inspect containers and run the same checks the app runs. Not a shell on the host. If a problem needs the host, the client can allow it for that one session (checkbox, default off).

## 5. Threats to check before shipping

- A stolen code: it is single use, expires in 15 minutes if unused, and is useless without a live tunnel from that licence.
- A stolen licence key: it can open a session request but never gets access in, because the client's admin must click Allow on their own box.
- A compromised relay: it only forwards traffic and holds no client credentials. Support login to the box uses a per-session key pair created when the client clicks Allow and thrown away at expiry.
- A forgotten open tunnel: hard expiry on both ends, and the relay closes idle sessions.
- Abuse by support staff: every session shows in the client's audit log and in the vendor session log.

## 6. Steps

- [x] Pick the tunnel tool and prove it with throwaway containers: outbound-only box, reconnect after a network drop. **Done: chisel.** See "Step 1 findings" below.
- [x] Receiver: session table, code, expiry, open/close calls signed by the licence key, rate limits, relay list. Built and tested (see support/README.md). The private key is made by the receiver per session and wiped at the end; OpenSSH accepts it.
- [x] Relay built and tested end to end (`support/test/relay.sh`, also in CI). One chisel process per session, so the relay can hard-stop it; routes through the receiver's own hostname at `/tunnel/<port>`, no new DNS or certificate. **Not yet deployed** to the shared box (needs an nginx change there).
- [x] Platform: Settings → Support → "Let support connect" (allow, code, until-time, stop), helper container `support-access/` (sshd + chisel client, stops itself at expiry, never restarted by Docker), audit entries, a 20-second watcher that ends the helper when the vendor says the session is over. Nothing is kept in the database, so a restart cannot reopen access. The helper image is published with the other core images (`majid6611/itbox-support-access`). The helper gets the Docker socket, which is what lets support read logs and manage services; the client is told so on the page.
- [x] Support dashboard: "Support access" tab with code entry, connect command (`SUPPORT_SSH_JUMP` sets the `user@host` jump), key download, session history, End button. Browser-tested.
- [x] Deployed 2026-12-16 (relay + `/tunnel/` route on the shared box; other sites checked). Real test over the internet through Cloudflare: a laptop helper connected out, and support's OpenSSH 9.6 got a shell through the relay; Stop closed the tunnel within seconds. Found and fixed on the way: Ubuntu's OpenSSH refuses PKCS#8 ed25519 keys, so session keys are now in OpenSSH's own format. Tunnel ports are capped at 20 concurrent sessions (20001-20020) to keep docker-proxy processes down on the small box.
- [ ] Still untested: a box behind a network that blocks outbound port 22 (it uses 443, so it should pass), and a box behind a normal home router.
- [ ] Threat checks from section 5 as automated tests where possible.

Exit when a box behind an ordinary router can be reached only while its admin has allowed it, and the session closes by itself at expiry.

## Step 1 findings (chisel 1.12, tested in Docker)

Chosen: **chisel**, not a plain SSH reverse tunnel. Chisel rides over HTTP/WebSocket, so it sits behind the nginx that already owns port 443 on the shared box. A plain sshd on 443 would collide with nginx.

Design changes from the spike: the relay uses the receiver's existing hostname (path `/tunnel/<port>`) instead of a new one, and tunnel ports are bound to the relay host's loopback only, so support connects with an SSH jump through the host rather than over the internet.

Proven:
- A box on a network that can reach only the relay's nginx opened the tunnel, and support reached the box's sshd through the relay. Support could not reach the box directly.
- The tunnel came back by itself after the relay's nginx restarted.
- With a per-session login in the relay's `authfile`, a wrong code is refused, and the right code is refused for any port but the session's own (`^R:0.0.0.0:20001$`).

Found, and what it changes:
- **An empty user list turns authentication off.** The relay must never run with zero sessions. Always keep a placeholder entry that matches nothing (`{"nobody:x": ["^$"]}`) and add the real sessions next to it. Test this in step 3.
- **Removing a session from the authfile does not close a tunnel that is already open**, only blocks reconnecting. The relay therefore needs its own hard stop. Decide in step 3 between one chisel process per session (killed at expiry) and embedding chisel in a small Go relay that can close a session by id. The box-side timer is still the first line; this is the second.
- **Still to test on the real setup:** TLS on 443 through the real nginx, and a network that blocks outbound port 22 (the point of using 443).

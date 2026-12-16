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

- **Relay (vendor side).** A small service next to the receiver, behind the same nginx on 443 (own hostname, for example `itboxrelay.yycit.net`). It only accepts a tunnel from a box that holds a valid, currently allowed session, and only lets support in with the matching code. Use an existing tunnel tool (a standard SSH reverse tunnel or chisel) rather than writing our own protocol; pick one in the first step.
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

- [ ] Pick the tunnel tool and prove it with two throwaway machines: outbound-only box, port 443, reconnect after a network drop.
- [ ] Receiver: session table, code, expiry, signed open/close notices, rate limits like the report endpoints.
- [ ] Relay service and nginx hostname on the shared box; limit memory like the receiver (96 MB).
- [ ] Platform: toggle, countdown, tunnel task, audit entries, off after restart.
- [ ] Support dashboard: code entry, connect command, session history.
- [ ] Real-client test: box behind a normal home router with no port opened, and one behind a network that blocks outbound 22.
- [ ] Threat checks from section 5 as automated tests where possible.

Exit when a box behind an ordinary router can be reached only while its admin has allowed it, and the session closes by itself at expiry.

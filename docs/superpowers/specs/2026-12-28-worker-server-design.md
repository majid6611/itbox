# Modules on a second server

## Why
Keeps an internet-facing or heavy module away from the server that holds the
company's files, while it is still managed from the one ITBox panel.

## Goal
A module can be installed on a second server in the same office and installed,
stopped, updated, backed up and watched from ITBox. Phone first.

Not in scope: high availability; a second database; servers outside the office.

## Approaches
- **A. The panel drives Docker on the second server over SSH (chosen).**
  Smallest change: the same install steps, pointed elsewhere.
- B. Docker Swarm: networking built in, but installs and backups need rework,
  and the phone engine's host networking does not fit.
- C. Kubernetes: far too heavy for a small office.

## Design
- One database, on the main server. The second server holds only the module's
  own files (for Phone: voicemail, greetings, call log, generated settings).
- A WireGuard link joins the two. The main server controls the second one over
  SSH on that link; the second server has no way to control the main one.
- The database listens on the link too, and accepts only module logins there.
- The panel's web server reaches the module over the link.
- Only modules marked as tested for it can be placed there.

## As built
- **Join.** The admin adds a server by name; ITBox shows one command carrying a
  one-time code (15 minutes), its public keys and the script's checksum. The
  script sends back the worker's keys and address.
- **Link.** Its own service (`server link`, host network), so that it cannot
  keep the database or the panel from starting. It applies WireGuard settings
  the backend writes to `data/link/`, and runs the database gate.
- **Database gate.** Listens on the link only; Postgres itself is published on
  localhost. It reads the login a connection asks for and passes on only those
  of modules placed on that server.
- **Placement.** A table of its own (`module_servers`); every Docker call for a
  module goes to the server it is placed on.
- **Restarts.** Join script: services enabled, Docker started after the link,
  binding allowed before the address exists.

## Proof
First run (by hand) found that binding the database to the link stopped the
platform from starting; hence the separate link service.

Second run, with the product itself on two disposable servers (the second a
plain Ubuntu with systemd) and the real join command: install from the panel,
real SIP calls with audio and voicemail; after restarting either server and
with the main one off; disable, enable, logs; backup and restore including the
second server's files; uninstall, reinstall, a dead second server; the gate
refusing the platform login and other modules' tables.

Not tried: physical machines and phones, a module update, a restore onto new
hardware (re-joining), the Debian path, phones over the VPN.

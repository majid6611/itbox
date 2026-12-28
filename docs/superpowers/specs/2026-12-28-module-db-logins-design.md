# One database login per module

## Why
Every module with `needs_database` receives the platform's own superuser
`DATABASE_URL`. A compromised module can read the admin's session token (and
take over the panel), read every other module's settings and data, or change
anything. This is also the first step before any module can run on a second
server.

## Goal
A compromised running module can reach only the data it needs for its job.

Not in scope: hiding the directory password from modules that look people up;
separating modules on the Docker network; a malicious module *package* (it
already controls its compose file).

## Approaches
- **A. One login per module (chosen by Majid).** Grants only; data stays.
- B. One schema per module: tidier, moves existing tables.
- C. One database per module: breaks modules that read shared data.

## Design
- Login `itm_<module>` for each module whose manifest has a `database:` block.
  Password = HMAC-SHA256(superuser password, login name): nothing to store,
  nothing extra in backups, the same after a restore.
- The login may read and write rows in its own tables. It owns nothing and
  cannot create, alter or drop anything. **The platform applies the module's
  migrations** (from the module's own files) before starting it.
- Every module login also gets: check one session token (two
  `SECURITY DEFINER` functions, so the session tables are unreadable), read
  which users are disabled, add to the system log, read which migrations ran.
- Module settings it may read (directory, object storage) come from a function
  that answers only for logins listed for that setting.
- Grants are rebuilt for all installed modules after every install, update,
  enable, restore and platform start. This also covers optional neighbours
  (transcripts posting into chat) installed in either order.
- Database copies are made with `--no-privileges`: a restore onto a new server
  must not depend on logins that do not exist there yet.
- Uninstall disables the login.
- A module without a `database:` block (older version) keeps the old full
  login, so a rollback keeps working. All nine bundled modules get the block
  and a new version number.

## Manifest
    database:
      tables: [chat_messages]        # read and write
      read: [transcripts]            # only if the table exists
      append: [chat_messages]        # read and add, only if it exists
      settings: [ldap-openldap]
      alert_webhook: true

## Proof
- Every SQL statement in every module is checked with `EXPLAIN` under that
  module's login, against a real Postgres 16.
- The login is refused: sessions, admin users, other modules' tables, other
  settings, creating or altering anything.
- A copy restores into an empty server and the logins work again.
- One end-to-end run with real containers.

## Upgrade
Platform update adds the functions; each module switches when it is updated to
its new version. No data moves.

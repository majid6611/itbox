# Updating the platform from the panel

**Why:** an admin of a small company shouldn't need a terminal to get a new release.

**Behaviour:** as described in the README, "Updating the platform".

**Approaches**

1. One Update button (chosen): the admin decides when the short outage happens.
2. Automatic updates at night: nobody is there if one fails.
3. Show the commands to copy: still needs server access.

**Decisions**

- A separate helper container does the work, since the platform restarts itself.
  It comes from the release being installed.
- Releases only, found from the repository's tags.
- The install stays an ordinary git checkout, so updating by hand keeps working.
- No automatic rollback after the new version starts (database migrations).

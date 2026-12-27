# Module access by group: design

Status: draft, waiting for approval (2026-12-27).

## Intent

An admin decides which modules each group can use, for example "Warehouse gets
chat and contacts only". The server enforces it. Hiding a menu item is not
enough: a blocked person's requests are refused however they arrive (browser,
desktop chat app, phone calendar and contacts sync, network drive).

## Goals

- One screen: groups down the side, modules across the top, a tick box each.
- Nothing changes on an existing install until the admin unticks something.
- No module has to be changed or re-released to be covered.
- No login is deleted, so ticking a box again works at once.

## Not included

- **Video calls.** Guests join by link without signing in, and that stays
  exactly as it is. The server cannot tell which group a caller belongs to, so
  there is no Video column: a box that cannot be enforced would mislead.
- **VPN and phone extensions.** Both are already given per person.
- **Admin tools** (Equipment list, Network devices, remote control, backup).
  Employees do not use them.
- Per-person exceptions, read-only access, and several admin roles.

## Rules

Columns, shown only for installed modules: Files (including editing office
documents), Calendar, Contacts, Wiki, Chat, Tasks, Meeting transcripts.

1. Every box starts ticked, including for new groups and newly installed modules.
2. A person in several groups gets a module if **any** of their groups has it.
3. A person in **no group** gets everything, as today.
4. The admin account is not affected.

The screen says, under the table: "People in no group can use everything."

## Approaches considered

| Approach | Trade-off | Result |
|---|---|---|
| Check at the front door (nginx asks the platform before passing a request on) | One extra check per request | **Chosen**: covers web, sync and drive in one place, no module changes |
| Each module checks for itself | Every module changed and re-released; sync and drive still need something else | Rejected |
| Delete a blocked person's logins | The platform does not keep passwords, so re-ticking needs a password reset; does not cover wiki or chat | Rejected |

## How it works

### What is stored

Only the unticked boxes: a table `module_access_off (group_name, module_id)`.
Deleting a group deletes its rows.

### One decision, in the platform

A single function answers "may this user use this module?" from the rules
above. Both doors below use it.

- While nothing is unticked, it answers yes without looking anything up, so
  installs that do not use the feature behave and perform as today.
- Group membership is cached for up to 30 seconds. The cache is cleared when
  the admin changes a tick box, a group or a user.
- If the platform cannot read the groups and something is unticked, it refuses.

### Door 1: the platform's own portal requests

Files, office documents, calendar and contacts in the portal are served by the
platform. A check on `/api/portal/files`, `/office`, `/calendar` and
`/contacts` returns 403.

### Door 2: nginx, in front of modules

The platform already writes the nginx configuration for every module. It adds
an `auth_request` check in two places.

- **Portal paths of a module** (`/api/portal/wiki/`, `chat`, `tasks`,
  `transcripts`): the check reads the employee session cookie. Admin paths such
  as `/api/wiki/` get no check.
- **Module addresses used by devices** (calendar, contacts, network drive,
  both on the hostname and on the private VPN port): the check reads the user
  name sent with the request. The name is not verified here and does not need
  to be: the module still checks the password for that same name.

A request with no session or user name is passed on, and the module answers
"sign in" as it does now. Employees cannot reach a module except through nginx,
because modules publish no ports for these services.

The platform rewrites the configuration of already installed modules when it
starts, so an upgrade needs no reinstall.

### Connections already open

A chat window keeps its live connection after a box is unticked. When a change
takes chat away from anyone (a tick box, or leaving a group), the platform
restarts the chat module. Everyone reconnects within seconds and the blocked
person is refused.

## What people see

- **Admin:** an "Access" table on the Users page. Saving applies at once.
- **Employee:** a module they do not have is absent from the menu and the home
  page. Opening its address shows "You don't have access to this".
- **Phone or network drive:** sync or connection fails with "forbidden". The
  data stays on the server and returns when access is given back.
- Invitations, assignments and channel membership are not removed. The person
  just cannot see them while blocked.

All new text is added in the four interface languages.

## Testing

- The rules: every combination of several groups, no group, new group.
- Through a real nginx: each module address answers 403 when unticked and
  works when ticked; admin paths are unaffected.
- With real clients: phone-style calendar and contacts sync, the network
  drive, an open chat window at the moment access is removed.
- A guest still joins a video call by link.
- An upgrade of an existing install: nothing is blocked, and the module
  addresses gain the check without reinstalling.

## Left to the build plan

Exact request and table details, and confirming how the network drive sends
the user name before relying on it.

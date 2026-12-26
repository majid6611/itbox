# Tasks module: design

Status: design approved 2026-12-26; built the same day and merged into `main`.

## Intent
Let a small team see who is doing what, on a simple board that stays on the
company's own server. Speed and low memory matter more than extra features.

## Goals
- Several boards, each with its own members and columns.
- Cards with a title, description, one assignee and a due date.
- Drag cards within and between columns; board admins drag columns. Both
  orders survive a reload.
- Archive and restore cards.
- Usable on a board with 500 cards, on desktop and phone.

## Not in the first release
Comments, attachments, labels, checklists, notifications, calendar entries,
meeting suggestions.

## Approaches
1. **Our own Go service plus a portal page (chosen).** Same shape as the other
   modules; uses the platform's database and sign-in; small.
2. An existing board (Wekan, Planka). Its own login and screens, far more
   memory.
3. Inside the platform core. Could not be left uninstalled.

## Module
- `tasks`, needs the platform database, requires `ldap-openldap`.
- One container. The page is part of the platform's web app, at
  `/portal/tasks`.
- Removing the module keeps the data in the database, like other modules.

## Who can do what
| | member | board admin | platform admin |
|---|---|---|---|
| See the board and its cards | yes | yes | no |
| Create, edit, move, archive, restore cards | yes | yes | no |
| Delete an archived card for good | no | yes | no |
| Add, rename, reorder, remove columns | no | yes | no |
| Add and remove members, choose admins | no | yes | no |
| Rename or delete the board | no | yes | delete only |
| Make someone a board admin | no | yes | yes |

- Any employee can create a board and becomes its admin. It starts with
  To do, Doing and Done.
- A board always keeps at least one admin and at least one column.
- A board someone is not a member of looks like it does not exist.
- The platform admin sees board names, members and card counts, never cards.

## Behaviour
- **Cards:** title up to 200 characters, description up to 5,000, assignee
  from the board's members or nobody, due date or none. A card past its due
  date is marked. There is no "done" state; a board's columns say that.
- **Saving a card someone else changed** is refused; the page shows the newer
  version instead of overwriting it. What only you changed stays in the form;
  where both changed the title or description, your text is listed so you can
  copy it back.
- **Requests that change something** must be sent as JSON, so a form on another
  page of the same site cannot act as you.
- **Moving** says "put this card in that column, before that card", so two
  people moving at once cannot scramble the order.
- **Removing a column** that holds cards, archived ones included, asks which
  column gets them.
- **Archive:** any member. Archived cards are listed per board. Restoring puts
  the card at the bottom of its column. A board admin can delete an archived
  card for good, after a confirmation.
- **Removing a member** leaves their cards on the board with no assignee.
  Deleting a user from the platform does the same on every board, before the
  account is removed; creating a user clears anything left under that name.
- **Disabled users** cannot sign in or be added; their name stays on cards.
- **Other people's changes** appear within about 5 seconds. A hidden tab stops
  asking.
- **Phones:** cards drag after a short press. Each card dialog also has
  "Move to", which works without dragging.
- English, French, Spanish and Persian (right to left), like the rest.

## Performance and memory
- 64 MB is the memory target for the service, measured before it is made a
  limit.
- Test board: 500 cards in 5 columns, 10 people using it at once.
- Measure service memory, browser memory, time until the board is shown, and
  drag smoothness, on desktop and on a phone-sized screen with a slowed
  processor.
- Targets (my proposal): board shown within 2 s on desktop and 4 s on the
  slowed phone; no drag pause longer than 100 ms.
- A real phone still has to be tried by hand.

## Room for later
- **Calendar:** the calendar page asks Tasks for the signed-in person's cards
  with due dates. Nothing is copied, so nothing can drift.
- **Meeting suggestions:** needs local summaries, which do not exist yet.
  Suggestions will wait in their own list; a person reviews and approves them,
  and only then are cards made, marked with where they came from. Nothing
  creates cards on its own.

## Left to the builder
Table layout, endpoint names, page styling.

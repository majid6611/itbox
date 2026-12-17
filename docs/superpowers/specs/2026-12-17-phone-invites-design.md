# Invitations for events made in phone calendar apps

## Why
Events saved in the portal deliver a copy to each invited colleague at once.
Events made in a phone or desktop calendar app go straight to the calendar
server (Radicale), so the portal never sees them and nobody was invited.

## Goals / non-goals
- Goal: an attendee added in a phone app who is a colleague (matched by email
  address) gets the event in their own calendar within about a minute, with
  the same read-only / decline-by-deleting behaviour as portal invites.
- Non-goals: notifying the invitee; showing who declined; invitations to
  people outside the company; instant delivery.

## Approaches
1. **Background scan in the backend, once a minute (chosen).** No new
   services; costs one calendar read per employee per minute.
2. Intercept saves in nginx: instant but fragile (parses CalDAV bodies).
3. Radicale hook into a message broker: adds a service for one feature.

## Design
- `calendar_sync.go` scans every employee's personal calendar. Only events
  without the portal's "made by" mark are considered (portal events keep
  their instant path), and never a uid recorded as a copy in
  `calendar_invites` (guards against an app dropping the mark and the copy
  being treated as a new event).
- ATTENDEE emails are matched to employees' directory email; ambiguous
  (shared) addresses and outsiders are ignored; the organizer is never a guest.
- The guest copy is the organizer's resource copied whole (nothing a phone app
  wrote is lost) plus the mark naming the organizer.
- `calendar_invites (uid, organizer, guest)` records who was sent a copy, so a
  deleted copy means "declined" and is not re-sent. Added guests get a copy,
  kept guests' copies are refreshed if they still exist, removed guests'
  copies are deleted, and copies are deleted when the organizer deletes the event.
- A guest who has never signed in to the portal has no calendar yet: skipped
  and retried each minute.

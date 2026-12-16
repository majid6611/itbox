# Employee Home dashboard — design

## Why
Home is a grid of module cards. It tells a person what exists, not what happened. Staff should open it and see what needs them: unread messages, today's events, what changed in the wiki and in their files.

## Goals
- Home shows, in this order: **Needs you** (unread chats, today's calendar events), **What's new** (latest wiki pages, recently changed files), then **Shortcuts** (the old cards, compact), then the VPN card and account hint as today.
- A section appears only if its module is installed. Installed but empty: one quiet line ("No unread messages").
- Each section loads independently; a failure shows a small "Couldn't load" with retry and never blocks the page.

## Non-goals
No customising or reordering, no settings, no missed calls, no VPN-expiry warning (later).

## Approaches
- **A (chosen):** each section calls its module's existing endpoint from the frontend; only "recent files" is new.
- B: one backend `/portal/home` aggregating everything — couples the backend to separate services (wiki, chat), rejected.

## Design
- Unread chats: `chat.unread` keys (`dm:alice`, `group:sales`, `custom:12`) shown as names with counts; click opens that conversation (Chat page reads `?kind=&name=`).
- Calendar: `GET /portal/calendar/events` for today (local midnight to midnight), sorted by start; all-day first.
- Wiki: `GET /portal/wiki/recent` (already hides pages the person can't read), top 5.
- Files: new `GET /api/portal/files/recent` — newest 5 files (not folders) across the person's own, group and shared folders, reusing the file browser's walk and access rules. Click opens the containing folder in My files.
- Pure helpers (`frontend/src/utils/home.ts`) hold the row-building logic and are unit tested.

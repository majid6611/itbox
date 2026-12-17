# Stronger chat — design

## Why
Chat already has DMs, channels, private groups, replies, edit/delete, search, attachments, typing and notifications. What it lacks is trust and day-to-day comfort: a failed send is easy to lose, busy groups can't be quieted, you can't get someone's attention in a group, images are downloads, and every acknowledgement is a new message.

## Goals (all five, as asked)
1. **Delivery you can trust** — a message that hasn't gone yet shows in the thread as "Sending…", and as "Not sent — Retry / Discard" if it fails (the text is never lost). A bar says "Reconnecting…" while the live connection is down; messages missed meanwhile are already backfilled on reconnect.
2. **@mentions** — typing `@` offers matching people; `@name` is highlighted in messages and strongly in the message that mentions *you*. A mention counts as unread (shown separately) and notifies you even in a muted conversation.
3. **Mute + a better list** — each conversation can be muted (🔕): no desktop notification, no nav dot, no unread number (a mention still counts). Channels, groups and people are sorted by latest activity.
4. **Images inline** — image attachments show as a picture in the thread (click to open full size); paste an image or drop a file onto the thread to send it.
5. **Reactions** — six fixed reactions (👍 ❤️ 😂 🎉 😮 🙏) under any message; click a chip to add or remove yours; hover shows who.

## Non-goals
Threads, formatting, link previews (server would fetch outside URLs), custom emoji, per-person presence changes, encryption.

## Approach
- Reactions and mute are two small tables; reactions travel in the message (`reactions: [{emoji, users}]`) and a change is pushed to everyone who can see the thread as the existing `message_updated` event, so the client has one path for changes.
- Mentions need no storage. The unread endpoint counts unread messages that mention the caller (regex `(^|[^\w])@name(?![\w-])`, case-insensitive); the client uses the same rule for live messages and highlighting.
- Unread endpoint also returns `latest` (newest message id per thread) for sorting, and `GET/PUT /api/portal/chat/muted` stores mute per person.
- Sending moves to the store: it keeps a per-thread list of pending/failed messages, appends the server's reply directly (de-duplicated against the WebSocket echo), and removes the pending item.
- Access: a reaction is allowed only on a message the person can read (same checks as attachments).
- Rejected: storing mentions in a table (extra state to keep in step with edits); reaction free emoji set (spam, rendering, validation).

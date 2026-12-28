# Email Module Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: superpowers:executing-plans.

**Goal:** an `email` module: provider-independent mail inside ITBox.
**Spec:** docs/superpowers/specs/2026-12-27-email-module-design.md
**Stack:** Go (go-imap v2, go-message, go-smtp), Postgres, Vue 3.

## Global Constraints
- Same module shape as `tasks`; page lives in the platform web app.
- TLS with certificate checks; no plaintext switch in product code.
- Changing requests must be JSON. Every query is scoped to the signed-in person.
- Tests first; run Go and Node in containers.

## Review Focus
- Mail with broken headers or unknown charsets must still sync.
- A wrong password must stop retrying, not hammer the provider.
- One person must never reach another's message by id.
- A deleted and re-created username must not inherit mail.
- A folder whose UIDVALIDITY changes must be re-read, not mixed.

## Stages
1. **Core:** `provider` (presets), `secret` (encryption), `mailx` (IMAP sync,
   parse), `app` (settings, accounts, list, read, search). Tests against an
   in-process IMAP server.
2. **Writing:** send, reply, forward, drafts, flags, move, delete,
   attachments. Tests against in-process IMAP and SMTP servers.
3. **Administration:** `provider.Admin` with Migadu and Atriomail adapters,
   tested against stub HTTP servers built from their documented shapes.
4. **Platform and UI:** manifest, compose, access list, backup exclusion, user
   removal, CI, publishing; portal mail page; admin page; Files and Contacts.
5. **AI:** endpoints in `ai-assistant`; buttons on the mail page.
6. **End to end:** install on a fresh stack with a real Dovecot server and a
   real browser.

# Email module: design

Status: requested 2026-12-27; choices left to the builder.

## Intent
Staff read and write their company email inside ITBox, and the local AI helps
with it. The company buys mailboxes from a mail provider; ITBox runs no mail
server and resells nothing.

## Providers

| Provider | Why | Mail | Account management |
|---|---|---|---|
| Migadu | Established, Swiss, flat price, simple API | IMAP/SMTP | Yes (API, "early beta") |
| Zoho Mail | Large vendor, about $1 per user | IMAP/SMTP | Not yet: its API needs OAuth and a developer app per customer |
| Atriomail | Richest API, cheapest per GB; newest and least proven | IMAP/SMTP | Yes |
| Other | Any IMAP/SMTP host (Fastmail, MXroute, ...) | IMAP/SMTP | No |

Google Workspace and Microsoft 365 need OAuth sign-in and are not in this
release.

## Approaches
1. **Standard IMAP/SMTP core plus optional per-provider admin adapter
   (chosen).** One mail engine for every provider; a new provider is a preset,
   and account management is one file behind one interface.
2. Provider REST APIs for mail too. Atriomail and Migadu have none for message
   content, so this cannot work.
3. An existing webmail (SOGo, Roundcube) in a container. A second login and
   screen, and no way to reach the local AI or the other modules.

## The two layers
- **Standard (all providers):** folders, reading, sending, reply and forward,
  search, flags, move, delete, drafts, attachments, sync.
- **Provider-specific (adapters):** list domains; list, create, switch off,
  delete mailboxes; set a mailbox password; list, create, delete aliases. The
  page shows only what the adapter supports.

Adding a domain and its DNS records stays in the provider's own panel: it is
done once and ends at the domain registrar anyway.

## Who can do what
- The admin chooses the provider and server names, and (optionally) gives an
  API key. The admin never sees anyone's mail in ITBox.
- A staff member sees only the mail accounts they connected or were given.
- The group tick on the Users page covers Email like other modules.
- Only the admin can name mail servers, so staff cannot make ITBox connect to
  arbitrary hosts.

## Data
- Headers and text in the platform database (tables `mail_*`), for lists and
  search.
- The original message as a file in the module's `messages` volume, for
  attachments and HTML. Messages over 20 MB are fetched when opened.
- Passwords and the API key are encrypted (AES-256-GCM) with a key in the
  module's `keys` volume.
- **Not backed up:** the two volumes and the rows of `mail_folders` and
  `mail_messages`. All of it comes back from the provider. After a full restore
  onto a new server, people enter their mail password again.
- Deleting an ITBox user deletes their mail accounts and local copies.

## Safety
- TLS with certificate checks always.
- HTML mail is shown in a sandboxed frame: no scripts, no remote images unless
  the reader asks.
- Attachments are always sent as downloads.
- The AI only ever returns text. It never sends, deletes or saves by itself.

## AI
The AI Assistant reads one message through the Email module with the person's
own session, then returns a summary, a suggested reply, or the key facts. It
also turns a plain question into search words.

## Not in this release
Conversation threading, shared mailboxes with their own permissions, mail
rules, calendar invitations inside mail, OAuth sign-in, adding domains,
Zoho account management, automatic AI processing of incoming mail.

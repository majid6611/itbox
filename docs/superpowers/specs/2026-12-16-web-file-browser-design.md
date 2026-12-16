# Web file browser for the File Share module

## Intent
Employees can only reach company files by mounting a WebDAV drive in their OS
(the Files page is just a how-to guide). Normal, non-technical users need to
open **Files** in the portal and browse, search, upload, download and manage
files right there. The OS-drive guide stays, moved to a "Connect as a drive"
settings area on the same page. Must be very easy for normal users.

## Goals
- Portal **Files** page opens on a web file browser: folder list, breadcrumb,
  open folders, download, upload (button + drag and drop), new folder, rename,
  delete, and a name search box.
- Delete moves to a Trash and is undoable for 30 days.
- A **Connect as a drive** tab holds the existing `FileShareGuide`.
- People see exactly what the drive shows today: their own folder, their
  group's folder, and `shared`. Nothing else.

## Non-goals / anti-goals
- No sharing links, no per-file permissions, no versions, no previews/editors,
  no file-content search (names only).
- No new storage, no third-party file manager, no second login.
- Must never let one person reach another person's or another group's files,
  even by crafting paths. A correct-looking page that leaks is a failure.
- Admin browsing of everyone's files is not part of this.

## Constraints (from the code today)
- Storage is the WebDAV module (hacdias/webdav). Users and folder rules live in
  its `config.yml`; changing them restarts the container, so per-login WebDAV
  accounts are out. Only hashed passwords are stored, so the backend cannot act
  as the user.
- The backend already holds the module's admin login and a WebDAV client
  (`webdavfs.NewClient`, used by `ensureWebdavFolders`) and can read each
  user's group (`webdavGroupContext`).
- Portal API style: `/api/portal/...`, `requireEmployeeAuth(session)`.
- Files must stay in the same folders the drive uses, so drive and browser show
  the same thing.

## Approaches
1. **Own web file manager, backend as gatekeeper (chosen).** New
   `/api/portal/files/...` endpoints do the file work as the WebDAV admin
   account and enforce the same visibility rules in Go. Vue page built by us.
   Trade-off: the rules exist in two places (WebDAV `config.yml` and the Go
   check); covered by tests that compare them.
2. Embed Filebrowser/Nextcloud. Rejected: own login/look/permissions, against
   the build-our-own-UI and keep-it-simple rules.
3. Browser talks to WebDAV directly with temporary logins. Rejected: every
   sign-in would edit `config.yml` and restart the module.

## Design
**Access rule (one function, used by every endpoint).** For employee `u` in
group `g`, the allowed top-level folders are `u`, `g` (if any) and `shared`.
The virtual root lists just those three. Every path is cleaned (no `..`, no
absolute escapes, no symlink-style tricks), must start with an allowed top
folder, and is rejected with 404 otherwise (not 403, so existence isn't
revealed).

**Endpoints** (all `requireEmployeeAuth`, JSON unless noted):
- `GET  /api/portal/files?path=` list a folder (name, folder or file, size,
  modified).
- `GET  /api/portal/files/search?q=` name search across the allowed folders;
  case-insensitive substring, capped (e.g. 100 results), walks the folders over
  WebDAV with a depth/size cap and a short cache.
- `GET  /api/portal/files/download?path=` streams the file.
- `PUT  /api/portal/files/upload?path=` streams an upload into a folder;
  existing names get a numbered copy ("name (2).ext") instead of overwriting.
  A size limit is set by the existing nginx/body limits.
- `POST /api/portal/files/folder` new folder; `POST /api/portal/files/rename`;
  `POST /api/portal/files/delete` (to Trash); Trash list and restore endpoints.

**Trash.** Delete moves the item to a hidden `.trash/<username>/<time>-<name>`
folder on the same volume. `.trash` is denied to every drive user in
`rulesFor` so it never shows in the OS drive, and existing installs get the new
rule via the existing `RebuildRules` pass on module update. A daily job
removes items older than 30 days. The page has a Trash view with Restore
(restores to the original folder, or the person's own folder if it is gone).

**Page** (`portal/Files.vue`): tabs **My files** and **Connect as a drive**.
My files: search box on top, breadcrumb, a plain list (icon, name, size,
modified), `Upload` and `New folder` buttons, per-row actions (Download,
Rename, Delete), a Trash link. Empty states and errors are plain sentences
("Nothing here yet — drag files in or press Upload"). Works on a phone.

## Left to the builder (my calls)
- Exact size limit and chunking for uploads; search caps and cache time.
- Visual details within the existing portal style.
- Admin File Share page keeps showing the connect guide only.

## Testing
Go tests for the path rule (traversal, other users, other groups, `.trash`,
encoded dots) and for matching `rulesFor`; endpoint tests against a fake WebDAV;
a real run against the WebDAV container (upload, rename, delete, restore,
search) and a browser test of the page, per the verify-real-behavior rule.

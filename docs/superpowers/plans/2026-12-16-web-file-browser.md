# Web File Browser Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Employees browse, search, upload, download, rename and delete (with a 30-day Trash) their company files from the portal **Files** page; the connect-as-a-drive guide moves to a second tab.

**Architecture:** New backend `/api/portal/files/...` endpoints do the file work against the File Share module's WebDAV server using its admin login, after one shared path check confines each employee to their own folder, their group's folder and `shared`. Logic lives in two small Go packages (`webdavfs` gets raw WebDAV calls + the path rule, new `filebrowser` gets the behaviour) so handlers stay thin and everything is testable against a fake WebDAV server. A Vue page + Pinia store sit on top.

**Tech Stack:** Go (huma/chi, existing `webdavfs`), hacdias/webdav v5 server, Vue 3 + Pinia + vitest, nginx.

**Spec:** `docs/superpowers/specs/2026-12-16-web-file-browser-design.md`

## Global Constraints

- Visible folders per employee `u` in group `g`: `u`, `g` (if any), `shared`. Nothing else, ever. Out-of-bounds paths return **404**, not 403.
- Search is by name only, case-insensitive substring, capped at 100 results.
- Delete never destroys: it moves to `/.trash/<username>/…`; items older than 30 days are purged daily. `.trash` is denied to all drive users in `rulesFor`.
- Upload never overwrites: an existing name becomes `name (2).ext`, `name (3).ext`, …
- No new storage, no third-party file manager, no second login. Portal auth only: `requireEmployeeAuth` (cookie `itp_employee_session`).
- Plain-sentence errors and empty states, usable on a phone. Follow existing portal styling.
- Never build Go/Node on the small EC2 box; never `docker compose … up --build` on the local dev stack (it overwrites the `node`/`golang` image tags — see local dev stack notes). Do not push a release tag or deploy without asking.

## Review Focus

Failure modes the spec implies; each has a test in the owning task.
1. **Path tricks:** `..`, `%2e%2e`, double-encoded dots, backslashes, NUL, leading `//`, another user's name, another group, `.trash` → 404 (Task 1, 3).
2. **Awkward file names:** spaces, `#`, `?`, `%`, `&`, unicode, no extension, several dots survive upload → list → download → rename unchanged (Task 2, 3).
3. **Name clashes:** upload the same name twice gives `(2)` and keeps the original; rename onto an existing name is refused, not overwritten (Task 3).
4. **No group / group changed:** an employee with no group sees only own + `shared`; group is looked up per request, so a move takes effect immediately (Task 3, 5).
5. **Big or missing things:** search over a huge tree stops at the caps and says results are partial; empty query is rejected; File Share not installed/stopped gives "The file share isn't available right now", not a 500; restoring when the original folder is gone lands in the person's own folder (Task 3, 4, 5).

---

### Task 1: Path rule and Trash deny rule

**Files:**
- Create: `backend/internal/webdavfs/access.go`, `backend/internal/webdavfs/access_test.go`
- Modify: `backend/internal/webdavfs/sync.go` (`rulesFor`)

**Interfaces:**
- Produces: `func Resolve(p, self, group string) (clean string, err error)` — `p` is the browser's path ("" = virtual root); returns a cleaned, slash-prefixed path with no trailing slash (`"/alice/docs"`), or `ErrNotAllowed` for anything outside the three folders (also for `.trash`, `..`, backslash, NUL, empty segments). `func Roots(self, group string) []string` — the allowed top-level folder names in display order. `var ErrNotAllowed = errors.New("not allowed")`. `const TrashFolder = ".trash"`.

- [ ] **Step 1: Write failing tests** in `access_test.go`: `TestResolveAllowsOwnGroupShared` (`Resolve("alice/a/b","alice","sales")`, group and `shared` paths succeed and are cleaned), `TestResolveRejects` (table: `../bob`, `alice/../bob`, `%2e%2e/bob`, `alice\\..\\bob`, `/bob`, `bob/x`, `.trash/alice`, `alice/\x00`, other group `hr/x` → `ErrNotAllowed`), `TestResolveNoGroup` (empty group never matches an empty-named folder), and `TestResolveMatchesRulesFor`: for a set of users/groups and sample paths, `Resolve` succeeds exactly when `rulesFor(self, allUsers, group, allGroups)` gives the path's top folder a non-`none` permission.
- [ ] **Step 2: Run** `cd backend && go test ./internal/webdavfs -run 'Resolve|RulesFor' -v` — expect FAIL (undefined).
- [ ] **Step 3: Implement** `Resolve`, `Roots`, `ErrNotAllowed`, `TrashFolder` in `access.go`: percent-decode once and reject any `%` left over, split on `/`, reject empty/`.`/`..`/backslash/NUL segments, match the first segment against `Roots`.
- [ ] **Step 4: Add** `{Path: "/" + TrashFolder + "/", Permissions: "none"}` to `rulesFor` in `sync.go`; update any existing `sync_test.go` expectations.
- [ ] **Step 5: Run** `go test ./internal/webdavfs -v` — expect PASS.
- [ ] **Step 6: Commit** `git add backend/internal/webdavfs && git commit -m "Add the web file browser's path rule and hide .trash from drive users"`

### Task 2: Raw WebDAV operations

**Files:**
- Create: `backend/internal/webdavfs/browse.go`, `backend/internal/webdavfs/browse_test.go`

**Interfaces:**
- Consumes: existing `Client` (`NewClient(baseURL, user, pass)`).
- Produces (all take `ctx`, a **clean** path from `Resolve`, and percent-encode each segment themselves):
  `type Entry struct{ Name string; Dir bool; Size int64; Modified time.Time }`;
  `(c *Client) List(ctx, p string) ([]Entry, error)` (PROPFIND Depth 1, skips the folder itself);
  `(c *Client) Open(ctx, p string) (io.ReadCloser, int64, error)` (GET, returns size);
  `(c *Client) Put(ctx, p string, body io.Reader) error`;
  `(c *Client) Mkdir(ctx, p string) error` (idempotent like `EnsureFolder`);
  `(c *Client) Move(ctx, from, to string) error` (Overwrite: F; maps 412 to `ErrExists`);
  `(c *Client) Remove(ctx, p string) error`; `(c *Client) Exists(ctx, p string) (bool, error)`;
  `var ErrExists, ErrMissing`.

- [ ] **Step 1: Write failing tests** with an `httptest` server implementing just enough WebDAV (PROPFIND multistatus XML, GET, PUT, MKCOL, MOVE with `Destination`, DELETE) over an in-memory map: `TestListParsesFilesAndFolders`, `TestRoundTripAwkwardNames` (names with space, `#`, `?`, `%`, `&`, `é`, `no-extension`, `a.b.c.txt` survive Put → List → Open byte-for-byte), `TestMoveRefusesToOverwrite` (→ `ErrExists`), `TestMissingIsErrMissing` (404 → `ErrMissing`).
- [ ] **Step 2: Run** `go test ./internal/webdavfs -run 'List|RoundTrip|Move|Missing' -v` — expect FAIL.
- [ ] **Step 3: Implement** in `browse.go` using `encoding/xml` for the multistatus; reuse the 3-retry-on-connection-error behaviour from `EnsureFolder` for requests without a body only (a streamed `Put` is not retried).
- [ ] **Step 4: Run** `go test ./internal/webdavfs -v` — expect PASS.
- [ ] **Step 5: Commit** `git commit -m "Add WebDAV list, read, write, move and delete calls for the file browser"`

### Task 3: Browser behaviour (list, download, upload, folders, rename, search)

**Files:**
- Create: `backend/internal/filebrowser/browser.go`, `backend/internal/filebrowser/search.go`, `backend/internal/filebrowser/browser_test.go`

**Interfaces:**
- Consumes: Task 1 `Resolve/Roots/ErrNotAllowed`, Task 2 `Client` and `Entry`.
- Produces: `type Item struct{ Name, Label string; Dir bool; Size int64; Modified time.Time }` (`Label` only set for the three roots: "My files", "<group>", "Shared");
  `type Browser struct{…}`; `func New(c *webdavfs.Client, self, group string, idx *Index) *Browser`;
  `(b *Browser) List(ctx, p string) ([]Item, error)` (folders first, then names A–Z case-insensitively; `""` returns the virtual root without calling WebDAV);
  `(b *Browser) Open(ctx, p string) (io.ReadCloser, int64, string /*name*/, error)`;
  `(b *Browser) Upload(ctx, dir, name string, body io.Reader) (savedAs string, err error)` (numbered copy on clash);
  `(b *Browser) NewFolder(ctx, dir, name string) error`; `(b *Browser) Rename(ctx, p, newName string) error`;
  `(b *Browser) Search(ctx, q string) (results []Item, partial bool, err error)` — `Item.Name` is the full clean path here;
  `func NewIndex() *Index` (per-top-folder walk cache, 30 s, dropped by any mutation in that folder; caps: depth 8, 5000 entries per folder → `partial=true`);
  `func ValidName(n string) error` (non-empty, ≤255 bytes, no `/ \ NUL`, not `.`/`..`; names under the root are not creatable/renamable — the three roots are fixed).
  Errors: `ErrNotAllowed` (→ 404), `ErrExists`, `ErrBadName`.

- [ ] **Step 1: Write failing tests** against a fake WebDAV (reuse the Task 2 fake via a small exported test helper in `webdavfs`, or duplicate minimally): `TestRootShowsThreeFolders` (labels, group omitted when empty), `TestListSortsFoldersFirst`, `TestOtherUsersFolderIs404`, `TestUploadSameNameKeepsBoth` (`report.pdf` → `report (2).pdf`; `notes` → `notes (2)`; `a.b.txt` → `a.b (2).txt`), `TestRenameOntoExistingRefused`, `TestRootFoldersCannotBeRenamed`, `TestSearchIsCaseInsensitiveSubstring`, `TestSearchStaysInsideAllowedFolders`, `TestSearchCapsAt100AndSaysPartial`, `TestSearchRejectsEmptyQuery`, `TestMutationDropsSearchCache`.
- [ ] **Step 2: Run** `go test ./internal/filebrowser -v` — expect FAIL.
- [ ] **Step 3: Implement.** Every method calls `webdavfs.Resolve` first and never builds a WebDAV path from raw input. Search walks `Roots` with `List` breadth-first and matches the entry name.
- [ ] **Step 4: Run** `go test ./internal/filebrowser -v` — expect PASS.
- [ ] **Step 5: Commit** `git commit -m "Add the file browser: list, download, upload, folders, rename and name search"`

### Task 4: Trash

**Files:**
- Create: `backend/internal/filebrowser/trash.go`, `backend/internal/filebrowser/trash_test.go`

**Interfaces:**
- Consumes: Task 3 `Browser`, Task 2 `Client`.
- Produces: `(b *Browser) Delete(ctx, p string) error` (moves to `/.trash/<self>/<unixSeconds>-<4 hex>/<name>` and writes a sibling `.from` file holding the original parent path); `type TrashItem struct{ ID, Name string; Dir bool; Size int64; Deleted time.Time; From string }` (`ID` = the `<unix>-<hex>` folder name); `(b *Browser) Trash(ctx) ([]TrashItem, error)` (own items only, newest first); `(b *Browser) Restore(ctx, id string) (restoredTo string, err error)` (original folder if it still exists and is still allowed, else the person's own folder; numbered copy on clash); `func PurgeTrash(ctx, c *webdavfs.Client, now time.Time, olderThan time.Duration) (removed int, err error)` (walks `/.trash/*/*`, removes items older than the age; ignores malformed names).

- [ ] **Step 1: Write failing tests:** `TestDeleteMovesToTrashAndHidesFromList`, `TestRestoreGoesBack`, `TestRestoreFallsBackWhenFolderGone`, `TestRestoreFallsBackWhenNoLongerAllowed`, `TestTrashShowsOnlyOwnItems` (another user's `id` → `ErrNotAllowed`), `TestPurgeRemovesOnlyOldItems` (29 d kept, 31 d removed), `TestRootFoldersCannotBeDeleted`.
- [ ] **Step 2: Run** `go test ./internal/filebrowser -run 'Trash|Delete|Restore|Purge' -v` — expect FAIL.
- [ ] **Step 3: Implement** with `Move`/`Mkdir`/`Put` from Task 2 (`.from` written with `Put`).
- [ ] **Step 4: Run** `go test ./internal/filebrowser -v` — expect PASS.
- [ ] **Step 5: Commit** `git commit -m "Add Trash with 30-day purge and restore to the file browser"`

### Task 5: API endpoints, daily purge, rule rollout

**Files:**
- Create: `backend/internal/api/files.go`, `backend/internal/api/files_test.go`
- Modify: `backend/internal/api/api.go` (call `registerFiles(api, s)` next to `registerCalendar`; start the purge next to `s.startSampler(ctx)`)

**Interfaces:**
- Consumes: `s.requireEmployeeAuth`, `s.employeeGroup`, `s.Modules.GetInstalled/ServiceAddr`, `filebrowser.*`, `rebuildWebdavRules`/`webdavGroupContext`/`directoryClient` (see `users.go`).
- Produces: `func (s *Server) fileBrowser(ctx, sessionToken string) (*filebrowser.Browser, error)` (auth, group lookup per request, module-running check → `huma.Error503ServiceUnavailable("The file share isn't available right now")`); `func registerFiles(api huma.API, s *Server)` with `GET /api/portal/files?path=`, `GET /api/portal/files/search?q=`, `GET /api/portal/files/download?path=` (`huma.StreamResponse`, `Content-Disposition: attachment`), `POST /api/portal/files/folder`, `POST /api/portal/files/rename`, `POST /api/portal/files/delete`, `GET /api/portal/files/trash`, `POST /api/portal/files/trash/restore`; the upload is a plain chi route `PUT /api/portal/files/upload?path=&name=` (streams the body, reads the session cookie itself) registered in the router setup in `api.go`; `func (s *Server) startTrashPurge(ctx)` (hourly ticker, calls `filebrowser.PurgeTrash(…, 30*24*time.Hour)`); `func (s *Server) rolloutTrashRule(ctx)` (once at start, best effort, calls `rebuildWebdavRules` so existing installs get the `.trash` deny rule).

- [ ] **Step 1: Write failing tests** in `files_test.go` for the pure helpers only (the repo's api tests are function-level): `TestFileErrorMapping` (`ErrNotAllowed`→404, `ErrExists`→409 "A file with that name is already here.", `ErrBadName`→400, module down→503), `TestContentDispositionEscapesNames` (quotes, unicode, CR/LF removed).
- [ ] **Step 2: Run** `go test ./internal/api -run 'FileErrorMapping|ContentDisposition' -v` — expect FAIL.
- [ ] **Step 3: Implement** `files.go` as thin wiring; map errors in one function `fileError(err) error`; reuse one `*filebrowser.Index` on the `Server`.
- [ ] **Step 4: Run** `go test ./... ` from `backend/` and `go vet ./...` — expect PASS.
- [ ] **Step 5: Commit** `git commit -m "Expose the file browser to employees through the portal API"`

### Task 6: Upload size limit in nginx

**Files:**
- Modify: `nginx/templates/default.conf.template`, `frontend/nginx.conf`, and whichever generator writes the HTTPS server block (`backend/internal/proxy/nginx.go`, search `server/*.conf`) — find all places that apply `client_max_body_size` to `/api/` (today 30m, sized for wiki attachments).

- [ ] **Step 1:** Add a `location = /api/portal/files/upload` with `client_max_body_size 2g;`, `proxy_request_buffering off;`, long `proxy_read_timeout`/`proxy_send_timeout`, proxied the same way as `/` in each place found; keep the 30m default elsewhere.
- [ ] **Step 2:** Check the proxy package tests (`go test ./internal/proxy -v`) and update expectations for any generated config that changed.
- [ ] **Step 3: Verify for real** on the local dev stack (Task 8 setup): upload a 200 MB file over HTTP, then with HTTPS mode on; expect success both times and a 30 MB+ file to a wiki attachment still limited as before.
- [ ] **Step 4: Commit** `git commit -m "Allow large file uploads to the web file browser"`

### Task 7: Frontend store and page

**Files:**
- Create: `frontend/src/stores/files.ts`, `frontend/src/components/FileBrowser.vue`, `frontend/src/components/FileTrash.vue`, `frontend/tests/unit/files.test.ts`
- Modify: `frontend/src/views/portal/Files.vue` (tabs), `frontend/src/api/client.ts` (add `putFile(path, file, onProgress?)`)

**Interfaces:**
- Produces: `useFilesStore()` with state `path: string`, `items: FileItem[]`, `results: FileItem[] | null`, `partial: boolean`, `trash: TrashItem[]`, `loading`, `error: string`; actions `open(path)`, `search(q)` (debounced 250 ms by the caller, ignores stale responses), `upload(files: File[])` (sequential, per-file progress), `newFolder(name)`, `rename(item, name)`, `remove(item)`, `loadTrash()`, `restore(id)`. Types `FileItem {name,label?,dir,size,modified}` mirror Task 3's `Item`.
- Page: tabs **My files** (default) / **Connect as a drive** (existing `FileShareGuide`, unchanged). My files has the search box, breadcrumb (`My files › docs › 2026`), a list with name/size/modified, `Upload` + `New folder`, drag-and-drop, row actions Download/Rename/Delete, a **Trash** link, empty state "Nothing here yet — drag files in or press Upload", partial-search note "Showing the first 100 matches — try a longer name", and a plain-sentence error line with Retry.

- [ ] **Step 1: Write failing tests** in `files.test.ts` (mock `fetch`, as in the other unit tests): `open builds the right query and fills items`, `search ignores a slower earlier response`, `upload sends one PUT per file with encoded path and name`, `delete refreshes the list`, `503 shows the file-share-not-available sentence`, `names with # ? % & survive the query string`.
- [ ] **Step 2: Run** `cd frontend && npm test -- files` — expect FAIL.
- [ ] **Step 3: Implement** the store, `putFile`, the two components and the tabbed `Files.vue`; keep styling to existing CSS variables.
- [ ] **Step 4: Run** `npm test` and `npm run build` — expect PASS and a clean type-check.
- [ ] **Step 5: Commit** `git commit -m "Add the web file browser page to the employee portal"`

### Task 8: Real-behavior verification and docs

**Files:**
- Modify: `frontend/tests/browser/workspace.spec.ts` (or add `files.spec.ts` beside it, matching how that suite logs in), `README.md` (File Share section: the web view, Trash, 30 days, what people can see).

- [ ] **Step 1: Run the real stack** (local dev stack; install File Share via the install POST, not `--build`): create two users in different groups, log in as each in the portal.
- [ ] **Step 2: Check by hand and in the browser test:** upload, download (bytes equal), new folder, rename, delete → appears in Trash → restore; search finds a file in `shared` and in the user's folder but never the other user's; a typed URL to the other user's path returns 404; a file made in the web view appears in the mounted OS/WebDAV drive and vice versa; the OS drive does **not** list `.trash` contents (check whether the folder *name* shows at the drive root — hacdias may still list it; if so, record that in the README as known and cosmetic).
- [ ] **Step 3:** Add the browser test covering upload → search → delete → restore for one user, plus "other user's file is not found by search".
- [ ] **Step 4: Run** `npm run test:browser` (or the repo's documented browser-test command) — expect PASS.
- [ ] **Step 5: Commit** `git commit -m "Test the web file browser against the real file share and document it"`. Ask before pushing, tagging a release, or deploying.

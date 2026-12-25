# Office Module Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Employees edit Word, Excel and PowerPoint files from the portal Files page, together, saved back to the shared drive.

**Architecture:** An `office` module runs ONLYOFFICE, served under the main site at `/office-editor/`. The platform backend builds the signed editor config, serves the file to ONLYOFFICE and writes saves back through `filebrowser`, so folder permissions are the existing ones. A small database table remembers which file version each open editor started from, so outside changes are never overwritten.

**Tech Stack:** Go (huma, pgx), Vue 3 + Pinia, nginx, Docker Compose, `onlyoffice/documentserver:10.0.0`.

**Spec:** `docs/superpowers/specs/2026-12-25-office-module-design.md`

## Global Constraints

- Image: `onlyoffice/documentserver:10.0.0@sha256:ca17889f10b11141cc6441836aebdd2835cf3e1b49681b2fd6e155c94b7850b3`.
- Module id `office`; `mem_limit: 2g`; `needs_disk_mb: 4096`; the repo's `x-logging` block on every service.
- Needs `fileshare-webdav`. No settings the administrator sees.
- Editable: `.docx`, `.xlsx`, `.pptx` only.
- Blank documents use Arial (Latin and complex-script font).
- Nothing is silently overwritten or recreated. No one reaches a file they could not reach on the Files page.
- Every UI string in `en.json`, `fa.json`, `fr.json`, `es.json`.
- Work on branch `office-module`. Commits under Majid's name only, no co-author or AI trailers. No release tags.

## Review Focus

1. The person (or ONLYOFFICE) saves while Shared files is restarting (it restarts when accounts change): the save must report failure so it is retried, never report success. Test in Task 6.
2. File names with spaces, `#`, `%`, `&`, Persian letters: open and save the same file. Test in Task 4.
3. The person was moved to another group, or disabled, with the editor open: their edits go to their own folder, not into the old group's. Test in Task 6.
4. The same file opened by a second person after a Ctrl+S: joins the same session, not a second one. Test in Task 5.
5. A 0-byte or damaged `.docx`: a plain error in the editor page, the file untouched. Checked in Task 9.

---

### Task 1: Path routes can strip their prefix

ONLYOFFICE under a sub-path needs the prefix removed and announced in `X-Forwarded-Host`.

**Files:**
- Modify: `backend/internal/modules/manifest.go` (`PathRoute`), `backend/internal/modules/lifecycle.go` (`pathRouteTargets`), `backend/internal/proxy/nginx.go` (`PathRouteTarget`, `SetPathRoutes`)
- Test: `backend/internal/proxy/routes_test.go`

**Interfaces:**
- Produces: `PathRoute.StripPrefix bool` (yaml `strip_prefix`), `PathRouteTarget.StripPrefix bool`.

- [ ] **Step 1:** Write `TestPathRouteStripPrefix`: for `{Path: "/office-editor", Upstream: "x:80", StripPrefix: true}` the written snippet contains `location /office-editor/ {`, `rewrite ^/office-editor/(.*)$ /$1 break;`, `proxy_set_header X-Forwarded-Host $http_host/office-editor;` and `client_max_body_size 100m;`. A target without `StripPrefix` contains none of the last three.
- [ ] **Step 2:** `cd backend && go test ./internal/proxy/ -run StripPrefix` → FAIL (unknown field).
- [ ] **Step 3:** Add the fields and the three lines in `SetPathRoutes`.
- [ ] **Step 4:** `go test ./internal/proxy/ ./internal/modules/` → PASS.
- [ ] **Step 5:** Commit `Path routes can strip their prefix`.

### Task 2: The `office` module

**Files:**
- Create: `modules/office/manifest.yaml`, `modules/office/docker-compose.yaml`
- Modify: `backend/internal/modules/manifest.go`, `backend/internal/modules/lifecycle.go` (`Install`), `frontend/src/locales/*.json` (`modules.office.name`, `.description`)
- Test: `backend/internal/modules/fit_test.go` or a new `requires_test.go`

**Interfaces:**
- Produces: `Manifest.Requires []string` (yaml `requires`); `missingRequirement(requires []string, installed func(id string) bool) string` returning the first missing id or `""`. Config key `jwt_secret` (`type: secret`, `hidden: true`). Container `itp-office-onlyoffice-1`, port 80.

- [ ] **Step 1:** Test `TestMissingRequirement`: `["fileshare-webdav"]` with nothing installed returns `"fileshare-webdav"`; with it installed returns `""`. Run → FAIL.
- [ ] **Step 2:** Implement, and make `Install` fail with `Install Shared files first.` (use the required module's manifest name). Add `Hidden bool` to `ConfigField` (yaml and json `hidden`) if it is not there; `ModuleStore.vue` already filters on `f.hidden`.
- [ ] **Step 3:** Manifest: id `office`, name `Office`, category `collaboration`, version `1.0.0`, `requires: [fileshare-webdav]`, the hidden secret, `path_routes: [{path: /office-editor, service: onlyoffice, port: 80, strip_prefix: true}]`.
- [ ] **Step 4:** Compose: one service `onlyoffice`, `restart: unless-stopped`, env `JWT_SECRET=${jwt_secret}` and `ALLOW_PRIVATE_IP_ADDRESS=true`, networks `default` and `edge`, named volumes for `/var/lib/onlyoffice` and `/var/www/onlyoffice/Data` (unsaved work survives a restart). No `backup_volumes`.
- [ ] **Step 5:** `cd backend && go test ./internal/modules/` → PASS (includes the compose lint).
- [ ] **Step 6:** Install on the local dev stack (POST `/api/modules/office/install`; dev stack only, not the registry). `curl -s -o /dev/null -w '%{http_code}' http://localhost/office-editor/web-apps/apps/api/documents/api.js` → `200`.
- [ ] **Step 7:** Commit `Office module: ONLYOFFICE served at /office-editor`.

### Task 3: Persian in existing documents

Arial and DejaVu Sans render Persian; Calibri, Cambria and Tahoma show disconnected letters.

**Files:**
- Create only if it works: `modules/office/service/Dockerfile` (and then in Task 2's compose `build: ${MODULE_DIR}/service`, image `majidphp/itbox-office:${MODULE_VERSION}`, plus a matrix row in `.github/workflows/publish-images.yml`)
- Create: `scripts/office-fonts-test.py` (writes a docx with one Persian line each in Calibri, Cambria, Tahoma, Arial)

- [ ] **Step 1:** Write the script, open its file in the running editor, screenshot → reproduces the broken letters in three fonts.
- [ ] **Step 2:** In a throwaway container, try in this order, running `documentserver-generate-allfonts.sh` after each: (a) add free fonts that have Arabic-script letters (`fonts-dejavu`, `fonts-noto-core`, Vazirmatn); (b) additionally a substitution that sends complex-script text in the three fonts to one that has the letters.
- [ ] **Step 3:** Accept only if all four lines show joined letters **and** the saved file still names the original fonts (check `word/document.xml`). Do not ship fonts whose licence forbids redistribution.
- [ ] **Step 4:** If accepted, put it in the Dockerfile and re-run Step 1 on the built image. If not, change nothing and write the limit under "Found in the test" in the spec.
- [ ] **Step 5:** Commit `Office: Persian text in Calibri documents` or `Office: record the Persian font limit`, and tell Majid which.

### Task 4: Blank documents and safe writes in the file browser

**Files:**
- Create: `backend/internal/filebrowser/office.go`, `backend/internal/filebrowser/blank/{blank.docx,blank.xlsx,blank.pptx}`, `scripts/make-blank-documents.py`
- Test: `backend/internal/filebrowser/office_test.go` (use `webdavfs/fakedav` as `browser_test.go` does)

**Interfaces:**
- Produces:
  - `(*Browser) Stat(ctx, p string) (clean string, e webdavfs.Entry, err error)`; a folder is `webdavfs.ErrMissing`
  - `(*Browser) Replace(ctx, p string, body io.Reader) error`
  - `(*Browser) SaveCopy(ctx, p string, body io.Reader) (saved string, err error)`
  - `(*Browser) NewDocument(ctx, dir, kind, name string) (saved string, err error)`, kind `docx|xlsx|pptx`, else `ErrBadName`

- [ ] **Step 1:** Tests:
  - `TestSaveCopyNeverUsesTheOriginalName`: with `/ali/a.docx` present, saves `/ali/a (2).docx`, original unchanged; again gives `a (3).docx`; with `a.docx` deleted it still saves `a (2).docx`-style, never `a.docx`.
  - `TestSaveCopyFallsBackToOwnFolder`: folder gone, or path in another group → saved under `/ali/`.
  - `TestReplaceRefusesOtherPeoplesFolders`: `/sara/x.docx` as ali → `webdavfs.ErrNotAllowed`.
  - `TestOddNames`: `گزارش #1 50% & more.docx` round-trips through `Stat`, `Replace`, `SaveCopy`.
  - `TestNewDocument`: new `Report.docx` twice gives `Report.docx` then `Report (2).docx`; bytes start with `PK`.
- [ ] **Step 2:** `go test ./internal/filebrowser/` → FAIL.
- [ ] **Step 3:** Implement; templates via `go:embed`, generated once by the script (python-docx/openpyxl/python-pptx, all theme and default fonts Arial).
- [ ] **Step 4:** `go test ./internal/filebrowser/` → PASS. Commit `File browser: blank documents and safe saves`.

### Task 5: Signed tokens and editor sessions

**Files:**
- Create: `backend/internal/office/token.go`, `backend/internal/office/session.go`, `backend/internal/db/migrations/0034_office_sessions.sql`
- Test: `backend/internal/office/token_test.go`, `session_test.go` (database tests use `internal/testdb`)

**Interfaces:**
- Consumes: Task 4's `Stat`, `Replace`, `SaveCopy`.
- Produces:
  - `Sign(secret []byte, claims any) (string, error)`; `Verify(secret []byte, token string, out any) error` (HS256 only, honours `exp`)
  - `type Session struct{Key, Path, Target string; Size int64; Modified time.Time}`
  - `NewStore(db *pgxpool.Pool)`; `(*Store) Open(ctx, path string, size int64, modified time.Time) (Session, error)`; `Get(ctx, key) (Session, error)`; `Close(ctx, key) error`
  - `(*Store) Save(ctx, b *filebrowser.Browser, key string, body io.Reader) (target string, err error)`

Table: `office_sessions(key text primary key, path text not null, target text not null, size bigint not null, modified timestamptz not null, created timestamptz not null default now(), unique(target, size, modified))`. Keys are 16 random bytes in hex. `Open` deletes rows older than 30 days.

`Save` rule, under a per-key lock: if `target` still has the stored size and modified time, `Replace` it; otherwise (changed, missing, or not allowed) `SaveCopy` and make the copy the new `target`. Then store the new size and time.

- [ ] **Step 1:** Tests: `TestVerifyRejects` (wrong secret, `alg: none`, expired, altered payload). `TestOpenJoinsAfterSave` (open, save, open the same path → same key). `TestSaveReplacesUnchanged`. `TestSaveCopiesWhenChangedOutside` (file rewritten, renamed or deleted between open and save → copy, outside version untouched; second save replaces the copy). Run → FAIL.
- [ ] **Step 2:** Implement. Run `go test ./internal/office/ ./internal/db/` → PASS.
- [ ] **Step 3:** Commit `Office: signed tokens and editor sessions`.

### Task 6: API

**Files:**
- Create: `backend/internal/api/office.go`; register beside `registerFiles` in `api.go`
- Modify: `backend/internal/api/portal.go` if `modules["office"]` needs anything (it is listed already because it has `path_routes`)
- Test: `backend/internal/api/office_test.go`

**Interfaces:**
- Consumes: `s.fileshareClient`, `s.fileBrowser`, `s.employeeGroup`, Tasks 4 and 5.
- Produces:
  - `GET /api/portal/office/config?path=&lang=` (employee cookie) → `{script_url, config}`; `script_url` is `/office-editor/web-apps/apps/api/documents/api.js`
  - `POST /api/portal/office/new` `{path, kind, name}` → `{path}`
  - `GET /api/office/file?t=` and `POST /api/office/callback?t=` (called by ONLYOFFICE)

Values: ONLYOFFICE is given `http://backend:8080/api/office/...`. `config.token` is `Sign(jwt_secret, config)`. The two URL tokens are signed with a different key, `HMAC-SHA256(jwt_secret, "itbox-url")`, with claims `{k, u, use: "file"|"callback", exp}` (file 24h, callback 30 days). `editorConfig.customization.forcesave: true`; `lang` one of `en fa fr es`.

Callback: require a valid JWT signed with `jwt_secret` (body `token`, or `Authorization: Bearer`) and use only its claims. Status 2 and 6: download, then `Save` as the first name in `users` (else the URL token's `u`), with that person's group looked up now; if the account is disabled or gone, save into their own folder. Download only the path and query of `url`, from `ServiceAddr("office","onlyoffice",80)`, dropping a leading `/office-editor`; cap at `maxUploadBytes`. Status 2 and 4 then `Close`. Answer `{"error":0}` only when the save succeeded, `{"error":1}` otherwise.

- [ ] **Step 1:** Tests with a fake download server and `fakedav`: config for another person's file → 404; config for `a.pdf` → 400; module not running → 503; callback unsigned or signed with the wrong key → rejected, file untouched; a valid status 2 replaces the file; a `url` pointing at another host is still fetched from the module's address; share down during save → `error: 1` and session kept; a moved-group user's save lands in their own folder; a `file` token does not work on the callback. Run → FAIL.
- [ ] **Step 2:** Implement. `go test ./...` → PASS.
- [ ] **Step 3:** On the dev stack, confirm `docker exec itp-office-onlyoffice-1 curl -s -o /dev/null -w '%{http_code}' http://backend:8080/api/office/file` answers (not a DNS error).
- [ ] **Step 4:** Commit `Office: open, create and save through the platform`.

### Task 7: Files page and editor page

**Files:**
- Create: `frontend/src/views/portal/Office.vue`
- Modify: `frontend/src/components/FileBrowser.vue`, `frontend/src/stores/files.ts`, `frontend/src/router/index.ts` (route `portal-office`, `/portal/office?path=`), `frontend/src/locales/*.json`
- Test: `frontend/tests/unit/files.test.ts`

**Interfaces:**
- Consumes: Task 6 endpoints.
- Produces: `editable(name: string): boolean` and action `newDocument(kind, name): Promise<string | null>` in `stores/files.ts`.

Behaviour: the editor is offered when `modules.office` is true and `fileshareHostname` is set. Then an editable file's name opens `portal-office` (Download button stays), and the toolbar gets **New** (Document, Spreadsheet, Presentation, then a name), which creates and opens it. Otherwise the page is exactly as before. `Office.vue` loads `script_url` once, creates `DocsAPI.DocEditor`, calls `destroyEditor()` on leave, has a Back to Files link, and shows a plain sentence with that link if loading or `onError` fails.

- [ ] **Step 1:** Tests: `editable('A.DOCX')` true, `editable('a.doc')` and `editable('a.pdf')` false; `newDocument` posts `{path, kind, name}` with the current folder and returns the new path; a failure sets `files.error` and returns null. Run `npm test` → FAIL.
- [ ] **Step 2:** Implement. `npm test && npm run build` → PASS (includes the language parity test).
- [ ] **Step 3:** Commit `Portal: edit and create office documents`.

### Task 8: Stopping the module loses nothing

**Files:**
- Modify: `backend/internal/modules/manifest.go`, `lifecycle.go` (`Disable`, `Uninstall`), `update_safe.go`, `modules/office/manifest.yaml`
- Test: `backend/internal/modules/` (new `beforestop_test.go`)

**Interfaces:**
- Produces: `Manifest.BeforeStop *struct{Service string; Command []string}` (yaml `before_stop`), value `{service: onlyoffice, command: [documentserver-prepare4shutdown.sh]}`; `(*Manager) beforeStop(ctx, manifest)` using `docker.Exec` on `ContainerName(id, service)`. A failure is logged and does not block stopping.

- [ ] **Step 1:** Test the manifest parses `before_stop`. Run → FAIL. Implement and call it before every `ComposeDown`/recreate of the module. `go test ./internal/modules/` → PASS.
- [ ] **Step 2:** On the dev stack: type in an open document, without saving disable the module → the text is in the file on the share. Repeat with `docker restart itp-office-onlyoffice-1`, then close the editor → the text is there. Fix before continuing if not.
- [ ] **Step 3:** Commit `Office: save open documents before stopping`.

### Task 9: Prove it in a real browser

**Files:**
- Create: `frontend/tests/live/office.spec.ts` (follow the existing live tests)

- [ ] **Step 1:** Through the platform's address, as two employees: new document, both type, Ctrl+S, both close; the drive copy (fetched over WebDAV) contains both texts. Same open-edit-save for a spreadsheet and a presentation. Replace a file over WebDAV while open → both versions exist. A third employee from another group cannot open a group file. A 0-byte `.docx` shows the error and stays 0 bytes. Persian typed in a new document is joined.
- [ ] **Step 2:** Turn HTTPS mode on and repeat open and save.
- [ ] **Step 3:** 25 editor tabs open at once: all editable (the old 20 limit is gone). Record peak memory with `docker stats`.
- [ ] **Step 4:** Fresh install: note whether the editor restarts itself a few minutes after first start. If it does, make the portal treat the module as not ready until it has (a `healthcheck` in compose), and re-check.
- [ ] **Step 5:** Read the licence files and added terms in the image; report to Majid in plain words what we must display or may not remove. Do not remove the ONLYOFFICE logo.
- [ ] **Step 6:** Add one row for Office to `docs/business/offer.md` only if Majid says so (the folder is untracked). Add the measured minimum memory to the spec.
- [ ] **Step 7:** `cd backend && go test ./...`, `cd frontend && npm test && npm run build` → PASS. Commit `Office: live browser test and measured limits`.

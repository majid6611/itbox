# Module Access by Group Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** An admin decides which modules each group can use, and the server refuses everything else.

**Architecture:** A new `internal/access` package holds the one rule. The backend applies it to its own portal routes with a chi middleware, and nginx applies it to module paths and device-facing module addresses through `auth_request` against `/api/internal/access`. No module service changes and no module version bumps.

**Tech Stack:** Go (huma, chi, pgx), nginx 1.27, Vue 3 + Pinia.

**Spec:** `docs/superpowers/specs/2026-12-27-group-module-access-design.md`

## Global Constraints

- Governed module IDs, in this order: `fileshare-webdav`, `calendar-radicale`, `contacts-radicale`, `wiki`, `chat`, `tasks`, `meeting-transcripts`. Nothing else is ever checked. In particular `video-jitsi` gets no check.
- Only unticked boxes are stored. Nothing unticked means behaviour identical to today, with no directory lookups.
- Several groups: allowed if any group has the module. No group: everything. Admin unaffected.
- Group membership cache: at most 30 seconds.
- No login is ever deleted or changed by this feature.
- UI text in all four languages (`frontend/src/locales/{en,fr,es,fa}.json`).
- Never compile on a server. Commits carry no Claude attribution. No push or release without being asked.
- Work on branch `group-module-access`, not on `main`.
- Go tests run in a `golang:1.26` container with the Docker socket, the Docker CLI and Compose plugin mounted, `TEST_DOCKER=1`, and a throwaway `postgres:16` as `TEST_DATABASE_URL`, with `go test -p 1 ./...`. Test networks on this laptop need an explicit `--subnet`; add it with a wrapper around `docker`, not in test code.
- Frontend tests run in a `node:22-alpine` container: `npm ci && npm test && npm run build`.

## Review Focus

1. A large upload to the network drive through a checked address: it must not be refused as too large by the check itself (Task 4).
2. The directory is stopped or unreachable: allow when nothing is unticked, refuse otherwise (Task 1).
3. A phone sends the user name with different capitals: same decision as lowercase (Task 2).
4. Network-drive requests without a user name, or with a broken `Authorization` header: passed to the module, which asks for sign-in (Tasks 2 and 4).
5. A person removed from their last allowing group while chat is open: disconnected, not only hidden (Tasks 3 and 7).

---

### Task 1: The rule and its storage

**Files:**
- Create: `backend/internal/access/access.go`, `backend/internal/db/migrations/0036_module_access.sql`
- Test: `backend/internal/access/access_test.go`

**Interfaces:**
- Produces:
  - `var Modules []string` (the seven IDs above); `func Governed(moduleID string) bool`
  - `type Off struct { Group string `json:"group"`; Module string `json:"module"` }`
  - `type GroupLister func(ctx context.Context) ([]directory.Group, error)`
  - `func New(db *pgxpool.Pool, groups GroupLister) *Checker`
  - `func (c *Checker) Denied(ctx context.Context, username string) ([]string, error)` (module IDs, `Modules` order)
  - `func (c *Checker) Allowed(ctx context.Context, username, moduleID string) (bool, error)`
  - `func (c *Checker) DeniedUsers(ctx context.Context, moduleID string) ([]string, error)` (sorted, only people who are in a group)
  - `func (c *Checker) List(ctx context.Context) ([]Off, error)`
  - `func (c *Checker) Replace(ctx context.Context, modules []string, off []Off) error` (replaces only rows of the named modules, in one transaction)
  - `func (c *Checker) DeleteGroup(ctx context.Context, group string) error`
  - `func (c *Checker) Invalidate()`
  - A nil `*Checker` allows everything.

Table: `module_access_off (group_name TEXT, module_id TEXT, PRIMARY KEY (group_name, module_id))`.

- [ ] **Step 1: Write failing tests** (`testdb.New` + `db.Migrate`, a fake `GroupLister` that counts calls)

| Test | Setup | Assertion |
|---|---|---|
| `TestNothingOffNeverAsksDirectory` | no rows, lister returns an error | `Allowed("dana","chat")` is true, nil; 0 lister calls |
| `TestAnyGroupAllows` | dana in `a`,`b`; off `(a,chat)` | allowed |
| `TestEveryGroupOffDenies` | off `(a,chat)`,`(b,chat)` | denied; `wiki` allowed; `Denied` = `["chat"]` |
| `TestNoGroupGetsEverything` | off rows exist, user in no group | `Denied` is empty |
| `TestUngovernedNeverDenied` | off row `(a,video-jitsi)` inserted directly | `Allowed(..,"video-jitsi")` true |
| `TestDirectoryDownRefusesOnlyWhenSomethingOff` | off `(a,chat)`, lister errors | `Allowed` returns false and an error |
| `TestUsernameCaseIgnored` | member `dana` | `Allowed("DANA",..)` equals `Allowed("dana",..)` |
| `TestCacheAndInvalidate` | change membership in the fake | old answer until `Invalidate()`, then new |
| `TestReplaceKeepsOtherModules` | rows for `chat` and `wiki`; `Replace(["chat"], nil)` | `wiki` row remains |
| `TestDeleteGroup` | rows for `a`,`b` | only `b` left |

- [ ] **Step 2:** Run `go test ./internal/access/`. Expected: FAIL (undefined).
- [ ] **Step 3:** Implement. One mutex-guarded cache of the off set and memberships with a load time.
- [ ] **Step 4:** Run `go test ./internal/access/ ./internal/db/`. Expected: PASS.
- [ ] **Step 5: Commit** `Access rule: which modules each group may use`

### Task 2: Enforcement in the backend

**Files:**
- Create: `backend/internal/api/access.go`
- Modify: `backend/internal/api/api.go` (field `Access *access.Checker`, middleware, routes), `backend/internal/api/portal.go` (`/api/portal/modules`), `backend/cmd/server/main.go` (construct the checker with `directoryClient(ctx).ListGroups`)
- Test: `backend/internal/api/access_test.go`

**Interfaces:**
- Consumes: Task 1.
- Produces:
  - `func (s *Server) accessMiddleware(next http.Handler) http.Handler`
  - `func (s *Server) handleAccessCheck(w http.ResponseWriter, r *http.Request)` on `GET /api/internal/access?module=<id>&by=session|basic`
  - `PortalModulesOutput.Body.Denied []string` (`json:"denied"`)

Middleware: prefixes `/api/portal/files` and `/api/portal/office` map to `fileshare-webdav`, `/api/portal/calendar` to `calendar-radicale`, `/api/portal/contacts` to `contacts-radicale`. A prefix matches the path itself or the path followed by `/`. It must be a chi middleware so that the raw upload route is covered.

Check endpoint: 204 allow, 403 deny, never 401. No session or no user name: 204. Directory error: 403.

- [ ] **Step 1: Write failing tests** (router with a real session store and a fake lister; dana denied all seven)
  - `TestPortalRoutesRefused`: `GET /api/portal/files`, `PUT /api/portal/files/upload`, `POST /api/portal/office/new`, `GET /api/portal/calendar/events`, `GET /api/portal/contacts` each return 403; `GET /api/portal/me` returns 200.
  - `TestLookalikePathNotMatched`: `/api/portal/filesystem` is not 403.
  - `TestAccessCheckSession`: `by=session` with dana's cookie 403; with an allowed user 204; no cookie 204; expired cookie 204.
  - `TestAccessCheckBasic`: `by=basic` with `Basic base64("dana:x")` 403; `"DANA:x"` 403; no header, `Basic !!!`, `Bearer t` each 204.
  - `TestPortalModulesHidesDenied`: `denied` lists dana's modules, `modules.chat` is false, `calendar_available` false, `fileshare_hostname` empty, `video_call_base_url` unchanged.
- [ ] **Step 2:** Run `go test ./internal/api/ -run 'PortalRoutes|Lookalike|AccessCheck|PortalModulesHides'`. Expected: FAIL.
- [ ] **Step 3:** Implement. `/api/internal/*` is already 404 from outside (`nginx/templates`), so the endpoint needs no key.
- [ ] **Step 4:** Run `go test ./internal/api/`. Expected: PASS.
- [ ] **Step 5: Commit** `Refuse portal requests for modules the person's groups don't have`

### Task 3: Admin API, group changes and open chats

**Files:**
- Modify: `backend/internal/api/access.go`, `api.go` (register), `groups.go` (delete), `users.go` (set groups), `backend/internal/docker/client.go`
- Test: `backend/internal/api/access_test.go`

**Interfaces:**
- Consumes: Tasks 1 and 2.
- Produces:
  - `GET /api/access` returns `{modules:[{id,name}], groups:[string], off:[Off]}`; `modules` lists only installed governed ones.
  - `PUT /api/access` with `{off:[Off]}`: replaces the rows of installed governed modules. 400 for an unknown group or a module not in that list. Admin session required.
  - `func (c *docker.Client) RestartContainer(ctx context.Context, name string) error`
  - `func (s *Server) revokingChat(ctx context.Context, change func() error) error`: compares `DeniedUsers("chat")` before and after `change` (invalidating the cache), and restarts `ContainerName("chat","chat")` only if someone new appears.

`revokingChat` wraps: `PUT /api/access`, set-user-groups, delete-group. Delete-group also calls `Access.DeleteGroup`. A failed restart is returned to the admin as an error saying the change is saved and chat must be restarted.

Creating a user or a group must also call `Access.Invalidate()`; otherwise a new person counts as being in no group, and so gets everything, for up to 30 seconds. Add `TestNewUserIsRestrictedAtOnce`: fill the cache, create a user in an unticked group, the next check is 403.

- [ ] **Step 1: Write failing tests**
  - `TestAccessAPIRequiresAdmin`: GET and PUT without session are 401.
  - `TestAccessRoundTrip`: PUT then GET returns the same rows.
  - `TestAccessRejectsUnknown`: unknown group 400; module `video-jitsi` 400; nothing stored.
  - `TestRevokingChatRestartsOnlyOnNewDenial` (restart behind a func field): unticking chat for dana's only group restarts once; ticking it restarts 0 times; unticking wiki restarts 0 times; moving dana out of the allowing group restarts once.
- [ ] **Step 2:** Run `go test ./internal/api/ -run 'AccessAPI|AccessRoundTrip|AccessRejects|RevokingChat'`. Expected: FAIL.
- [ ] **Step 3:** Implement. No restart when chat is not installed and running.
- [ ] **Step 4:** Run `go test ./internal/api/`. Expected: PASS.
- [ ] **Step 5: Commit** `Admin API for module access; cut off chat when it is taken away`

### Task 4: The check in nginx

**Files:**
- Modify: `backend/internal/proxy/nginx.go`, `backend/internal/modules/lifecycle.go` (`routeTargets`, `pathRouteTargets`), `backend/internal/modules/https.go` (`ApplyHTTPS`)
- Test: `backend/internal/proxy/access_test.go`, `backend/internal/proxy/access_docker_test.go`, `backend/internal/modules/routes_access_test.go`

**Interfaces:**
- Consumes: the check endpoint of Task 2.
- Produces: `RouteTarget.Access string` and `PathRouteTarget.Access string` (a module ID, empty for no check).

Which routes: `RouteTarget.Access` for the primary route (`Name == ""`) of `fileshare-webdav`, `calendar-radicale`, `contacts-radicale`. `PathRouteTarget.Access` for paths starting `/api/portal/` of a governed module.

Each checked server block (HTTP, HTTPS and the private VPN port) gets one internal location; each checked path gets its own, named uniquely, because all path files share one server block:

```nginx
location = /_access/<module> {
    internal;
    resolver 127.0.0.11 valid=10s;
    set $access "http://backend:8080";
    proxy_pass $access/api/internal/access?module=<module>&by=<session|basic>;
    proxy_pass_request_body off;
    proxy_set_header Content-Length "";
    client_max_body_size 0;
}
```

with `auth_request /_access/<module>;` in the location it guards. `ApplyHTTPS` must now also call `SetPathRoutes` for every running module, including those with no host routes, so that an upgraded install gains the check at start.

- [ ] **Step 1: Write failing tests**
  - `TestCheckedRoutesGetAuthRequest`: the config for an `Access` route has `auth_request` in every server block that proxies (private, HTTP, HTTPS); a route without `Access` has none.
  - `TestRouteTargetsAccess`: calendar, contacts and fileshare primary routes set; `video-jitsi` and `voip` not; chat's `/api/portal/chat` set, tasks' `/api/tasks` not.
  - `TestApplyHTTPSRewritesPathRoutes`: with a running `tasks` row, its paths file exists afterwards and contains `auth_request`.
  - `TestDockerAccessThroughNginx` (real `nginx:1.27-alpine`, a stub container as `backend` that answers 403 for `dana`, a stub upstream): request as dana 403; as sam 200; no `Authorization` 200; a 5 MB `PUT` as sam 200; `MOVE` with a `Destination` header as sam reaches the upstream with that header; `OPTIONS` without a user 200; with the backend stopped, 500 and nothing reaches the upstream; requesting `/_access/fileshare-webdav` directly 404.
- [ ] **Step 2:** Run `go test ./internal/proxy/ ./internal/modules/`. Expected: the four new tests FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run `go test -p 1 ./internal/proxy/ ./internal/modules/`. Expected: PASS.
- [ ] **Step 5: Commit** `nginx asks the platform before passing a request to a module`

### Task 5: Admin screen

**Files:**
- Create: `frontend/src/components/AccessTable.vue`
- Modify: `frontend/src/views/Users.vue`, the four locale files
- Test: `frontend/tests/unit/access.test.ts`

**Interfaces:**
- Consumes: `GET`/`PUT /api/access`.

A card titled "Access" below Groups: groups as rows, installed modules as columns, every box ticked unless in `off`, one Save button, the line "People in no group can use everything." Hidden when there are no groups or no governed modules. Each box has an accessible name "<group>: <module>". Column names reuse the existing module names (`i18n/modules.ts`); Files is labelled "Files and office documents".

- [ ] **Step 1: Write failing tests**: boxes reflect `off`; unticking one and saving sends exactly that pair; a failed save shows the server's message and keeps the boxes as set; reloading the groups (group added) shows the new row fully ticked.
- [ ] **Step 2:** Run `npm test`. Expected: FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run `npm test && npm run build`. Expected: PASS, including the language-key parity test.
- [ ] **Step 5: Commit** `Users page: choose modules per group`

### Task 6: What a blocked person sees

**Files:**
- Modify: `frontend/src/stores/portalModules.ts` (state `denied: string[]`), `frontend/src/router/index.ts` (`meta.module`, refresh on portal navigation), `frontend/src/App.vue`, `frontend/src/views/portal/Home.vue` if any panel still shows, the four locale files
- Test: `frontend/tests/unit/access.test.ts`

`meta.module`: `portal-files` and `portal-office` `fileshare-webdav`; `portal-calendar` `calendar-radicale`; `portal-contacts` `contacts-radicale`; `portal-wiki` `wiki`; `portal-chat` `chat`; `portal-tasks` and `portal-task-board` `tasks`; `portal-transcripts` `meeting-transcripts`. When `meta.module` is in `denied`, `App.vue` shows "You don't have access to this." in place of the page.

- [ ] **Step 1: Write failing tests**: with `denied: ['chat']`, the chat menu link is absent, `/portal/chat` shows the message and the chat view is not mounted, so no chat connection opens; `/portal/wiki` renders normally.
- [ ] **Step 2:** Run `npm test`. Expected: FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run `npm test && npm run build`. Expected: PASS.
- [ ] **Step 5: Commit** `Portal: say so when a module isn't available to you`

### Task 7: Real clients and docs

**Files:**
- Modify: `README.md`, the spec's status line

A throwaway server (Docker inside Docker, as used for the backup fix) with identity, drive, calendar, contacts, chat, wiki, tasks and video. Users `dana` (group `warehouse`) and `sam` (group `office`). Driver scripts live in the scratchpad.

- [ ] **Step 1: Upgrade check.** Install the modules with the `main` backend image, then start the branch image. Expected: every module address has `auth_request` without reinstalling, and everything still works for dana.
- [ ] **Step 2: Untick all for `warehouse` except contacts.** Expected for dana: 403 on calendar sync (`PROPFIND`), drive (`rclone lsd` over WebDAV), portal files, wiki, chat, tasks; 200 on contacts sync and portal contacts. Expected for sam: all 200.
- [ ] **Step 3: Private visibility.** Set the drive to private and repeat through the VPN port. Expected: same results.
- [ ] **Step 4: Open chat.** Keep dana's chat WebSocket open, untick chat, post as sam. Expected: dana's socket closes, receives nothing, and reconnecting gets 403.
- [ ] **Step 5: Tick everything again.** Expected: dana syncs with the same password, data intact.
- [ ] **Step 6: Guest video.** With no sign-in, load the video address and join a room. Expected: 200 and the page loads, unchanged.
- [ ] **Step 7:** Remove the throwaway server. Add a short README note (what it covers, no-group rule, video not covered). Run all Go and frontend tests. Expected: PASS.
- [ ] **Step 8: Commit** `Document module access by group`

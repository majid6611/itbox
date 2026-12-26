# Tasks Module Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A small Trello-style board for teams, installed as the `tasks` module.

**Architecture:** One Go service on the platform's Postgres, shaped like `modules/meeting-transcripts/service`. Pages live in the platform's Vue app and poll the service for changes.

**Tech Stack:** Go 1.26 (net/http, pgx, go-ldap), Postgres 16, Vue 3 + Pinia, SortableJS.

**Spec:** `docs/superpowers/specs/2026-12-26-tasks-module-design.md`

**Status (2026-12-26):** all nine tasks built on `tasks-module` and reviewed
once; not merged or pushed. Load results:
`2026-12-26-tasks-module-results.md`. Not checked: a real phone, a slow
network, a full platform backup and restore, the wording in French, Spanish and
Persian by a native speaker.

**Known small issues, left for later:**
- A disabled person still counts as a board's remaining admin; the platform
  admin can appoint another.
- "Could not load" stays above a board that loaded on the next try.
- A new task's title is lost if adding it fails.
- Closing or archiving a card drops unsaved edits without asking.
- A directory error can hide a later error in the members window.
- With "Only my tasks" on, a card dropped last goes to the end of the whole
  column.
- A NUL character in a title, or a board deleted at the moment it is read,
  answers with a general error.
- A just-deleted user can be re-added for up to 30 seconds.

## Global Constraints
- Module id `tasks`, version `1.0.0`, `requires: [ldap-openldap]`, image `majidphp/itbox-tasks`.
- No Go or Node on the host: build and test in containers.
- Card title 1–200 characters, description 0–5,000. Board and column names 1–60.
- A board keeps at least one admin and one column. Non-members get 404.
- Platform admin never receives card titles or descriptions.
- All text in en, fr, es, fa. Errors the API returns are plain sentences in `{"detail": ...}`.
- All endpoints sit below `/api/portal/tasks/` or `/api/tasks/` (the gateway forwards only what is below a path).
- One new frontend dependency only: `sortablejs`.
- Commits carry only the user's name. No push or merge without being asked.

## Review Focus
1. Two people move cards in one column at once: every card stays, positions stay 0..n-1. (Task 2)
2. A move or edit aimed at a column or card that just went away: a clear refusal, page reloads the board. (Task 2)
3. A person removed from a board while it is open: next request gets 404 and the page returns to the list. (Tasks 1, 5)
4. The directory is down: existing boards keep working; only adding people fails, with a message. (Task 1)
5. Persian (right to left): dragging puts the card where it was dropped. (Task 6)

---

### Task 1: Service, schema, boards and members

**Files:**
- Create: `modules/tasks/service/{main.go,go.mod,go.sum,Dockerfile}`
- Create: `modules/tasks/service/internal/{auth,dbx,directory}` copied from the transcripts service, `dbx/migrations/0100_tasks.sql`
- Create: `modules/tasks/service/internal/app/{app.go,boards.go,app_test.go}`

**Interfaces:**
- `directory.Users(ctx, pool) ([]string, error)`: all usernames, lowercase, sorted; `nil, nil` when the directory is not installed.
- `app.App{DB *pgxpool.Pool; People func(ctx) ([]string, error)}`, `(*App).Handler() http.Handler`.
- Tables: `task_boards(id, name, version bigint, created_by, created_at)`, `task_members(board_id, username, is_admin)`, `task_columns(id, board_id, name, position)`, `task_cards(id, board_id, column_id, title, description, assignee, due date, position, rev, archived_at, source default 'manual', source_ref, created_by, created_at, updated_at)`. Boards cascade to the rest.
- `(*App).change(ctx, boardID, user string, needAdmin bool, fn func(pgx.Tx) error) error`: locks the board row, checks membership, runs `fn`, adds 1 to `version`. Every board mutation goes through it.
- Endpoints under `/api/portal/tasks`: `GET /boards`, `POST /boards {name}`, `PATCH|DELETE /boards/{id}`, `PUT /boards/{id}/members/{user} {admin}`, `DELETE /boards/{id}/members/{user}`, `GET /people`.

- [ ] **Step 1:** Write failing tests (fixture as in the transcripts `app_test.go`, own schema per test):
  `TestCreatorIsAdminWithThreeColumns`, `TestStrangerGets404`, `TestMemberCannotAdminister` (403), `TestLastAdminCannotLeaveOrStepDown` (409), `TestRemovedMembersCardsAreUnassigned`, `TestOnlyDirectoryPeopleCanBeAdded` (400; disabled user also 400), `TestDirectoryDownStillServesBoards` (People errors: list 200, add 503).
- [ ] **Step 2:** Run `go test ./...` in a Go container with a throwaway Postgres (`TEST_DATABASE_URL`). Expected: FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run again. Expected: PASS, `go vet` clean.
- [ ] **Step 5:** Commit `Tasks: boards and members`.

### Task 2: Columns, cards and order

**Files:** Create `internal/app/{columns.go,cards.go,order.go,cards_test.go}`.

**Interfaces:**
- `GET /boards/{id}?since=<version>`: 204 if unchanged, else `{id,name,version,admin,members:[{username,admin,disabled}],columns:[{id,name,cards:[{id,title,assignee,due,has_description,rev}]}]}`. Cards in order, archived left out, descriptions left out.
- `POST /boards/{id}/columns {name}`, `PATCH /boards/{id}/columns/{col} {name}`, `POST .../columns/{col}/move {before: id|null}`, `DELETE .../columns/{col}?to={id}`.
- `POST /boards/{id}/cards {column_id,title}`, `GET /cards/{card}`, `PATCH /cards/{card} {rev,title,description,assignee,due}`, `POST /cards/{card}/move {column_id, before: id|null}`.
- `order(ids []int64, moving int64, before *int64) []int64`: pure; `before` unknown or nil puts it last.

- [ ] **Step 1:** Failing tests: `TestOrder` (table), `TestMoveWithinAndBetweenColumnsPersists` (re-read board), `TestConcurrentMovesKeepEveryCard` (20 goroutines; all cards present, positions 0..n-1), `TestColumnReorderIsAdminOnly`, `TestRemovingColumnNeedsATargetForItsCards` (409 without `to`; archived cards move too), `TestLastColumnStays`, `TestStaleSaveIsRefused` (409, body carries the current card), `TestAssigneeMustBeMember`, `TestMoveToMissingColumn` (409), `TestCardOfAnotherBoardIs404`, `TestSinceCurrentVersionIs204`, length limits.
- [ ] **Step 2:** Run. Expected: FAIL.
- [ ] **Step 3:** Implement. Renumber the affected columns with one `UPDATE ... FROM unnest` each.
- [ ] **Step 4:** Run. Expected: PASS.
- [ ] **Step 5:** Commit `Tasks: columns, cards and ordering`.

### Task 3: Archive, platform admin, deleted users

**Files:** Create `internal/app/{archive.go,admin.go,archive_test.go}`; modify `backend/internal/api/users.go` (user deletion) with a test beside it.

**Interfaces:**
- `POST /cards/{card}/archive`, `POST /cards/{card}/restore`, `DELETE /cards/{card}` (board admin, archived only), `GET /boards/{id}/archived`.
- Admin cookie `itp_session`: `GET /api/tasks/boards` → `[{id,name,admins,members,cards}]`, `PUT /api/tasks/boards/{id}/admins/{user}`, `DELETE /api/tasks/boards/{id}`, `GET /api/tasks/people`.
- Core: deleting a user removes their `task_members` rows, clears `task_cards.assignee` and bumps those boards' versions, only when the tables exist.

- [ ] **Step 1:** Failing tests: `TestMemberArchivesAndRestoresAtTheBottom`, `TestOnlyBoardAdminDeletesAndOnlyArchived` (403, 409), `TestAdminListHasNoCardText`, `TestAdminCanRescueBoardWithoutAdmin`, `TestEmployeeCookieCannotUseAdminRoutes`, and in core `TestDeletingUserLeavesTaskBoards` (also passes with no task tables).
- [ ] **Step 2:** Run. Expected: FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run service and backend tests. Expected: PASS.
- [ ] **Step 5:** Commit `Tasks: archive, admin rescue, user deletion`.

### Task 4: Package the module

**Files:** Create `modules/tasks/{manifest.yaml,docker-compose.yaml}`; modify `.github/workflows/{ci.yml,publish-images.yml}`, module name and description in `frontend/src/locales/*.json`.

**Interfaces:** `path_routes` `/api/portal/tasks` and `/api/tasks` → `app:8080`; `internal_panel: /tasks-admin`; `needs_database: true`. `mem_limit: 128m` for now (the module lint requires one); Task 8 sets the final figure.

- [ ] **Step 1:** Write both files; add `tasks` to the CI matrix and image publishing.
- [ ] **Step 2:** Run `go test ./internal/modules/` in `backend`. Expected: PASS.
- [ ] **Step 3:** `docker build modules/tasks/service`. Expected: builds.
- [ ] **Step 4:** Commit `Tasks: module package`.

### Task 5: Portal pages

**Files:** Create `frontend/src/views/portal/{TaskBoards.vue,TaskBoard.vue}`, `frontend/src/components/tasks/{CardDialog.vue,BoardMembers.vue,ArchivedCards.vue}`, `frontend/src/tasks.ts`, `frontend/tests/browser/tasks.spec.ts`; modify router, `App.vue`, `Home.vue`, locales.

**Interfaces:** routes `/portal/tasks` and `/portal/tasks/:id`; nav and Home tile when `portalModules.modules.tasks`. `tasks.ts` holds the API types and `useBoard(id)`: load, poll every 5 s with `since`, pause when hidden or dragging, send 404 back to the list.

- [ ] **Step 1:** Failing browser test with a mocked API (pattern: `tests/browser/assets.spec.ts`): create a board; add a card; set assignee and due date; overdue is marked; "Only my tasks"; archive and restore; member sees no column or delete controls; a 409 on save shows the newer text; a 404 returns to the list.
- [ ] **Step 2:** Run the browser tests in the Playwright container. Expected: FAIL.
- [ ] **Step 3:** Implement, using the existing theme tokens. Cards use `content-visibility: auto`.
- [ ] **Step 4:** Run unit tests, build, browser tests. Expected: PASS.
- [ ] **Step 5:** Commit `Tasks: board pages`.

### Task 6: Drag and drop

**Files:** Create `frontend/src/components/tasks/sortable.ts`; modify `TaskBoard.vue`, `CardDialog.vue`, `package.json`, `tasks.spec.ts`.

**Interfaces:** `useSortable(el, {group, handle, disabled, onDrop(itemId, toListId, beforeId)})`. After a drop the DOM change is undone and Vue's data is updated, so the two never disagree; then the move is sent, and a refusal reloads the board. Touch: `delay: 200, delayOnTouchOnly: true`. Columns sortable for board admins only. "Move to" in the card dialog; arrow buttons in the column menu as the keyboard way.

- [ ] **Step 1:** Failing browser tests: drag within a column, drag between columns, admin drags a column, member cannot; each checks the request sent and the order after reload; repeat one drag with `lang=fa`; drag on a touch-emulated phone.
- [ ] **Step 2:** Run. Expected: FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run all frontend tests. Expected: PASS.
- [ ] **Step 5:** Commit `Tasks: drag and drop`.

### Task 7: Platform admin page

**Files:** Create `frontend/src/views/TasksAdmin.vue`, extend `tasks.spec.ts`; modify router, locales.

- [ ] **Step 1:** Failing browser test: lists boards with counts, makes someone admin, deletes a board after confirmation.
- [ ] **Step 2:** Run. Expected: FAIL.
- [ ] **Step 3:** Implement at `/tasks-admin`.
- [ ] **Step 4:** Run. Expected: PASS.
- [ ] **Step 5:** Commit `Tasks: admin page`.

### Task 8: Measure with 500 cards, then set the limit

**Files:** Create `scripts/tasks-load.mjs`, `docs/superpowers/plans/2026-12-26-tasks-module-results.md`; modify `modules/tasks/docker-compose.yaml`.

Install the module on a real stack. The script seeds one board (5 columns, 500 cards, 10 members) and runs 10 signed-in users who poll, move and edit for 5 minutes, while Playwright drives one desktop browser and one phone-sized browser with a 4x slowed processor.

- [ ] **Step 1:** Record: service memory idle and peak (`docker stats`), browser JS heap, time until all columns are shown, longest pause during a drag, errors.
- [ ] **Step 2:** Compare with targets: service ≤ 64 MB; shown ≤ 2 s desktop, ≤ 4 s phone; drag pause ≤ 100 ms; no lost or duplicated cards.
- [ ] **Step 3:** If a target is missed, fix the cause and measure again.
- [ ] **Step 4:** Set `mem_limit` to 64m only if the peak leaves headroom (peak ≤ 48 MB); otherwise report the figure and the proposed limit before changing it. Rerun at the final limit: no restarts.
- [ ] **Step 5:** Write the results file, listing the real-phone test as not done. Commit `Tasks: load test and memory limit`.

### Task 9: Real-stack check and documents

**Files:** Modify `README.md` (feature list, module table, short Tasks section).

- [ ] **Step 1:** With two directory users in the installed module: create a board, add the second user, assign, move, reload, archive, restore; a third user cannot open it; remove the module and install it again with the data still there.
- [ ] **Step 2:** Update the README with the limits found.
- [ ] **Step 3:** Run every test suite once more. Expected: PASS.
- [ ] **Step 4:** Commit `Tasks: documentation`.

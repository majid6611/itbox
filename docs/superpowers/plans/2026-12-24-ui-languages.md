# UI languages: implementation plan

> **For agentic workers:** use superpowers:executing-plans. Steps use checkboxes.

**Goal:** English, French, Spanish and Persian across the web UI, with a company default and a personal choice.

**Architecture:** the backend stores the company default and each person's choice. The frontend uses vue-i18n, with one JSON file per language, and sets `lang` and `dir` on the document.

**Spec:** [the design](../specs/2026-12-24-ui-languages-design.md)

## Global constraints

- Codes: `en`, `fr`, `es`, `fa`. English is the source and fallback.
- Precedence: personal choice, company default, `DEFAULT_LANGUAGE`, `en`.
- Everything is bundled; nothing needs internet.
- English wording stays as it is today, so existing tests keep passing.
- Server messages, desktop app, alerts, voice prompts, invitations, logs stay English.
- Commit only when Majid asks.

## Review focus

- A translation that lacks a `{placeholder}` or plural form: caught by the locale parity test.
- A stored or browser-saved code that is no longer supported: falls back, never a blank screen.
- Typed text of the opposite direction (Persian chat in an English UI and the reverse): `dir="auto"`.
- A translated label used as a value in logic (comparisons, API bodies): values stay English, only display is translated.
- Text computed once at load that doesn't change on language switch: keep labels in computed or template.

## Tasks

### Task 1: backend

**Files:** `backend/internal/db/migrations/0033_languages.sql`, `backend/internal/api/language.go`, `language_test.go`, `settings.go`, `auth.go`, `portal.go`, `users.go`, `internal/config/config.go`, `cmd/server`, `docker-compose.yaml`, `install.sh`

**Produces:** `GET /api/theme` → `language`; `/api/auth/me`, `/api/portal/me` → `language` ("" = company default); `PUT /api/auth/me/language`, `/api/portal/me/language` with `{language}`; `/api/settings` GET returns and POST accepts `language`.

- [x] Tests for code validation and precedence, then implement
- [x] Deleting a user removes their `user_languages` row
- [x] Installer question writes `DEFAULT_LANGUAGE`
- [x] `go test ./...` passes

### Task 2: frontend core

**Files:** `frontend/src/i18n/index.ts`, `frontend/src/locales/{en,fr,es,fa}.json`, `stores/{theme,auth,portal,settings}.ts`, `main.ts`, `tests/unit/i18n.test.ts`

**Produces:** `LANGUAGES: {code,name,dir}[]`; `i18n`; `setCompanyLanguage(code)`; `setPersonalLanguage(code)`; global `t()`; `formatDate`, `formatDateTime`, `formatTime`, `formatNumber`.

- [x] Parity test: same keys and placeholders in every file
- [x] Precedence and `dir` tests, then implement

### Task 3: language choosers

- [x] "Company language" in Settings
- [x] Personal choice in admin account settings and portal Account

### Task 4: convert screens

- [x] App shell, sign-in pages, shared helpers
- [x] Portal views and their components
- [x] Admin views
- [x] Settings components
- [x] Module names, descriptions and field labels by module id
- [x] All dates go through the format helpers
- [x] Type check and unit tests pass after each group

### Task 5: right to left

- [x] Vazirmatn for `fa`
- [x] Physical left/right CSS becomes start/end; directional icons mirror
- [x] `dir="auto"` on typed text, `dir="ltr"` on addresses and code
- [x] FullCalendar: locale, direction, Gregorian calendar

### Task 6: verify

- [x] Unit, browser and backend tests
- [x] Scan for untranslated text left in templates
- [x] Screenshots of every screen in Persian and French, fix what breaks
- [x] Check the running dev stack: switch language as admin and employee

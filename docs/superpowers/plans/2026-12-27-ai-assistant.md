# AI Assistant Implementation Plan

**Goal:** An optional module that runs a small model on the company's own server:
a staff chat box that answers from the wiki, draft summaries of meeting
transcripts, and an admin page to choose the model for this hardware.

**Architecture:** `modules/ai-assistant` has `ai-engine` (Ollama, CPU only) and
`ai` (Go). `ai` never reads wiki pages or transcripts from the database: it asks
those modules with the person's own session cookie, so their permission rules
apply unchanged, and asks the platform whether the person's groups may use them.

**Decisions (agreed with Majid, 2026-12-27)**
- Ordinary office server, no graphics card.
- Admin picks one of three models; the server's hardware is checked and one is recommended.
- Admin turns AI on or off per group: `ai-assistant` joins `access.Modules`.
- First release: wiki chat and meeting summaries. Nothing acts on its own.
- Tried: Qwen3.5 2B answers in about 10 s on a Ryzen 3 5300U, gets reasoning
  questions wrong sometimes, was OOM-killed at 3 GB. So: always show sources,
  call summaries drafts, thinking mode off.

| id | model | download | needs | total memory / threads to recommend |
|---|---|---|---|---|
| light | qwen3.5:2b | 2.7 GB | 4 GB | fits from 7 GB |
| standard | qwen3.5:4b | 3.4 GB | 6 GB | fits from 11 GB; recommended at 14 GB and 8 threads |
| better | qwen3.5:9b | 6.6 GB | 11 GB | fits from 22 GB; recommended at 28 GB and 16 threads |

## Tasks (each: failing test, code, passing test)

1. **Platform:** `ai-assistant` in `access.Modules`; manifest `needs_memory_mb`
   overrides the sum of `mem_limit` in the fit check (the engine's ceiling must
   cover the largest model, the install check only the default).
2. **Wiki:** `GET /api/portal/wiki/passages?q=` returns up to 3 readable pages
   `{path,title,text}`, any-word match without stop words, about 3500 characters.
3. **AI service:** model table and hardware recommendation; settings; download
   with progress; `ask`; summary jobs (long transcripts in parts); edit; tidy.
   - `GET /api/ai/status`, `PUT /api/ai/model` (admin)
   - `GET /api/portal/ai/status`, `POST /api/portal/ai/ask`
   - `GET|POST|PUT /api/portal/ai/summaries/{id}`, same under `/api/ai/summaries/{id}` (admin)
4. **Engine image:** copy the CPU parts of the pinned Ollama image onto Debian.
5. **Frontend:** `/ai` (admin), `/portal/assistant` (chat), summary box on a
   transcript, navigation and home card, strings in all four languages.
6. **CI, README, then a real run** on the local stack.

## Review focus
- A person denied the wiki (group tick box) asks a question: no wiki text in the answer.
- A restricted wiki page never appears in another group's passages.
- Model not chosen or still downloading: a plain message, not an error.
- A transcript of an hour: summarised in parts, not cut off.
- Server restarted mid-download or mid-summary: it resumes.

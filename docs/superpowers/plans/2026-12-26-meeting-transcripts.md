# Meeting transcripts

**Goal:** a person switches on transcription in a video call; after the call the
platform turns the audio into "who said what, when", keeps it on this server,
and gives it to the chat group the call was started from.

**Branch:** `meeting-transcripts`. English only. Nothing leaves the server.

**Status (2026-12-26):** built, merged into `main` and pushed. Checked in a
fresh install with computer-generated voices. Not yet checked: a call between
two computers, accuracy on real voices, long meetings, a full platform restore
with these modules. No independent code review.

## Proven before planning (throwaway test on stable-11031)
- Jicofo `jicofo.transcription.url-template` + prosody metadata
  `asyncTranscription=true` + Jitsi's "Closed captions" button makes the bridge
  open a websocket to our service with one Opus stream per person. Both people
  see the transcription badge.
- faster-whisper `small.en` int8: about real time on a Ryzen 3 5300U, 1.4 GB.

## Parts
| Part | Where | Does |
|---|---|---|
| Call wiring | `modules/video-jitsi` | config + prosody plugin, only when the add-on is installed |
| Add-on hook | `backend/internal/modules` | re-renders video-jitsi when the add-on comes or goes |
| Capture, store, API | `modules/meeting-transcripts/service` (Go) | websocket in, audio to a volume, records, chat post |
| Engine | `modules/meeting-transcripts/engine` (Python) | audio in, timed text out; replaceable |
| Pages | `frontend` | read a transcript; admin list; chat link |

## Rules
- Call link posted in a chat conversation (first post wins): only its members
  read it (channel, private group, or the two people of a DM).
- Any other call: only the admin reads it. The admin can delete any transcript.
- Audio is deleted once the text is stored. Failed jobs keep audio 7 days.
- Capture accepts connections from the video bridge only; speaker names are
  accepted from prosody only (checked by address on the call network).
- video-jitsi no longer uses Google's STUN server.

## Contracts
- Env to video-jitsi: `ADDON_MEETING_TRANSCRIPTS` = `1`/`0`.
- Bridge → `ws://itbox-transcripts:9090/capture?sessionId=<meeting>&room=<room>`
- Prosody → `POST http://itbox-transcripts:9090/speaker`
  `{"meeting_id","endpoint_id","name"}`
- App → `POST http://engine:8000/transcribe`, body: one stream as lines of
  `{"timestamp":<48 kHz RTP>,"payload":"<base64 opus>"}`;
  reply `{"segments":[{"start":s,"end":s,"text":""}]}`
- Tables: `transcript_meetings`, `transcript_speakers`, `transcript_lines`.
- Chat post: row in `chat_messages` with content `/portal/transcripts/<id>`,
  then `pg_notify('chat_new_message', id)`.
- Portal API `/api/portal/transcripts/list`, `/api/portal/transcripts/{id}`;
  admin API `/api/transcripts/list`, `/api/transcripts/{id}` (GET, DELETE).

## Tasks (each test-first, committed on its own)
1. video-jitsi: drop Google STUN; add-on hook; call wiring.
2. Engine service; test with recorded speech.
3. App: capture, records, speaker names, group matching.
4. App: transcribe worker, audio cleanup, chat post.
5. App: read/delete API and who may read.
6. Pages, chat link, four languages.
7. Publishing/CI entries; end to end in the virtual office.

## Not in this version
Live captions, summaries, search, other languages, editing text.

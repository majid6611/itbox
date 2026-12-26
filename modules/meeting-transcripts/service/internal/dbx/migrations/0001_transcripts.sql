-- One row per stretch of a call that was transcribed. Who may read it is fixed
-- when the call ends: a channel, a private group, the two people of a direct
-- chat, or (all empty) only the admin.
CREATE TABLE IF NOT EXISTS transcripts (
    id BIGSERIAL PRIMARY KEY,
    meeting_id TEXT NOT NULL,
    started_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    ended_at TIMESTAMPTZ,
    status TEXT NOT NULL DEFAULT 'recording', -- recording, queued, transcribing, done, error
    attempts INT NOT NULL DEFAULT 0,
    not_before TIMESTAMPTZ NOT NULL DEFAULT now(),
    group_name TEXT,
    custom_group_id BIGINT,
    started_by TEXT, -- who posted the call link in chat
    dm_a TEXT,
    dm_b TEXT
);
CREATE TABLE IF NOT EXISTS transcript_lines (
    id BIGSERIAL PRIMARY KEY,
    transcript_id BIGINT NOT NULL REFERENCES transcripts(id) ON DELETE CASCADE,
    start_ms BIGINT NOT NULL,
    speaker TEXT NOT NULL,
    content TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS transcript_lines_idx ON transcript_lines (transcript_id, start_ms);
-- Names reported by the call server; the audio itself only carries ids.
CREATE TABLE IF NOT EXISTS transcript_speakers (
    meeting_id TEXT NOT NULL,
    endpoint_id TEXT NOT NULL,
    name TEXT NOT NULL,
    room TEXT NOT NULL,
    seen_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (meeting_id, endpoint_id)
);

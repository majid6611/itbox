-- The one setting: which model the admin chose (empty: none yet).
CREATE TABLE IF NOT EXISTS ai_settings (
    id BOOLEAN PRIMARY KEY DEFAULT true CHECK (id),
    model TEXT NOT NULL DEFAULT ''
);
INSERT INTO ai_settings (id) VALUES (true) ON CONFLICT DO NOTHING;

-- Draft summaries of meeting transcripts. input is the text waiting to be
-- summarised and is emptied afterwards.
CREATE TABLE IF NOT EXISTS ai_summaries (
    transcript_id BIGINT PRIMARY KEY,
    status TEXT NOT NULL DEFAULT 'queued', -- queued, working, done, error
    input TEXT NOT NULL DEFAULT '',
    summary TEXT NOT NULL DEFAULT '',
    edited_by TEXT NOT NULL DEFAULT '',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

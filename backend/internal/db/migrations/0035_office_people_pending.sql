-- Who has each document open (most recent last), and the finished document
-- that couldn't be written to the share yet.
ALTER TABLE office_sessions
    ADD COLUMN users   TEXT[] NOT NULL DEFAULT '{}',
    ADD COLUMN pending BYTEA;

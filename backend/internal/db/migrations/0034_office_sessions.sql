-- One row per open document in the office editor: where it saves to, and what
-- that file looked like when the editor last wrote or read it.
CREATE TABLE office_sessions (
    key      TEXT PRIMARY KEY,
    path     TEXT NOT NULL,
    target   TEXT NOT NULL,
    size     BIGINT NOT NULL,
    modified TIMESTAMPTZ NOT NULL,
    created  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX office_sessions_target ON office_sessions (target);

-- One row per person per reaction on a message. Reactions go when the
-- message is hard-deleted; a normal (soft) delete clears them in code.
CREATE TABLE IF NOT EXISTS chat_reactions (
    message_id BIGINT NOT NULL REFERENCES chat_messages(id) ON DELETE CASCADE,
    username TEXT NOT NULL,
    emoji TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (message_id, username, emoji)
);

-- Conversations a person has muted. target_key uses the same scheme as
-- chat_read_state: "group:<name>", "custom:<id>" or "dm:<username>".
CREATE TABLE IF NOT EXISTS chat_muted (
    username TEXT NOT NULL,
    target_key TEXT NOT NULL,
    PRIMARY KEY (username, target_key)
);

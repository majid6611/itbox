-- Do-not-disturb and call forwarding, set by the employee from the portal.
ALTER TABLE voip_extensions ADD COLUMN IF NOT EXISTS dnd BOOLEAN NOT NULL DEFAULT false;
-- Empty = no forwarding. Otherwise another extension, or an outside number
-- (which needs the outside line).
ALTER TABLE voip_extensions ADD COLUMN IF NOT EXISTS forward_to TEXT NOT NULL DEFAULT '';

-- Which voicemail messages have been played from the portal. Asterisk keeps
-- its own new/old state in its spool; this is only the portal's copy, keyed
-- by the message's own id, so it survives Asterisk renumbering files.
CREATE TABLE IF NOT EXISTS voip_voicemail_heard (
    extension TEXT NOT NULL,
    msg_id    TEXT NOT NULL,
    PRIMARY KEY (extension, msg_id)
);

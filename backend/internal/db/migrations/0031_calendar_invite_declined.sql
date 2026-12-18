-- A guest declines by deleting their copy of the event. Remember that, so the
-- organizer can see who declined (a copy that is merely not delivered yet, or
-- was never wanted, looks the same from the calendar alone).
ALTER TABLE calendar_invites ADD COLUMN declined BOOLEAN NOT NULL DEFAULT false;

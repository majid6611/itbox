-- Which colleagues have been sent a copy of an event that someone made in a
-- phone or desktop calendar app and invited them to. Without it a copy the
-- guest deleted (declining) could not be told apart from one not delivered
-- yet, and would be sent again.
CREATE TABLE calendar_invites (
    uid TEXT NOT NULL,
    organizer TEXT NOT NULL,
    guest TEXT NOT NULL,
    PRIMARY KEY (uid, guest)
);
CREATE INDEX calendar_invites_organizer ON calendar_invites (organizer);

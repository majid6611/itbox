-- Who chose the dark pages. Light is the default, so only dark is stored.
CREATE TABLE user_dark_mode (
    kind TEXT NOT NULL CHECK (kind IN ('admin', 'employee')),
    name TEXT NOT NULL,
    PRIMARY KEY (kind, name)
);

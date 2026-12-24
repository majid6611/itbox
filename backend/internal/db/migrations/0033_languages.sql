-- The company's default UI language ('' until an admin saves one, in which case
-- DEFAULT_LANGUAGE from the installer applies), and each person's own choice.
ALTER TABLE platform_settings ADD COLUMN language TEXT NOT NULL DEFAULT '';

CREATE TABLE user_languages (
    kind TEXT NOT NULL CHECK (kind IN ('admin', 'employee')),
    name TEXT NOT NULL,
    language TEXT NOT NULL,
    PRIMARY KEY (kind, name)
);

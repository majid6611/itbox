ALTER TABLE platform_settings ADD COLUMN time_zone TEXT NOT NULL DEFAULT '';  -- empty: the server's own zone

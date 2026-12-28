-- The key backups are encrypted with. backup_config is never part of a backup,
-- so the key never travels with what it protects.
ALTER TABLE backup_config
    ADD COLUMN encryption_key TEXT NOT NULL DEFAULT '',
    ADD COLUMN key_saved BOOLEAN NOT NULL DEFAULT false;

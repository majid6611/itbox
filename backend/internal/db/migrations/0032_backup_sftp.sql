-- SFTP as a third backup destination (next to the platform's own storage and
-- AWS). The server's host key is saved when the settings are saved, and every
-- later run checks it, so a different machine answering at that address is
-- refused instead of receiving the backup.
ALTER TABLE backup_config
    ADD COLUMN sftp_host TEXT NOT NULL DEFAULT '',
    ADD COLUMN sftp_port INTEGER NOT NULL DEFAULT 22,
    ADD COLUMN sftp_user TEXT NOT NULL DEFAULT '',
    ADD COLUMN sftp_password TEXT NOT NULL DEFAULT '',
    ADD COLUMN sftp_path TEXT NOT NULL DEFAULT '',
    ADD COLUMN sftp_host_key TEXT NOT NULL DEFAULT '';

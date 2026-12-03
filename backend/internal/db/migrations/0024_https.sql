-- HTTPS mode (off by default, so existing installs keep working as they are)
-- and the platform's own certificate authority. The CA is kept here, not in a
-- file, so it is part of every backup and a restore onto a new server keeps
-- it — devices that already trust it keep trusting it.
ALTER TABLE platform_settings ADD COLUMN https_enabled BOOLEAN NOT NULL DEFAULT false;

CREATE TABLE platform_ca (
    id BOOLEAN PRIMARY KEY DEFAULT true CHECK (id),
    cert_pem TEXT NOT NULL,
    key_pem TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

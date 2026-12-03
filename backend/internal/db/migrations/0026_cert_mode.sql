-- Where HTTPS certificates come from: 'local' (the platform's own authority,
-- the default), 'upload' (a certificate the admin supplied), or one of the
-- Let's Encrypt modes. Added to the existing setting; installs that already
-- use HTTPS keep the local authority.
ALTER TABLE platform_settings ADD COLUMN cert_mode TEXT NOT NULL DEFAULT 'local';

-- Certificates that are not derived on the spot: the uploaded one ('upload')
-- and, later, the one obtained from Let's Encrypt ('acme'). Kept in the
-- database so they are in every backup and survive a restore.
CREATE TABLE platform_certs (
    id TEXT PRIMARY KEY,
    cert_pem TEXT NOT NULL,
    key_pem TEXT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

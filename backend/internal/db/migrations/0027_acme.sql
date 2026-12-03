-- Let's Encrypt: the settings, the ACME account and how the last attempt
-- went. The obtained certificate itself is in platform_certs (id 'acme').
-- Credentials for the DNS provider are secrets: they live here, in the
-- database, like the other settings, and are never sent back to the browser.
CREATE TABLE acme_config (
    id BOOLEAN PRIMARY KEY DEFAULT true CHECK (id),
    email TEXT NOT NULL DEFAULT '',
    challenge TEXT NOT NULL DEFAULT 'dns',          -- 'dns' | 'http'
    dns_provider TEXT NOT NULL DEFAULT '',
    dns_credentials TEXT NOT NULL DEFAULT '{}',     -- JSON object of KEY -> value
    directory_url TEXT NOT NULL DEFAULT '',         -- '' = Let's Encrypt production
    account_key TEXT NOT NULL DEFAULT '',
    last_error TEXT NOT NULL DEFAULT '',            -- '' = the last attempt worked
    last_attempt_at TIMESTAMPTZ
);

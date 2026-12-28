-- The company's provider, chosen by the admin. One row.
CREATE TABLE mail_settings (
	id boolean PRIMARY KEY DEFAULT true CHECK (id),
	provider text NOT NULL DEFAULT '',
	imap_host text NOT NULL DEFAULT '',
	imap_port int NOT NULL DEFAULT 993,
	imap_security text NOT NULL DEFAULT 'tls',
	smtp_host text NOT NULL DEFAULT '',
	smtp_port int NOT NULL DEFAULT 465,
	smtp_security text NOT NULL DEFAULT 'tls',
	api_url text NOT NULL DEFAULT '',
	api_user text NOT NULL DEFAULT '',
	api_key text NOT NULL DEFAULT ''   -- encrypted
);
INSERT INTO mail_settings (id) VALUES (true) ON CONFLICT DO NOTHING;

-- A mailbox one person has connected. password is encrypted; problem is ''
-- while it works, else 'password' (refused or no longer readable).
CREATE TABLE mail_accounts (
	id bigserial PRIMARY KEY,
	username text NOT NULL,
	address text NOT NULL,
	name text NOT NULL DEFAULT '',
	password text NOT NULL DEFAULT '',
	problem text NOT NULL DEFAULT '',
	synced_at timestamptz,
	created_at timestamptz NOT NULL DEFAULT now(),
	UNIQUE (username, address)
);

-- The two tables below are a copy of what the provider holds. Platform backups
-- leave their rows out; they are filled again from the provider.
CREATE TABLE mail_folders (
	id bigserial PRIMARY KEY,
	account_id bigint NOT NULL REFERENCES mail_accounts ON DELETE CASCADE,
	name text NOT NULL,
	role text NOT NULL DEFAULT '', -- inbox, sent, drafts, trash, junk, archive
	uidvalidity bigint NOT NULL DEFAULT 0,
	UNIQUE (account_id, name)
);
CREATE TABLE mail_messages (
	id bigserial PRIMARY KEY,
	folder_id bigint NOT NULL REFERENCES mail_folders ON DELETE CASCADE,
	uid bigint NOT NULL,
	message_id text NOT NULL DEFAULT '',
	refs text NOT NULL DEFAULT '',
	subject text NOT NULL DEFAULT '',
	from_name text NOT NULL DEFAULT '',
	from_addr text NOT NULL DEFAULT '',
	to_addrs text NOT NULL DEFAULT '',
	cc_addrs text NOT NULL DEFAULT '',
	sent_at timestamptz NOT NULL,
	seen boolean NOT NULL DEFAULT false,
	flagged boolean NOT NULL DEFAULT false,
	answered boolean NOT NULL DEFAULT false,
	has_files boolean NOT NULL DEFAULT false,
	size bigint NOT NULL DEFAULT 0,
	snippet text NOT NULL DEFAULT '',
	body text NOT NULL DEFAULT '',
	-- 'simple': no language rules, so every language is found as written.
	search tsvector GENERATED ALWAYS AS (to_tsvector('simple', left(
		subject || ' ' || from_name || ' ' || translate(from_addr || ' ' || to_addrs, '@.<>,', '     ') || ' ' || from_addr || ' ' || body, 60000))) STORED,
	UNIQUE (folder_id, uid)
);
CREATE INDEX mail_messages_newest ON mail_messages (folder_id, sent_at DESC, id DESC);
CREATE INDEX mail_messages_search ON mail_messages USING gin (search);

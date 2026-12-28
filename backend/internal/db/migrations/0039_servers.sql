-- Worker servers: a second machine that runs some modules, controlled from
-- here. Where a module lives is kept apart from installed_modules, so a
-- database copy from before this feature still restores.
CREATE TABLE IF NOT EXISTS servers (
    id SERIAL PRIMARY KEY,
    name TEXT NOT NULL UNIQUE,
    address TEXT NOT NULL DEFAULT '',
    public_key TEXT NOT NULL DEFAULT '',
    host_key TEXT NOT NULL DEFAULT '',
    join_hash TEXT NOT NULL DEFAULT '',
    join_expires TIMESTAMPTZ,
    joined_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS module_servers (
    module_id TEXT PRIMARY KEY,
    server_id INTEGER NOT NULL REFERENCES servers (id)
);

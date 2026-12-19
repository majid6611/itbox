-- IF NOT EXISTS, like every module that shares the platform's Postgres.
CREATE TABLE IF NOT EXISTS network_devices (
    id SERIAL PRIMARY KEY,
    mac TEXT NOT NULL UNIQUE,
    ip TEXT NOT NULL DEFAULT '',
    vendor TEXT NOT NULL DEFAULT '',
    name TEXT NOT NULL DEFAULT '',
    approved BOOLEAN NOT NULL DEFAULT false,
    alerted BOOLEAN NOT NULL DEFAULT false,
    first_seen TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen TIMESTAMPTZ NOT NULL DEFAULT now()
);

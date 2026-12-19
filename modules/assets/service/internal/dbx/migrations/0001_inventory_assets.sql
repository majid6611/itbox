-- IF NOT EXISTS, like every module that shares the platform's Postgres:
-- installing creates the table when it isn't there, and re-installing is a
-- no-op.
CREATE TABLE IF NOT EXISTS inventory_assets (
    id SERIAL PRIMARY KEY,
    name TEXT NOT NULL,
    kind TEXT NOT NULL DEFAULT 'other',
    assigned_to TEXT NOT NULL DEFAULT '',
    serial TEXT NOT NULL DEFAULT '',
    purchased DATE,
    warranty_ends DATE,
    notes TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

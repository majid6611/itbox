-- Where problems are announced (Slack, Teams, Discord, ...). Empty = nowhere:
-- the Dashboard and system log are then the only places a problem shows.
ALTER TABLE platform_settings ADD COLUMN alert_webhook TEXT NOT NULL DEFAULT '';

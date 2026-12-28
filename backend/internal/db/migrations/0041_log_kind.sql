-- kind is a log line's wording without the values filled into it: the only
-- part that may leave the server in a monitoring report.
ALTER TABLE system_log ADD COLUMN kind TEXT NOT NULL DEFAULT '';

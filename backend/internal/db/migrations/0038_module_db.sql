-- What a module's own database login uses instead of reading platform tables:
-- see internal/moduledb. The bodies are plain strings on purpose: a tracked
-- dependency on these tables would make restoring an older copy fail.
CREATE TABLE IF NOT EXISTS module_db_settings (
    login TEXT NOT NULL,
    module_id TEXT NOT NULL,
    PRIMARY KEY (login, module_id)
);

-- The admin behind a session token, or no row.
CREATE OR REPLACE FUNCTION itp_admin_email(t TEXT) RETURNS SETOF TEXT
LANGUAGE sql STABLE SECURITY DEFINER SET search_path FROM CURRENT AS $$
    SELECT a.email FROM sessions s JOIN admin_users a ON a.id = s.admin_user_id
    WHERE s.token = t AND s.expires_at > now()
$$;

-- The employee behind a session token (not disabled), or no row.
CREATE OR REPLACE FUNCTION itp_employee_username(t TEXT) RETURNS SETOF TEXT
LANGUAGE sql STABLE SECURITY DEFINER SET search_path FROM CURRENT AS $$
    SELECT lower(s.username) FROM employee_sessions s WHERE s.token = t AND s.expires_at > now()
    AND NOT EXISTS (SELECT FROM disabled_users d WHERE lower(d.username) = lower(s.username))
$$;

-- Another module's status and settings, only for logins listed for it.
CREATE OR REPLACE FUNCTION itp_module_setting(wanted TEXT) RETURNS TABLE (status TEXT, config JSONB)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path FROM CURRENT AS $$
    SELECT m.status, m.config FROM installed_modules m WHERE m.module_id = wanted
    AND (EXISTS (SELECT FROM module_db_settings g WHERE g.login = session_user AND g.module_id = wanted)
         OR (SELECT rolsuper FROM pg_roles WHERE rolname = session_user))
$$;

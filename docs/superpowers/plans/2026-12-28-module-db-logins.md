# One database login per module — plan

Spec: ../specs/2026-12-28-module-db-logins-design.md. Built in this session.

- [x] Core migration `0038_module_db.sql`: `itp_admin_email(token)`,
      `itp_employee_username(token)`, `itp_module_setting(id)`, `module_db_settings`.
- [x] `internal/moduledb`: `Login`, `URL`, `Migrate`, `Sync`, `Disable`; `Manifest.Database`.
- [x] Manager: use it on install/update/enable/uninstall and at start; dumps `--no-privileges`.
- [x] Nine modules: queries use the functions, `Migrate` creates nothing when up
      to date, manifest block, version bump.
- [x] Test: `EXPLAIN` every module statement under its login; refusals; restore.
- [x] End-to-end with real containers.

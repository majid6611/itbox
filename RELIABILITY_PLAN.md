# ITBox reliability plan

The release goal is to preserve customer data, enforce access rules and keep essential workflows usable through upgrades and failures. Track remaining risks explicitly. A passing suite cannot guarantee zero bugs.

## 1. Establish a trustworthy baseline

- [ ] Reproduce .github/workflows/ci.yml on a clean, isolated runner. Record the commit, tool versions, durations, failures and skipped tests. Use disposable PostgreSQL 16, synthetic accounts and separate volumes. Never use the developer's .env or live data for recovery tests.
- [x] Fix the wiki CI gap. The modules job omits TEST_DATABASE_URL, so modules/wiki/service/internal/dbx/systemlog_test.go skips. Prepare the platform schema using real migrations, run the wiki test and confirm it executes. Verify parallel tests preserve existing data.
- [x] Run Go race detection for the backend, chat, wiki and VoIP. Record a coverage baseline by package. Prioritize missing tests by customer impact.
- [ ] Track each failure with reproduction steps, expected and actual outcomes, severity, owner and a regression test. Separate tooling failures from product defects.

Exit when a clean run is reproducible, required tests run without skips and all failures are classified.

## 2. Protect customer data and access

- [x] Create a fixture with admin and employee accounts, groups, permissions, module settings, a wiki page and a file with a known checksum. Back up, restore into a clean instance and verify content, permissions and login through the application. Record recovery time.
- [ ] Upgrade a previous supported release with the fixture. Simulate a failed snapshot, interrupted migration and unhealthy module update. Verify snapshot failure stops the upgrade, failed migrations leave no partial changes and the previous module works with the resulting schema. Check that newer writes survive module rollback.
- [ ] Test anonymous, employee, group member and admin access across both the UI and API. Verify logout, session expiry, permission changes and account removal. Confirm logs and diagnostic exports omit secrets.

Exit when the restore matches the fixture, recovery is repeatable and every access case produces the expected outcome.

## 3. Exercise module and platform failures

- [ ] Test all ten manifests and rendered Compose configurations. Start lifecycle tests with LDAP and wiki, then extend to every module on isolated hosts. Cover install, enable, disable, update, uninstall and reinstall. Verify routing, dependency handling and retained data.
- [ ] Interrupt installs and restart the backend. Simulate Docker, PostgreSQL and network outages, limited disk space and duplicate requests. Verify accurate status, bounded retries, useful logs and recovery without duplicate resources.
- [ ] Review backend/cmd/server/main.go for HTTP timeouts and graceful shutdown. Test slow uploads, downloads and long-lived connections before changing limits.
- [ ] Run scripts/test-acme.sh and scripts/test-voip.sh in suitable isolated environments. Verify VPN routing and public/private module visibility from separate test clients.

Exit when each scenario recovers automatically or has a tested recovery procedure and an actionable error.

## 4. Cover real user workflows

- [ ] Extend Vitest coverage to calendar recurrence across daylight saving and file transfer interruptions.
- [ ] Run Playwright against a disposable full stack for admin sign-in, module installation, employee provisioning, portal login, file transfer, wiki permissions, chat and calendar. Verify saved changes after reload and logout.
- [ ] Extend scripts/smoke.sh beyond status codes to verify meaningful responses and session invalidation. Keep data-changing scenarios in disposable environments.

Exit when the critical admin and employee journeys pass on a fresh install and after an upgrade.

## 5. Make reliability a release requirement

- **Pull requests** run Go vet and tests, database integration tests, frontend tests and build, Compose smoke checks and critical browser journeys.
- **Nightly runs** exercise race detection, module lifecycles, recovery, dependency and image checks, and sustained concurrent use. Track latency, errors, memory and disk growth against a baseline on the same hardware.
- **Release candidates** must pass clean installation, upgrade, rollback and restore drills on the candidate images. Block release for data loss, unauthorized access, broken core workflows, failed recovery or unexplained required test failures. Record lower-impact known issues and workarounds.
- **After release** review incidents, flaky tests and recovery times. Reproduce each confirmed defect in a failing test before fixing it where practical. Document manual checks for hardware-dependent cases.

## Local baseline, 2026-12-11

Tested 4fadfe4 with working tree test changes using Go 1.25.14, PostgreSQL 16.16 and Node 20.20.2 in disposable containers.

- Go vet passed for all four projects. Race-enabled runs passed 53 backend and 22 module tests. Backend tests took 16 seconds with a warm cache. Chat, VoIP and wiki took 28, 8 and 9 seconds respectively with varying cache states.
- Five backend tests skipped in the main run and passed separately. Four required Pebble (six certificate tests passed overall in 53 seconds). The Docker log test passed twice with unique container names.
- The wiki log test previously skipped without a database. It passed three consecutive runs with an existing public log table. The four affected backend packages passed twice in parallel. The marker row survived and no test schemas remained.
- The frontend type check and production build passed. All 11 smoke checks passed with loopback HTTP, a separate network, no gateway and no Docker socket. Full-stack CI has since run on GitHub's clean runners: all 11 jobs green on 2026-12-16 (commit cfb7622), after fixing a timezone-dependent DST test, an untracked empty folder that broke the live-browser image build, a memory-limited recovery test, and startup races in the stateful update test. Failures now post their details as public run annotations (`scripts/ci-annotate.py`).

### Remaining priorities

1. Verify backup and restore with fixture data. Add migration, snapshot and lifecycle tests. Statement coverage was 0% in backend db and 7.6% in modules.
2. Exercise permissions and session boundaries. API package coverage was 15.1% in the backend, 3.2% in chat, 4.2% in wiki and 15.4% in VoIP.
3. Extend browser tests from API fixtures to disposable deployments.

## Recovery and lifecycle checks, 2026-12-11

- [x] Reproduce the PostgreSQL 16 restore failure caused by the retained audit trigger. Run the production dump and restore scripts in an isolated PostgreSQL container. Verify that a truncated archive fails, original admin and module state return, and current audit history, audit enforcement, backup settings and run history survive.
- [x] Exercise repeat migrations, downgrade refusal, unreadable version metadata, failed snapshots, snapshot retention, and transactional rollback when recording a migration fails.
- [x] Verify a failed module data transfer blocks startup, and stopped modules stay stopped after restoration and updates.
- [x] Check that malformed bundles leave existing files intact. Exercise rollback with a simulated Compose failure and check that a starting container cannot pass the update health check.
- [x] Repeat the entire recovery flow through the application with disposable S3 storage, LDAP, wiki content and WebDAV files. Compare checksums and permissions. Include interrupted network transfers and restored login.
- [ ] Exercise the upgrade path with actual previous and candidate images, an unhealthy container and concurrent writes. Measure recovery time on the target storage.

## Authentication and permissions checks, 2026-12-11

- [x] Verify separate admin and employee sessions at the API, including logout failures, expiry and password changes. Check disabled employees in the portal, wiki, chat and phone services.
- [x] Test LDAP-backed employee creation, group changes, password reset, disable, enable and deletion through the API using disposable services.
- [x] Test WebDAV rule generation, calendar edit decisions, wiki read/write rules, private chat history and group membership changes.
- [x] Verify that platform backup and restore exclude active session data for both new and legacy archive formats.
- [ ] Validate multiple browser tabs and shared-device sign-out, live WebDAV and CalDAV clients, connected chat sessions, SIP and NetBird device revocation. Test service outages during directory changes. LDAP and PostgreSQL changes cannot commit in a single transaction.

## Service stability and recovery checks, 2026-12-11

- [x] Verify normal HTTP draining, forced shutdown at the deadline and two compiled backend boots with SIGTERM. Confirm interrupted installs and backup runs become errors on restart.
- [x] Start a missing Compose service, stop it and verify automatic recovery. Confirm an explicitly disabled service stays stopped. Use a disposable container with no network.
- [x] Test exclusive transfer ownership, client disconnect, cancellation during backup, error recording, and failures on both sides of the backup pipeline.
- [x] Bound command diagnostics and remove expired login limiter entries. Check both production and development Compose configurations.
- [ ] Run a sustained multi-user workload, monitor memory and disk usage, and repeat recovery tests during a full Docker daemon outage and low disk space. Use an isolated host for these drills.

## Frontend recovery checks, 2026-12-11

- [x] Run five Vitest checks covering duplicate submissions, session state, portal retries, accepted installs and update polling.
- [x] Run nine Chromium checks against the production build with mocked APIs. Cover login errors, startup retry, session expiry, cross-tab admin logout, module installation, mobile navigation, file sharing and VPN outages.
- [ ] Verify these journeys with real cookies and service responses on a disposable deployment. Include shared-device sign-out with browser history navigation and storage disabled.

## Live account journey, 2026-12-11

- [x] Run Chromium against a production frontend build, the Go server, PostgreSQL and OpenLDAP. Verify the Identity catalog entry, create a group and employee, reload both sessions, sign out of admin independently, and disable the employee. Confirm revoked cookies receive HTTP 401.
- [x] Exercise a disposable Compose module through a real Nginx gateway using an isolated Docker network and PostgreSQL schema. Verify installation, successful upgrade, rollback after a failed candidate, recovery after container stop, disable, re-enable and uninstall. Confirm retired and rolled-back hostnames use the fallback site.
- [ ] Connect the browser test to the full production edge configuration and install a real stateful module on a disposable host. Verify data survives the upgrade and rollback.

## Stateful upgrades and rollback, 2026-12-11

- [x] Recreate WebDAV and Wiki using version labels on the same application images. Check binary file contents and wiki revisions before and after upgrade. Confirm Docker reports the candidate unhealthy, save new data through it, cancel the health wait, verify the prior version returns with those writes intact, and write again.
- [x] Inspect both WebDAV configuration archives and restore the second Wiki database dump into a separate database. Verify two revisions in the snapshot and four in the live test database.
- [x] Check that missing volumes, interrupted copies and duplicate archive names cannot overwrite a completed snapshot.
- [x] Repeat across different release images with schema changes. See the Chat drill below.

## File share recovery, 2026-12-11

- [x] Back up a disposable volume to MinIO with rclone, delete files and back up again. Restore a nested file, a top-level file, a folder and the full share. Keep newer local edits and local-only files.
- [x] Reject missing selections and report storage outages. Test settings and folder retries in Chromium with simulated API failures.
- [ ] Repeat with the deployed Garage configuration and an off-host destination, including a large directory and interrupted transfers.

## Resource limits and restart recovery, 2026-12-12

- [x] Reproduce partial Compose writes with a 1 MiB tmpfs. Protect both generated files through an atomic directory exchange and verify retries. Preserve the previous Nginx snippet when a write runs out of space.
- [x] Stream 128 MiB of simulated backup listing output to the Docker client under a 64 MiB memory cap. Verify the client rejects oversize results without returning partial data.
- [x] Start a compiled backend in a 96 MiB container with disposable PostgreSQL, seed pending and completed operations, send SIGKILL, restart and check health and recorded statuses.
- [ ] Exercise an abrupt host shutdown during a real write and measure sustained memory pressure with concurrent users on an isolated host. Process termination does not simulate loss of filesystem caches.

## Employee portal baseline, 2026-12-12

Use 30 simultaneous users as the maximum test target. Run `scripts/test-browser-live.sh --load` for 20 synchronized rounds per tier with a half-second pause between rounds. Each employee signs in, checks their identity, group and available modules each round, then signs out. Timings cover only the two portal reads, using local Docker loopback with real PostgreSQL and OpenLDAP.

| Users | Verified reads | Median | 95th percentile | Maximum |
| ---: | ---: | ---: | ---: | ---: |
| 10 | 400 | 7.2 ms | 14.2 ms | 19.9 ms |
| 20 | 800 | 10.8 ms | 19.0 ms | 24.1 ms |
| 30 | 1200 | 15.1 ms | 28.4 ms | 38.6 ms |

All tiers passed. This short API baseline excludes browser rendering, remote network latency and workloads such as file transfers, calls and chat. Keep future sustained mixed workloads within the same 30-user ceiling.

## Shared browser sessions, 2026-12-15

- [x] Run four Playwright cases with real cookies, PostgreSQL and OpenLDAP. Reproduced a stale admin tab when localStorage was blocked. Verified admin logout and Back navigation with both APIs enabled and each individually disabled. Employee logout clears both portal tabs while the admin session remains valid.
- [ ] Verify actual back-forward cache restoration on supported browsers. History navigation alone does not guarantee a cached document was restored. If both cross-tab APIs are disabled, other open tabs may remain stale until a session check.

## Calendar selections, 2026-12-15

- [x] Verify single and multiple date selections on 23-hour and 25-hour days in America/New_York. The production frontend build and six unit tests passed. Recurring event editing still needs separate frontend coverage.

## Cold recovery drill, 2026-12-15

Run `python3 scripts/test-recovery.py` on a local Linux Docker host with Compose, direct bridge access and the Docker socket available. Use a trusted checkout. The disposable API container has Docker daemon access. The drill gives the two fixed Docker identifiers in a temporary backend build unique names and runs the module Compose files on a private network. It seeds installation records directly and starts services with Docker after verifying their restored stopped state.

- [x] Back up through the API to Garage v2.3.0 with LDAP and WebDAV stopped. Remove the source database and application volumes, retaining Garage. Restore through the API into a fresh PostgreSQL 16 instance with a different bootstrap admin. Verify the original admin replaces it, old cookies fail, and both original accounts can sign in again.
- [x] Check the restored sales group, wiki content and read-only rule. Verify an attempted edit returns 403. Compare SHA-256 of an 8 MiB random file before and after recovery over WebDAV. The final local run took 11.9 seconds from starting the replacement database through verification, excluding image builds and backup.
- [x] Disconnect a separate rate-limited rclone client during download from the same bucket. Confirm the transfer fails without publishing a partial file, then retry and verify SHA-256.
- [ ] Exercise interruption inside a platform restore, automatic restart of previously running services, concurrent writes and recovery from off-host storage. The cold drill assumes the original Garage data and credentials survive.

## Chat upgrade and automatic rollback, 2026-12-15

Run `bash scripts/test-stateful-updates.sh` from a checkout containing the historical Git objects. The test builds Chat 1.0.5 (a3dc600), 1.0.6 (2418fd2) and 1.0.9 (current checkout) locally. It uses disposable PostgreSQL 16, loopback HTTP and the production module manager with isolated Compose names and routes disabled.

- [x] Create a private group and post a message on 1.0.5. Upgrade to 1.0.6, verify the read-state table and history, then post a second message.
- [x] Force the 1.0.9 container health probe to fail. Verify the search index and post a reply while the update is pending. Allow the full 90-second health timeout to expire. The previous image returned automatically. All three messages remained readable, a fourth write succeeded, and the database retained the reply reference and new index. The interval from checking the third message through verification of the fourth was 105 seconds including the health wait.
- [x] Restore the pre-candidate database snapshot separately and confirm it has two messages and no new search index.
- [ ] Test parallel clients under sustained writes and measure downtime on deployment hardware. The local drill exercises one writer during an update and an additive migration. The readiness failure is injected.

## Mixed employee workload, 2026-12-15

Run `python3 -B scripts/test-recovery.py --mixed-load` with the same Docker prerequisites as the recovery drill. This mode uses separate LDAP accounts, sessions and WebDAV credentials. It checks their folders, signs in 30 employees and rotates them across four services for 60 synchronized rounds with a one-second pause between rounds. The client checks each response, then verifies stored message and revision counts, logout and session rejection.

- Each service receives 900 requests. Portal reads identity and module availability. Chat posts to the sales channel and reads history. Wiki saves and reads one page per employee. WebDAV writes and reads 450 distinct 256 KiB files with SHA-256 checks.
- The measurements cover direct HTTP on the local Docker bridge, excluding account setup, sign-in, logout, browser rendering and external routing. The first attempt reset a WebDAV upload. The exact cause was not established. A separate regression test reproduced a dropped MKCOL response during provisioning. Folder creation now retries transport failures within a five-second deadline, while HTTP denials return immediately.
- The first complete run took 91.1 seconds. Portal p95 was 748.9 ms. The portal now shares concurrent Docker health probes per module, with no reuse after the probe finishes.
- The final run completed 3,600 verified requests in 69.2 seconds. PostgreSQL database size grew by 434,176 bytes and WebDAV disk usage grew by 112.5 MiB. The highest sampled combined memory of the API, database, LDAP, chat, wiki and WebDAV containers was 159.6 MiB. Samples exclude Docker daemon and host overhead. These short local runs do not establish long-term memory stability or isolate the effect of other host activity.

| Service | Median ms | p95 ms | Maximum ms |
| --- | ---: | ---: | ---: |
| Portal | 58.2 | 172.9 | 302.5 |
| Chat | 15.6 | 32.7 | 68.2 |
| Wiki | 19.3 | 40.1 | 83.5 |
| WebDAV | 31.9 | 55.2 | 95.3 |

## Faults with 30 employees, 2026-12-15

Run `python3 -B scripts/test-recovery.py --faults` with the recovery drill prerequisites. Only the disposable WebDAV data volume uses a 32 MiB tmpfs. The test verifies the mount type and capacity before filling it.

- [x] Pause PostgreSQL for two seconds while 30 chat requests are outstanding. After unpause all 30 finished in 0.05 seconds without resubmission. Exit the chat process during the workload and let Docker restart it automatically. Restart and 30 additional verified sends took 0.42 seconds locally.
- [x] Reproduce a 15-second wiki save timeout during simultaneous edits. Each locked transaction previously acquired a second connection for permissions. Wiki 1.0.7 now uses the same transaction. With the wiki pool limited to one connection, verify all 90 revisions and 30 rejected read-only edits. Compare the full set of 120 chat messages, verify 60 files and confirm all 30 sessions are invalid after logout.
- [x] Verify existing WebDAV file hashes while full and after freeing space. Repeat the original 30 failed uploads after freeing space and compare exact bytes. Run `bash scripts/test-resource-recovery.sh` for configuration and routing failures, constrained memory and backend process recovery.
- [x] Reproduced HTTP 405 with 30 empty files on File Share 1.0.4. The 1.0.5 tests below cover this regression.
- [ ] Exercise host power loss, Docker daemon outage and persistent database disk exhaustion on dedicated infrastructure. A paused database and a bounded file volume do not reproduce those failures.

## File Share 1.0.5 upload safety, 2026-12-15

- [x] Run `python3 -B scripts/test-recovery.py --faults` on a 32 MiB tmpfs. All 30 creates and 30 replacements returned HTTP 507 when full. No failed create appeared on disk. Each original matched its SHA-256. After space was freed all 30 retries succeeded.
- [x] Interrupt PUT on a new path and an existing file, then PATCH an existing file with a truncated body. Check visibility during transfer and after disconnection. Force a zero-grace server restart after temporary space is in use. Verify the original and the return of free space. Verify conditional rejection, a successful range edit retaining its suffix and a shorter full replacement.
- [x] Run the WebDAV case of the stateful upgrade test from the previous pinned image to the new build. Verify files and configuration snapshots across a failed candidate rollback. Repeat cold recovery through Garage with the updated server.
- [ ] Check physical power loss on deployment storage and native clients that use multiple operations to replace a file. The build runs upstream single-root library tests. Multi-directory mounts are outside the ITBox configuration. Existing empty files from previous releases cannot be distinguished from intentional empty files and are left untouched.

# ITBox usability plan

## Scope and method

Keep the feature freeze and current design. Review existing routes, actions and error handling, then address one workflow at a time. Test behavior and add regression coverage before marking work complete. Dedicated layout checks are outside this plan. Keep performance tests at or below 30 simultaneous employees.

## Code review, 2026-12-12

This first pass covers the 22 Vue views and their shared navigation. The findings below come from source review. Only the scenarios recorded as tested have been exercised in this pass.

| Priority | View | Finding and next action |
| --- | --- | --- |
| 1 | Overview | Separate intentional stops from faults. Do not show zero counts or a first-install prompt during an outage. Connect reported problems to existing management pages. |
| 1 | Module Store | Uninstall currently runs on click. Explain what stops and what data remains before proceeding. |
| 1 | Users and Groups | Initial requests run independently without a page-level failure state. Distinguish directory or group outages from missing setup before prompting account creation. |
| 1 | Settings | Save errors can display raw API text. Use the shared error formatter and preserve edits on failure. |
| 1 | Wiki permissions | Failed catalog or page requests can leave setup or empty-list guidance visible. Gate those messages on successful loads. |
| 2 | Backup | Keep the distinction between file recovery and whole-platform replacement explicit. Test failed saves and stale folder selections. |
| 2 | Logs | A failed service lookup can interrupt opening module output. Provide a retry in the output tab. |
| 2 | Calendar settings | Check that a failed initial fetch leaves an explanation and retry instead of an empty settings panel. |
| 2 | Compute Mesh | Power actions use generic confirmations. Include the selected computer name in each confirmation. |
| 2 | VPN | Separate missing setup from unavailable service status. Retain the named access-removal confirmations. |
| 2 | Phone system | Verify that extension credential changes explain the impact before confirmation and report failures alongside the affected extension. |
| 2 | File Share | Retain distinct loading, unavailable and uninstalled states. Verify private access guidance after retry. |
| 3 | About | Reuse the shared error formatter for update failures to avoid raw server messages. |
| 3 | Admin and employee sign-in | Preserve separate sessions and clear throttling messages. Check retry when connectivity returns. |
| 2 | Employee home | Keep available services usable during a VPN failure. Check the empty state only after both requests complete. |
| 2 | Employee files | Announce service lookup failures and preserve the existing retry action. |
| 2 | Account | Check that password validation and server errors are announced and preserve account context. |
| 2 | Calendar | Verify failed saves and cancelled changes keep the original event and recurrence details. |
| 2 | Chat | Check send failure feedback and draft retention after reconnecting. |
| 2 | Phone | Check that a failed voicemail deletion leaves the item available and gives a clear retry path. |
| 2 | Wiki | Preserve the unsaved-change warning. Verify draft retention when saving fails. |

Priority 1 covers misleading status, consequential actions and access changes. Priority 2 covers recovery during everyday tasks. Priority 3 covers consistency and regression checks.

## First pass completed on 2026-12-12

- Overview now distinguishes disabled services, failed updates and failed health checks. The attention filter and count use the same rules. Backup and module problems link to management pages. A failed catalog request hides service totals while leaving available sign-in data visible.
- Module Store asks for confirmation before uninstalling and explains the effect on access and storage.
- Users and Groups waits for both requests before showing setup guidance. Failed requests offer a retry. Removing an account requires confirmation with the username.
- The production build, five frontend unit tests and 14 browser scenarios passed. Four new API fixture scenarios cover dashboard failures, service classification, directory retry and cancel or confirm behavior. The disposable PostgreSQL and OpenLDAP account journey also passed. Destructive confirmation tests use synthetic API responses.

Next review Settings save failures and Wiki permissions load failures. Keep existing controls and preserve unsaved edits.

## Settings and Wiki permissions, 2026-12-12

- Domain and theme settings show validation details, keep edits after failed saves and block duplicate submissions. Initial load failures offer a retry.
- Wiki permissions require successful loading before editing. Changing pages with edits requires confirmation. Saving the removal of all rules explains that every signed-in employee will gain read and write access.
- Browser tests use simulated API failures. Logging and permission enforcement remain server responsibilities. The existing audit and system-log integration tests passed against disposable PostgreSQL before and after the UI changes.

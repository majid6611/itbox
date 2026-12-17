# ITBox Chat desktop app — design

## Why
Staff keep chat in a browser tab they lose among others. A desktop app gives chat its own window, an unread count on the icon, alerts that arrive even when the tab is buried, and sign-in that is remembered.

## Goals
- Sign-in screen: **server address, username, password**. Then the chat people already use in the browser (reactions, mentions, mute, images, search all come with it — no second chat is written).
- Unread count on the icon (and in the tray tooltip), tray icon, close = hide to tray, start at login (on by default, can be turned off from the tray menu), single running copy.
- Desktop alerts for new messages (mentions still alert in muted chats — the web app already decides that).
- Remembers the server and username; the password is kept encrypted with the operating system's keychain (Electron `safeStorage`), and only if the system provides one. A session that expires is renewed silently with the saved password.
- Servers using the platform's own certificate authority: if the certificate isn't trusted, say so plainly and let the person trust that exact certificate (shown as a fingerprint) after confirming with their admin.
- Windows, Mac and Linux from one codebase; installers built by GitHub Actions.

## Non-goals
Automatic updates and the "new version" notice (need signed builds first — later), code signing (needs paid certificates; the maker decides), mobile, a second chat implementation, any server changes.

## Approach
Electron. The app is a thin shell: its own small sign-in page, then it signs in through the existing `POST /api/portal/login` in a persistent session and loads `<server>/portal/chat`. Unread count is read from the page title, which the web app already sets to "(3) Name". Links to other sites open in the system browser; same-server attachment links download through the signed-in session.

Rejected: Tauri (Rust toolchain, web view differs per OS, more to test); a native rewrite (duplicates every chat feature); a plain "install as app" browser feature (no tray, no badge, no keychain).

## Web app changes (small)
A message counts as seen only if the window is visible **and focused**: a visible but buried window now alerts and keeps messages unread, in the browser too.

## Layout
`desktop/` — `src/logic.js` (pure helpers, unit tested), `src/main.js`, `src/store.js`, `src/preload.js`, `src/login.html`; `.github/workflows/desktop.yml`.

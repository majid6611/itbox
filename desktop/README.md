# ITBox Chat (desktop)

A small Electron app for the company chat: sign in with **server address, username and password**, then use the same chat as the web portal in its own window.

- Unread count on the icon (and tray tooltip), tray icon, closing the window hides it to the tray, starts at login (turn off from the tray menu).
- Desktop alerts come from the chat page itself (mentions still alert in muted chats).
- Remembers the server and username. The password is kept only if the operating system has a keychain (Electron `safeStorage`); a session that expires (they last a week) is renewed silently with it.
- A server certificate the computer doesn't know (the platform's own CA) is not refused or silently accepted: sign-in waits and shows the certificate's fingerprint so the person can compare it with the one their admin gave them.
- Other sites open in the browser; files from the server download through the signed-in session.

## Develop
```
cd desktop
npm install
npm start          # run it
npm test           # unit tests (address handling, unread count, settings file)
npm run dist       # build an installer for this OS into dist/
```
`tests/smoke-cert.mjs` is an end-to-end check of the certificate prompt (see the header of that file).

Set `ITBOX_USER_DATA=/some/folder` to keep a test copy's settings apart from the real ones.

## Releasing
Push a tag `desktop-vX.Y.Z`. GitHub Actions builds the Windows (`.exe`), Mac (`.dmg`) and Linux (`.AppImage`, `.deb`) installers and attaches them to a release. The portal's chat page links to the newest `desktop-v…` release and picks the installer by extension (`.exe`, `.dmg`, `.AppImage`), so keep one of each in every release. Bump `version` in `package.json` and `package-lock.json` before tagging, or the files are named with the old version. They are **not code-signed** yet: Windows shows a "Windows protected your PC" notice and macOS asks to be opened from the right-click menu. Signing needs a paid certificate (Windows) and an Apple developer account (Mac). There is no automatic updater yet (it needs signed builds).

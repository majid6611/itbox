const { app, BrowserWindow, Tray, Menu, nativeImage, ipcMain, safeStorage, session, shell } = require('electron')
const path = require('node:path')
const { createStore } = require('./store')
const { serverCandidates, unreadFromTitle, sameOrigin, isLoginUrl, loginFailure } = require('./logic')

if (process.env.ITBOX_USER_DATA) app.setPath('userData', process.env.ITBOX_USER_DATA)
app.setAppUserModelId('com.itbox.chat')

const store = createStore(app.getPath('userData'), {
  available: () => safeStorage.isEncryptionAvailable(),
  encrypt: (s) => safeStorage.encryptString(s),
  decrypt: (b) => safeStorage.decryptString(b),
})

let win = null
let tray = null
let quitting = false
let server = '' // the origin we are signed in to
const startedHidden = process.argv.includes('--hidden')

if (!app.requestSingleInstanceLock()) {
  app.quit()
} else {
  app.on('second-instance', () => showWindow())
}

const image = (name) => nativeImage.createFromPath(path.join(__dirname, '..', 'build', name))
const ses = () => session.fromPartition('persist:itbox')

function showWindow() {
  if (!win) return
  if (win.isMinimized()) win.restore()
  win.show()
  win.focus()
}

// --- certificates ------------------------------------------------------------
// Normal certificates just work. One the computer doesn't know is refused
// unless the person has chosen to trust exactly that certificate for that host.
// A certificate the computer doesn't know is not refused out of hand and not
// accepted silently: the connection waits while the sign-in page shows the
// certificate's fingerprint and asks. (Waiting matters: a refusal is
// remembered by the network stack and could not be taken back.)
let pendingCert = null // { host, fingerprint, callback }
let certDeclined = false
function installCertificateCheck() {
  ses().setCertificateVerifyProc((request, callback) => {
    if (request.errorCode === 0) return callback(0)
    const fingerprint = request.certificate.fingerprint
    if (store.isTrusted(request.hostname, fingerprint)) return callback(0)
    // Only the sign-in page may ask; a certificate that changes while the chat is open is refused.
    if (!win || !win.webContents.getURL().startsWith('file:')) return callback(-2)
    if (pendingCert) pendingCert.callback(-2)
    pendingCert = { host: request.hostname, fingerprint, callback }
    win.webContents.send('cert-prompt', { host: request.hostname, fingerprint })
  })
}

function setupSession() {
  const s = ses()
  installCertificateCheck()
  // Only alerts are ever allowed; the chat has no other use for permissions.
  s.setPermissionRequestHandler((_wc, permission, cb) => cb(permission === 'notifications'))
  s.setPermissionCheckHandler((_wc, permission) => permission === 'notifications')
}

// --- signing in --------------------------------------------------------------
async function signInRequest(origin, username, password) {
  const res = await ses().fetch(origin + '/api/portal/login', {
    method: 'POST',
    headers: { 'content-type': 'application/json' },
    body: JSON.stringify({ username, password }),
    credentials: 'include',
  })
  return res.status
}

// Tries the address (https, then http when no scheme was typed). Resolves to
// { ok, origin } or { error } for the sign-in page to show.
async function signIn({ server: typed, username, password }) {
  certDeclined = false
  let candidates
  try {
    candidates = serverCandidates(typed)
  } catch (e) {
    return { error: e.message }
  }
  for (const origin of candidates) {
    let status
    try {
      status = await signInRequest(origin, username, password)
    } catch {
      if (certDeclined) return { error: 'You chose not to trust this server’s certificate, so you were not signed in.' }
      continue
    }
    if (status === 200) return { ok: true, origin }
    return { error: loginFailure(status) }
  }
  return { error: `Can’t reach ${String(typed).trim()}. Check the address and your connection.` }
}

function loadChat() {
  win.loadURL(server + '/portal/chat')
}

function showSignIn(message) {
  server = ''
  win.loadFile(path.join(__dirname, 'login.html'), { query: message ? { m: message } : {} })
}

ipcMain.handle('prefill', () => {
  const s = store.get()
  const m = new URL(win.webContents.getURL()).searchParams.get('m') || ''
  return { server: s.server, username: s.username, message: m }
})

ipcMain.handle('sign-in', async (_e, form) => {
  const r = await signIn(form)
  if (!r.ok) return r
  server = r.origin
  applyStartAtLogin()
  store.remember({ server, username: form.username, password: form.remember ? form.password : '' })
  loadChat()
  return { ok: true }
})

ipcMain.handle('cert-decision', (_e, allow) => {
  if (!pendingCert) return
  const { host, fingerprint, callback } = pendingCert
  pendingCert = null
  if (allow) {
    store.trust(host, fingerprint)
    callback(0)
  } else {
    certDeclined = true
    callback(-2)
  }
})

// The web session ended (it lasts a week): sign in again quietly if we can.
let renewing = false
let lastRenew = 0
async function renewSession() {
  if (renewing) return
  renewing = true
  try {
    const s = store.get()
    const pw = store.password()
    // Renewed a moment ago and still sent back to sign in: don't go round in circles.
    const justTried = Date.now() - lastRenew < 15000
    lastRenew = Date.now()
    if (s.server && s.username && pw && !justTried) {
      try {
        if ((await signInRequest(s.server, s.username, pw)) === 200) return loadChat()
      } catch {
        /* fall through to the sign-in page */
      }
    }
    showSignIn('Your session ended. Please sign in again.')
  } finally {
    renewing = false
  }
}

async function signOut() {
  store.forgetPassword()
  await ses().clearStorageData()
  setUnread(0)
  showSignIn('')
}

// --- unread count --------------------------------------------------------------
function setUnread(n) {
  app.setBadgeCount(n)
  if (tray) {
    tray.setImage(image(n ? 'tray-unread.png' : 'tray.png').resize({ width: 24, height: 24 }))
    tray.setToolTip(n ? `ITBox Chat — ${n} unread` : 'ITBox Chat')
  }
  if (win && process.platform === 'win32') win.setOverlayIcon(n ? image('badge.png') : null, n ? `${n} unread` : '')
}

// --- window, tray, menus ---------------------------------------------------------
function createWindow() {
  win = new BrowserWindow({
    width: 1100,
    height: 760,
    minWidth: 700,
    minHeight: 480,
    show: false,
    title: 'ITBox Chat',
    icon: image('icon.png'),
    autoHideMenuBar: true,
    webPreferences: { partition: 'persist:itbox', preload: path.join(__dirname, 'preload.js'), contextIsolation: true, sandbox: true },
  })
  const wc = win.webContents

  // Closing hides to the tray; Quit in the tray menu really quits.
  win.on('close', (e) => {
    if (!quitting) {
      e.preventDefault()
      win.hide()
    }
  })

  wc.on('page-title-updated', (_e, title) => setUnread(unreadFromTitle(title)))

  // Other sites open in the browser; files from our own server download through
  // the signed-in session (the browser would not have it).
  wc.setWindowOpenHandler(({ url }) => {
    if (server && sameOrigin(url, server)) wc.downloadURL(url)
    else if (/^https?:\/\//i.test(url)) shell.openExternal(url)
    return { action: 'deny' }
  })
  wc.on('will-navigate', (e, url) => {
    if (url.startsWith('file:')) return
    if (!server || !sameOrigin(url, server)) {
      e.preventDefault()
      if (/^https?:\/\//i.test(url)) shell.openExternal(url)
    }
  })
  const onNav = (_e, url) => {
    if (server && isLoginUrl(url, server)) renewSession()
  }
  wc.on('did-navigate', onNav)
  wc.on('did-navigate-in-page', onNav)
  wc.on('did-fail-load', (_e, code, _desc, url, isMain) => {
    if (isMain && code !== -3 && server && url.startsWith(server)) {
      win.loadFile(path.join(__dirname, 'offline.html'))
      // The server may just be restarting or the laptop waking up: keep trying.
      setTimeout(() => server && loadChat(), 5000)
    }
  })
}

function applyStartAtLogin() {
  app.setLoginItemSettings({ openAtLogin: store.get().startAtLogin, args: ['--hidden'] })
}

function buildTray() {
  tray = new Tray(image('tray.png').resize({ width: 24, height: 24 }))
  tray.setToolTip('ITBox Chat')
  tray.on('click', showWindow)
  const menu = () =>
    Menu.buildFromTemplate([
      { label: 'Open ITBox Chat', click: showWindow },
      {
        label: 'Start when I log in',
        type: 'checkbox',
        checked: store.get().startAtLogin,
        click: (item) => {
          store.setStartAtLogin(item.checked)
          applyStartAtLogin()
        },
      },
      { label: 'Sign out / change server', click: () => { showWindow(); signOut() } },
      { type: 'separator' },
      { label: 'Quit', click: () => app.quit() },
    ])
  tray.setContextMenu(menu())
}

function buildMenu() {
  Menu.setApplicationMenu(
    Menu.buildFromTemplate([
      ...(process.platform === 'darwin' ? [{ role: 'appMenu' }] : []),
      { label: 'Account', submenu: [{ label: 'Sign out / change server', click: signOut }] },
      { role: 'editMenu' },
      { role: 'viewMenu' },
    ]),
  )
}

app.on('before-quit', () => { quitting = true })
app.on('activate', showWindow)

app.whenReady().then(async () => {
  setupSession()
  createWindow()
  buildMenu()
  buildTray()

  const saved = store.get()
  if (saved.server) {
    server = saved.server
    // Straight to the chat; if the web session has lapsed the page lands on
    // the sign-in screen and renewSession takes it from there.
    loadChat()
    if (!startedHidden) win.show()
  } else {
    showSignIn('')
    win.show()
  }
})

// Never quit when the window closes — the app lives in the tray.
app.on('window-all-closed', () => {})

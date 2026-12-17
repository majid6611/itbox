// What the app remembers, in one small file in the app's own data folder.
// The password is only ever written encrypted by the operating system's
// keychain (Electron's safeStorage); if there is none, it is not kept.
const fs = require('node:fs')
const path = require('node:path')

function createStore(dir, crypto) {
  const file = path.join(dir, 'settings.json')
  const defaults = () => ({ server: '', username: '', startAtLogin: true, trusted: [] })

  function read() {
    try {
      const raw = JSON.parse(fs.readFileSync(file, 'utf8'))
      return { ...defaults(), ...raw, trusted: Array.isArray(raw.trusted) ? raw.trusted : [] }
    } catch {
      return defaults()
    }
  }
  function write(data) {
    fs.mkdirSync(dir, { recursive: true })
    fs.writeFileSync(file, JSON.stringify(data, null, 2), { mode: 0o600 })
  }

  return {
    // Everything except the password.
    get() {
      const { passwordEnc, ...rest } = read()
      return rest
    },
    remember({ server, username, password }) {
      const data = read()
      data.server = server
      data.username = username
      delete data.passwordEnc
      if (password && crypto.available()) data.passwordEnc = crypto.encrypt(password).toString('base64')
      write(data)
    },
    password() {
      const { passwordEnc } = read()
      if (!passwordEnc || !crypto.available()) return ''
      try {
        return crypto.decrypt(Buffer.from(passwordEnc, 'base64'))
      } catch {
        return ''
      }
    },
    forgetPassword() {
      const data = read()
      delete data.passwordEnc
      write(data)
    },
    trust(host, fingerprint) {
      const data = read()
      if (!data.trusted.some((t) => t.host === host && t.fingerprint === fingerprint)) data.trusted.push({ host, fingerprint })
      write(data)
    },
    isTrusted(host, fingerprint) {
      return read().trusted.some((t) => t.host === host && t.fingerprint === fingerprint)
    },
    setStartAtLogin(on) {
      const data = read()
      data.startAtLogin = !!on
      write(data)
    },
  }
}

module.exports = { createStore }

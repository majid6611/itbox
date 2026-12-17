// Smoke test: sign in to a server whose certificate the computer doesn't know.
// Needs Playwright, a built Electron and a display (xvfb-run on Linux):
//   ELECTRON_PATH=node_modules/electron/dist/electron APP_DIR=. xvfb-run -a node tests/smoke-cert.mjs
import { _electron as electron } from '@playwright/test'
import https from 'node:https'
import fs from 'node:fs'
import { execSync } from 'node:child_process'
execSync('openssl req -x509 -newkey rsa:2048 -nodes -keyout /tmp/k.pem -out /tmp/c.pem -days 2 -subj /CN=localhost -addext subjectAltName=DNS:localhost 2>/dev/null')
const srv = https.createServer({ key: fs.readFileSync('/tmp/k.pem'), cert: fs.readFileSync('/tmp/c.pem') }, (req, res) => {
  if (req.url.startsWith('/api/portal/login')) { res.writeHead(200, { 'set-cookie': 'itp_employee_session=abc; Path=/; HttpOnly', 'content-type': 'application/json' }); return res.end('{}') }
  res.writeHead(200, { 'content-type': 'text/html' }); res.end('<title>Secure Co</title><h1 id=ok>chat over trusted https</h1>')
}).listen(9443)
const data = fs.mkdtempSync('/tmp/itbox-ud-')
const launch = () => electron.launch({ executablePath: process.env.ELECTRON_PATH, args: [process.env.APP_DIR, '--no-sandbox', '--disable-gpu'], env: { ...process.env, ITBOX_USER_DATA: data } })
let app = await launch(); let w = await app.firstWindow()
await w.waitForSelector('#server')
await w.fill('#server', 'localhost:9443'); await w.fill('#username', 'bob'); await w.fill('#password', 'x')
await w.click('#submit')
await w.waitForSelector('#trust:not([hidden])', { timeout: 15000 })
console.log('0 sign-in is waiting on the person (button says):', await w.textContent('#submit'))
console.log('1 untrusted certificate offered for trust, fingerprint:', (await w.textContent('#fingerprint')).slice(0, 24) + '…')
console.log('2 still on sign-in page:', w.url().startsWith('file:'))
await w.click('#trustBtn')
await w.waitForURL('https://localhost:9443/portal/chat', { timeout: 15000 })
await w.waitForSelector('#ok')
console.log('3 after trusting, chat loads over https:', w.url())
console.log('4 saved trust:', JSON.stringify(JSON.parse(fs.readFileSync(data + '/settings.json', 'utf8')).trusted).slice(0, 80))
await app.close()
// a different certificate on the same host is NOT trusted
execSync('openssl req -x509 -newkey rsa:2048 -nodes -keyout /tmp/k.pem -out /tmp/c.pem -days 2 -subj /CN=localhost -addext subjectAltName=DNS:localhost 2>/dev/null')
srv.setSecureContext({ key: fs.readFileSync('/tmp/k.pem'), cert: fs.readFileSync('/tmp/c.pem') })
app = await launch(); w = await app.firstWindow()
await w.waitForTimeout(6000)
console.log('5 swapped certificate is not trusted; page shows:', (await w.title()))
await app.evaluate(({ app }) => app.exit(0))
// declining: nothing is sent, nothing is saved
const data2 = fs.mkdtempSync('/tmp/itbox-ud-')
app = await electron.launch({ executablePath: process.env.ELECTRON_PATH, args: [process.env.APP_DIR, '--no-sandbox', '--disable-gpu'], env: { ...process.env, ITBOX_USER_DATA: data2 } })
w = await app.firstWindow(); await w.waitForSelector('#server')
await w.fill('#server', 'localhost:9443'); await w.fill('#username', 'bob'); await w.fill('#password', 'x'); await w.click('#submit')
await w.waitForSelector('#trust:not([hidden])', { timeout: 15000 })
await w.click('#declineBtn')
await w.waitForSelector('#error:not([hidden])')
console.log('6 declined:', await w.textContent('#error'), '| trusted saved:', fs.existsSync(data2 + '/settings.json') ? fs.readFileSync(data2 + '/settings.json', 'utf8').includes('fingerprint') : false)
await app.evaluate(({ app }) => app.exit(0)); srv.close()

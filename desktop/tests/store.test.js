const test = require('node:test')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')
const { createStore } = require('../src/store')

const fake = (available = true) => ({
  available: () => available,
  encrypt: (s) => Buffer.from('enc:' + Buffer.from(s).toString('hex')),
  decrypt: (b) => Buffer.from(b.toString().slice(4), 'hex').toString(),
})
const tmp = () => fs.mkdtempSync(path.join(os.tmpdir(), 'itbox-store-'))

test('a fresh store is empty and starts at login by default', () => {
  const s = createStore(tmp(), fake())
  assert.deepEqual(s.get(), { server: '', username: '', startAtLogin: true, trusted: [] })
  assert.equal(s.password(), '')
})

test('server, username and password are remembered across restarts', () => {
  const dir = tmp()
  createStore(dir, fake()).remember({ server: 'http://a.test', username: 'bob', password: 'p@ss' })
  const again = createStore(dir, fake())
  assert.equal(again.get().server, 'http://a.test')
  assert.equal(again.get().username, 'bob')
  assert.equal(again.password(), 'p@ss')
})

test('the password is never written to disk as plain text', () => {
  const dir = tmp()
  createStore(dir, fake()).remember({ server: 'http://a.test', username: 'bob', password: 'p@ss-secret' })
  assert.ok(!fs.readFileSync(path.join(dir, 'settings.json'), 'utf8').includes('p@ss-secret'))
})

test('without a system keychain the password is not kept at all', () => {
  const dir = tmp()
  const s = createStore(dir, fake(false))
  s.remember({ server: 'http://a.test', username: 'bob', password: 'secret' })
  assert.equal(s.password(), '')
  assert.ok(!fs.readFileSync(path.join(dir, 'settings.json'), 'utf8').includes('secret'))
})

test('remembering without a password drops one saved earlier', () => {
  const s = createStore(tmp(), fake())
  s.remember({ server: 'http://a.test', username: 'bob', password: 'x' })
  s.remember({ server: 'http://a.test', username: 'bob', password: '' })
  assert.equal(s.password(), '')
})

test('signing out forgets the password but keeps server and username', () => {
  const s = createStore(tmp(), fake())
  s.remember({ server: 'http://a.test', username: 'bob', password: 'x' })
  s.forgetPassword()
  assert.equal(s.password(), '')
  assert.equal(s.get().username, 'bob')
})

test('a trusted certificate is tied to its host and fingerprint', () => {
  const dir = tmp()
  const s = createStore(dir, fake())
  s.trust('chat.local', 'sha256/AAA')
  assert.ok(createStore(dir, fake()).isTrusted('chat.local', 'sha256/AAA'))
  assert.ok(!s.isTrusted('chat.local', 'sha256/BBB'))
  assert.ok(!s.isTrusted('other.local', 'sha256/AAA'))
})

test('a damaged settings file is ignored rather than crashing', () => {
  const dir = tmp()
  fs.writeFileSync(path.join(dir, 'settings.json'), '{not json')
  assert.equal(createStore(dir, fake()).get().server, '')
})

test('start at login can be turned off and stays off', () => {
  const dir = tmp()
  createStore(dir, fake()).setStartAtLogin(false)
  assert.equal(createStore(dir, fake()).get().startAtLogin, false)
})

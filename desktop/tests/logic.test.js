const test = require('node:test')
const assert = require('node:assert/strict')
const { serverCandidates, unreadFromTitle, sameOrigin, isLoginUrl, loginFailure } = require('../src/logic')

test('an address with a scheme is used as it is, without a path', () => {
  assert.deepEqual(serverCandidates('http://192.168.1.10:8000/portal/chat'), ['http://192.168.1.10:8000'])
  assert.deepEqual(serverCandidates('  https://Chat.Example.com/ '), ['https://chat.example.com'])
})

test('an address without a scheme tries https first, then http', () => {
  assert.deepEqual(serverCandidates('chat.example.com'), ['https://chat.example.com', 'http://chat.example.com'])
  assert.deepEqual(serverCandidates('10.0.0.5:8000'), ['https://10.0.0.5:8000', 'http://10.0.0.5:8000'])
})

test('nonsense addresses are refused with a plain sentence', () => {
  for (const bad of ['', '   ', 'ftp://x.com', 'http://', 'a b c', 'javascript:alert(1)']) {
    assert.throws(() => serverCandidates(bad), /address/i, bad)
  }
})

test('the unread count is read from the page title', () => {
  assert.equal(unreadFromTitle('(3) Acme Corp'), 3)
  assert.equal(unreadFromTitle('(99+) Acme'), 99)
  assert.equal(unreadFromTitle('Acme Corp'), 0)
  assert.equal(unreadFromTitle('Acme (3) Corp'), 0)
  assert.equal(unreadFromTitle(''), 0)
})

test('same origin means scheme, host and port all match', () => {
  assert.ok(sameOrigin('http://a.test:8000/portal/chat', 'http://a.test:8000'))
  assert.ok(!sameOrigin('http://a.test:8001/x', 'http://a.test:8000'))
  assert.ok(!sameOrigin('https://a.test:8000/x', 'http://a.test:8000'))
  assert.ok(!sameOrigin('not a url', 'http://a.test'))
})

test('the portal sign-in page is recognised', () => {
  assert.ok(isLoginUrl('http://a.test/portal/login', 'http://a.test'))
  assert.ok(isLoginUrl('http://a.test/portal/login?x=1', 'http://a.test'))
  assert.ok(!isLoginUrl('http://a.test/portal/chat', 'http://a.test'))
  assert.ok(!isLoginUrl('http://other.test/portal/login', 'http://a.test'))
})

test('sign-in failures become plain sentences', () => {
  assert.match(loginFailure(401), /username or password/i)
  assert.match(loginFailure(429), /too many/i)
  assert.match(loginFailure(503), /unavailable|try again/i)
  assert.match(loginFailure(404), /isn.t an ITBox|not.*platform|check the address/i)
})

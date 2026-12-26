// Run only via test-browser-live.sh --load on the isolated fixture's loopback.
import assert from 'node:assert/strict'
import { setTimeout as sleep } from 'node:timers/promises'

const tiers = [10, 20, 30]
const rounds = 20
const password = 'fixture-user-2026'
async function request(path, cookie, body) {
  const response = await fetch('http://127.0.0.1:8080/api/' + path, {
    method: body ? 'POST' : 'GET',
    headers: { 'Content-Type': 'application/json', Cookie: cookie },
    body: body && JSON.stringify(body),
    signal: AbortSignal.timeout(10000),
  })
  assert.ok(response.ok, path + ' returned HTTP ' + response.status)
  const text = await response.text()
  if (path.endsWith('/login')) {
    const session = response.headers.get('set-cookie')?.split(';')[0]
    assert.ok(session, 'missing session cookie')
    return session
  }
  return text && JSON.parse(text)
}

const admin = await request('auth/login', '', { email: 'boss@example.test', password: 'fixture-admin-2026' })
await request('groups', admin, { name: 'sales' })
const users = Array.from({ length: Math.max(...tiers) }, (_, i) => 'staff' + (i + 1))
for (const username of users) {
  await request('users', admin, { username, password, groups: ['sales'], name: 'Employee ' + username, email: username + '@example.test' })
}
await request('auth/logout', admin, {})

for (const count of tiers) {
  const sessions = await Promise.all(users.slice(0, count).map(async username => ({
    username, cookie: await request('portal/login', '', { username, password }),
  })))
  assert.equal(new Set(sessions.map(s => s.cookie)).size, count)
  const times = []
  for (let round = 0; round < rounds; round++) {
    await Promise.all(sessions.map(async ({ username, cookie }) => {
      for (const path of ['portal/me', 'portal/modules']) {
        const start = performance.now()
        const data = await request(path, cookie)
        times.push(performance.now() - start)
        if (path === 'portal/me') {
          assert.equal(data.username, username)
          assert.deepEqual(data.groups, ['sales'])
        } else assert.ok(data.modules && typeof data.modules === 'object')
      }
    }))
    if (round + 1 < rounds) await sleep(500)
  }
  await Promise.all(sessions.map(({ cookie }) => request('portal/logout', cookie, {})))
  times.sort((a, b) => a - b)
  const percentile = p => times[Math.ceil(times.length * p) - 1].toFixed(1)
  console.log(count + ' users, ' + times.length + ' verified reads, p50 ' + percentile(.5) + ' ms, p95 ' + percentile(.95) + ' ms, max ' + percentile(1) + ' ms')
}

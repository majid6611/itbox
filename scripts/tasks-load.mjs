// Load test for the Tasks module against a running installation: one board with
// 500 cards, ten people using it at once, and a desktop and a slowed phone
// browser measuring what a person would feel. It deletes its board afterwards.
//
//   BASE=http://office.example USERS=a,b,c,d,e,f,g,h,i,j PASS=... \
//   CHROME=http://127.0.0.1:9333 node scripts/tasks-load.mjs
//
// CHROME is a running Chrome's debugging address. MINUTES (5) and KEEP=1 are
// optional. PLAYWRIGHT can point at a playwright-core install.
const { chromium } = await import(process.env.PLAYWRIGHT ?? 'playwright-core')
const base = process.env.BASE
const users = process.env.USERS.split(',')
const minutes = Number(process.env.MINUTES ?? 5)
const sleep = (ms) => new Promise((r) => setTimeout(r, ms))
const pick = (a) => a[Math.floor(Math.random() * a.length)]

const timings = []
const failures = []
async function signIn(user) {
  const res = await fetch(`${base}/api/portal/login`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: user, password: process.env.PASS }),
  })
  if (!res.ok) throw new Error(`sign in ${user}: ${res.status} ${await res.text()}`)
  const cookie = res.headers.getSetCookie()[0].split(';')[0]
  return async (method, path, body, allow = []) => {
    const from = performance.now()
    const r = await fetch(`${base}/api/portal/tasks${path}`, {
      method,
      headers: { Cookie: cookie, 'Content-Type': 'application/json' },
      body: body ? JSON.stringify(body) : undefined,
    })
    const text = await r.text()
    timings.push(performance.now() - from)
    if (!r.ok && !allow.includes(r.status)) failures.push(`${method} ${path}: ${r.status} ${text.slice(0, 120)}`)
    return { status: r.status, bytes: text.length, body: text ? JSON.parse(text) : null, cookie }
  }
}

const people = []
for (const u of users) people.push(await signIn(u))
const lead = people[0]

const id = (await lead('POST', '/boards', { name: 'Load test', columns: ['Backlog', 'To do', 'Doing', 'Review', 'Done'] })).body.id
for (const u of users.slice(1)) await lead('PUT', `/boards/${id}/members/${u}`, { admin: false })
let board = (await lead('GET', `/boards/${id}`)).body
console.log('seeding 500 cards')
for (let i = 0; i < 500; i++) {
  const made = (await lead('POST', `/boards/${id}/cards`, { column_id: board.columns[i % 5].id, title: `Task ${i} — follow up with the client about the year end papers` })).body.id
  if (i % 2 === 0) await lead('PATCH', `/cards/${made}`, { rev: 1, title: `Task ${i} — follow up`, description: 'Some notes.', assignee: users[i % users.length], due: i % 3 ? '2027-03-01' : '2020-01-01' })
}
const first = await lead('GET', `/boards/${id}`)
console.log('board payload', Math.round(first.bytes / 1024), 'KB')
timings.length = 0

let stop = false
async function person(call) {
  let version = 0
  let seen
  while (!stop) {
    const r = await call('GET', `/boards/${id}${version ? `?since=${version}` : ''}`)
    if (r.status === 200) {
      seen = r.body
      version = seen.version
    }
    const cards = seen.columns.flatMap((c) => c.cards)
    const card = pick(cards)
    const dice = Math.random()
    // Others act at the same time, so a card can be gone or changed: 404 and 409 are answers, not faults.
    if (dice < 0.5) {
      const to = pick(seen.columns)
      await call('POST', `/cards/${card.id}/move`, { column_id: to.id, before: pick(to.cards)?.id ?? null }, [404, 409])
    } else if (dice < 0.7) {
      await call('PATCH', `/cards/${card.id}`, { rev: card.rev, title: card.title, description: 'Edited.', assignee: card.assignee, due: card.due }, [404, 409])
    } else if (dice < 0.8) {
      await call('POST', `/boards/${id}/cards`, { column_id: pick(seen.columns).id, title: 'Added under load' })
      await call('POST', `/cards/${card.id}/archive`, {}, [404, 409])
    }
    await sleep(1000 + Math.random() * 2000)
  }
}

const browser = await chromium.connectOverCDP(process.env.CHROME)
async function watch(label, options, slowdown, limit) {
  const context = await browser.newContext({ baseURL: base, ...options })
  await context.request.post('/api/portal/login', { data: { username: users[0], password: process.env.PASS } })
  const page = await context.newPage()
  const errors = []
  page.on('pageerror', (e) => errors.push(e.message))
  const cdp = await context.newCDPSession(page)
  await cdp.send('Performance.enable')
  await cdp.send('Emulation.setCPUThrottlingRate', { rate: slowdown })
  const heap = async () => {
    const { metrics } = await cdp.send('Performance.getMetrics')
    const m = Object.fromEntries(metrics.map((x) => [x.name, x.value]))
    return { MB: +(m.JSHeapUsedSize / 1048576).toFixed(1), nodes: m.Nodes }
  }
  const from = Date.now()
  await page.goto(`/portal/tasks/${id}`)
  await page.waitForFunction(() => document.querySelectorAll('.cards li').length >= 500, null, { timeout: 60000 })
  await page.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))))
  const shownMs = Date.now() - from
  const result = { label, shownMs, limitMs: limit, atLoad: await heap() }
  return { context, page, cdp, result, errors, heap }
}

// Records the gaps between frames while fn runs.
async function frames(page, fn) {
  await page.evaluate(() => {
    window.gaps = []
    let last = performance.now()
    window.counting = true
    const tick = (now) => {
      window.gaps.push(now - last)
      last = now
      if (window.counting) requestAnimationFrame(tick)
    }
    requestAnimationFrame(tick)
  })
  await fn()
  return page.evaluate(() => {
    window.counting = false
    const g = window.gaps.slice(1).sort((a, b) => a - b)
    return { frames: g.length, p95: Math.round(g[Math.floor(g.length * 0.95)]), worst: Math.round(g.at(-1)) }
  })
}

async function dragOnce(view, touch) {
  const { page, cdp } = view
  const lists = page.locator('.cards')
  const source = lists.nth(0).locator('li').first()
  const moved = await source.getAttribute('data-id')
  await source.scrollIntoViewIfNeeded()
  const a = await source.boundingBox()
  const b = await lists.nth(1).locator('li').first().boundingBox()
  const x = a.x + a.width / 2
  const y = a.y + a.height / 2
  const tx = Math.min(b.x + b.width / 2, page.viewportSize().width - 20)
  const gaps = await frames(page, async () => {
    if (touch) {
      const send = (type, px, py) => cdp.send('Input.dispatchTouchEvent', { type, touchPoints: type === 'touchEnd' ? [] : [{ x: px, y: py }] })
      await send('touchStart', x, y)
      await sleep(400)
      for (let i = 1; i <= 30; i++) {
        await send('touchMove', x + ((tx - x) * i) / 30, y + ((b.y + 10 - y) * i) / 30)
        await sleep(16)
      }
      await send('touchEnd')
    } else {
      await page.mouse.move(x, y)
      await page.mouse.down()
      for (let i = 1; i <= 30; i++) {
        await page.mouse.move(x + ((tx - x) * i) / 30, y + ((b.y + 10 - y) * i) / 30)
        await sleep(16)
      }
      await page.mouse.up()
    }
  })
  await sleep(800)
  const stayed = await lists.nth(0).locator(`li[data-id="${moved}"]`).count()
  return { ...gaps, leftItsColumn: stayed === 0 }
}

const desktop = await watch('desktop', { viewport: { width: 1440, height: 900 } }, 1, 2000)
const phone = await watch('phone, 4x slower', { viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true, deviceScaleFactor: 3 }, 4, 4000)
const views = [desktop, phone]
for (const v of views) v.result.dragQuiet = await dragOnce(v, v === phone)

console.log(`${users.length} people for ${minutes} minutes`)
const working = Promise.all(people.map(person))
await sleep(15000)
for (const v of views) v.result.dragBusy = await dragOnce(v, v === phone)
await sleep(Math.max(0, minutes * 60000 - 30000))
for (const v of views) {
  v.result.dragLate = await dragOnce(v, v === phone)
  v.result.atEnd = await v.heap()
  v.result.errors = v.errors
  console.log(JSON.stringify(v.result))
}
stop = true
await working

board = (await lead('GET', `/boards/${id}`)).body
const ids = board.columns.flatMap((c) => c.cards.map((k) => k.id))
timings.sort((a, b) => a - b)
console.log(
  JSON.stringify({
    requests: timings.length,
    p50ms: Math.round(timings[Math.floor(timings.length / 2)]),
    p95ms: Math.round(timings[Math.floor(timings.length * 0.95)]),
    cards: ids.length,
    duplicates: ids.length - new Set(ids).size,
    failures: failures.length,
  }),
)
for (const f of failures.slice(0, 10)) console.log(f)
if (!process.env.KEEP) await lead('DELETE', `/boards/${id}`)
for (const v of views) await v.context.close()
process.exit(0)

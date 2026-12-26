// The office editor, in a real browser against a running platform with the
// Office and File Share modules. Heavy, so it only runs when asked:
//
//   OFFICE_URL=http://localhost:8000 OFFICE_USERS=a,b,c OFFICE_PASSWORD=... \
//     LIVE_TEST=1 npx playwright test office
//
// The first two employees share a group; the third is in another. CDP=<url>
// drives an already running Chrome instead of starting one.
import { test, expect, chromium, type Browser, type Page } from '@playwright/test'
import { inflateRawSync } from 'node:zlib'

const base = process.env.OFFICE_URL ?? ''
const users = (process.env.OFFICE_USERS ?? '').split(',')
const password = process.env.OFFICE_PASSWORD ?? ''
const group = process.env.OFFICE_GROUP ?? 'sales'

test.skip(!base, 'set OFFICE_URL to run the office editor test')
test.describe.configure({ mode: 'serial', timeout: 600_000 })

let browser: Browser
test.beforeAll(async () => {
  browser = process.env.CDP ? await chromium.connectOverCDP(process.env.CDP) : await chromium.launch()
})

async function signIn(user: string) {
  const context = await browser.newContext({ baseURL: base, viewport: { width: 1300, height: 850 }, ignoreHTTPSErrors: true })
  const res = await context.request.post('/api/portal/login', { data: { username: user, password } })
  expect(res.ok(), `sign in ${user}`).toBeTruthy()
  return context.newPage()
}

// The text of every XML part of an office file, read from its zip directory.
function officeText(zip: Buffer) {
  const end = zip.lastIndexOf(Buffer.from([0x50, 0x4b, 5, 6]))
  let at = zip.readUInt32LE(end + 16)
  let text = ''
  for (let i = 0; i < zip.readUInt16LE(end + 10); i++) {
    const method = zip.readUInt16LE(at + 10)
    const size = zip.readUInt32LE(at + 20)
    const nameLen = zip.readUInt16LE(at + 28)
    const name = zip.toString('utf8', at + 46, at + 46 + nameLen)
    const local = zip.readUInt32LE(at + 42)
    const from = local + 30 + zip.readUInt16LE(local + 26) + zip.readUInt16LE(local + 28)
    const data = zip.subarray(from, from + size)
    if (/^(word\/document|xl\/sharedStrings|xl\/worksheets\/sheet1|ppt\/slides\/slide1)\.xml$/.test(name))
      text += (method === 8 ? inflateRawSync(data) : data).toString('utf8').replace(/<[^>]+>/g, '')
    at += 46 + nameLen + zip.readUInt16LE(at + 30) + zip.readUInt16LE(at + 32)
  }
  return text
}

const q = encodeURIComponent
async function content(page: Page, path: string) {
  const res = await page.request.get(`/api/portal/files/download?path=${q(path)}`)
  return res.ok() ? officeText(await res.body()) : ''
}
async function names(page: Page, folder: string) {
  const res = await page.request.get(`/api/portal/files?path=${q(folder)}`)
  return ((await res.json()).items as { name: string; size: number }[])
}

async function ready(page: Page) {
  const editor = page.frameLocator('iframe[name="frameEditor"]')
  await expect(editor.locator('#editor_sdk canvas').first()).toBeVisible({ timeout: 90_000 })
  await expect(editor.locator('.asc-loadmask')).toHaveCount(0, { timeout: 90_000 })
  await page.waitForTimeout(4000)
  return editor
}
async function open(page: Page, path: string) {
  await page.goto(`/portal/office?path=${q(path)}`)
  return ready(page)
}
async function type(page: Page, text: string) {
  await page.frameLocator('iframe[name="frameEditor"]').locator('#editor_sdk').click({ position: { x: 400, y: 200 } })
  await page.keyboard.type(text, { delay: 40 })
  await page.waitForTimeout(3000)
}
async function save(page: Page) {
  await page.keyboard.press('Control+s')
  await page.waitForTimeout(3000)
}
const leave = async (page: Page) => {
  await page.getByRole('link', { name: 'Back to Files' }).click()
  await expect(page.getByRole('heading', { name: 'Files' })).toBeVisible()
}

// After a (re)start the editor takes a few minutes before it answers.
async function editorUp(page: Page) {
  await expect
    .poll(async () => (await page.request.get('/office-editor/healthcheck').catch(() => null))?.text(), { timeout: 420_000, intervals: [5000] })
    .toBe('true')
}

const stamp = Date.now().toString(36)

test('new document from the Files page, edited by two people at once', async () => {
  const [a, b] = [await signIn(users[0]), await signIn(users[1])]
  await a.goto('/portal/files')
  await a.getByRole('link', { name: group, exact: true }).click()
  await a.getByRole('button', { name: 'New document' }).click()
  await a.getByPlaceholder('Name', { exact: true }).fill(`Plan ${stamp}`)
  await a.getByRole('button', { name: 'Create' }).click()
  await ready(a)
  const path = `${group}/Plan ${stamp}.docx`
  await open(b, path)
  await type(a, 'FromFirst ')
  await type(b, 'FromSecond ')
  await a.screenshot({ path: 'test-results/office-two-people.png' })
  await save(a)
  await expect.poll(() => content(a, path), { timeout: 30_000 }).toContain('FromFirst')
  await leave(a)
  await leave(b)
  await expect.poll(() => content(a, path), { timeout: 60_000 }).toContain('FromSecond')
  expect(await content(a, path)).toContain('FromFirst')
  // Back on the same folder, where clicking the name opens it again.
  await a.getByRole('link', { name: `Plan ${stamp}.docx` }).click()
  await ready(a)
  await a.context().close()
  await b.context().close()
})

for (const [kind, label] of [['xlsx', 'Spreadsheet'], ['pptx', 'Presentation']]) {
  test(`${label.toLowerCase()} is created, edited and saved`, async () => {
    const a = await signIn(users[0])
    const made = await a.request.post('/api/portal/office/new', { data: { path: group, kind, name: `${label} ${stamp}` } })
    const path = (await made.json()).path as string
    await open(a, path)
    if (kind === 'pptx') {
      await a.frameLocator('iframe[name="frameEditor"]').locator('#editor_sdk').dblclick({ position: { x: 480, y: 250 } })
      await a.keyboard.type('TypedHere', { delay: 40 })
      await a.waitForTimeout(3000)
    } else {
      await type(a, 'TypedHere')
      await a.keyboard.press('Enter')
      await a.waitForTimeout(2000)
    }
    await a.screenshot({ path: `test-results/office-${kind}.png` })
    await save(a)
    await leave(a)
    await expect.poll(() => content(a, path), { timeout: 60_000 }).toContain('TypedHere')
    await a.context().close()
  })
}

test('a file changed outside while open is kept, and the editor saves a copy', async () => {
  const [a, b] = [await signIn(users[0]), await signIn(users[1])]
  const made = await a.request.post('/api/portal/office/new', { data: { path: group, kind: 'docx', name: `Clash ${stamp}` } })
  const path = (await made.json()).path as string
  await open(a, path)
  await type(a, 'EditorWork ')
  // Someone else replaces the file under the same name.
  await b.request.post('/api/portal/files/delete', { data: { path } })
  const up = await b.request.put(`/api/portal/files/upload?path=${q(group)}&name=${q(`Clash ${stamp}.docx`)}`, { data: 'the outside version' })
  expect(up.ok()).toBeTruthy()
  await save(a)
  const copy = `${group}/Clash ${stamp} (2).docx`
  await expect.poll(() => content(a, copy), { timeout: 30_000 }).toContain('EditorWork')
  const outside = await a.request.get(`/api/portal/files/download?path=${q(path)}`)
  expect(await outside.text()).toBe('the outside version')
  await a.context().close()
  await b.context().close()
})

test('someone from another group cannot open the group file', async () => {
  const c = await signIn(users[2])
  const res = await c.request.get(`/api/portal/office/config?path=${q(`${group}/Plan ${stamp}.docx`)}`)
  expect(res.status()).toBe(404)
  await c.context().close()
})

test('an empty file opens as a blank one and stays empty unless edited', async () => {
  const a = await signIn(users[0])
  const name = `Empty ${stamp}.docx`
  await a.request.put(`/api/portal/files/upload?path=${q(group)}&name=${q(name)}`, { data: '' })
  await open(a, `${group}/${name}`)
  await leave(a)
  await a.waitForTimeout(15_000)
  expect((await names(a, group)).find((f) => f.name === name)?.size).toBe(0)
  await a.context().close()
})

test('a damaged file shows an error and is left alone', async () => {
  const a = await signIn(users[0])
  const path = `${group}/Broken ${stamp}.docx`
  const junk = 'PK this is not a real document'
  await a.request.put(`/api/portal/files/upload?path=${q(group)}&name=${q(`Broken ${stamp}.docx`)}`, { data: junk })
  await a.goto(`/portal/office?path=${q(path)}`)
  await a.waitForTimeout(20_000)
  await a.screenshot({ path: 'test-results/office-broken.png' })
  await leave(a)
  await a.waitForTimeout(15_000)
  const res = await a.request.get(`/api/portal/files/download?path=${q(path)}`)
  expect(await res.text()).toBe(junk)
  await a.context().close()
})

// Needs the administrator, so only with OFFICE_ADMIN_EMAIL/PASSWORD set.
test('disabling the module writes open documents to the share first', async () => {
  const email = process.env.OFFICE_ADMIN_EMAIL
  test.skip(!email, 'set OFFICE_ADMIN_EMAIL and OFFICE_ADMIN_PASSWORD')
  const a = await signIn(users[0])
  const admin = await browser.newContext({ baseURL: base, ignoreHTTPSErrors: true })
  const login = await admin.request.post('/api/auth/login', { data: { email, password: process.env.OFFICE_ADMIN_PASSWORD } })
  expect(login.ok()).toBeTruthy()
  const made = await a.request.post('/api/portal/office/new', { data: { path: group, kind: 'docx', name: `Stop ${stamp}` } })
  const path = (await made.json()).path as string
  await open(a, path)
  await type(a, 'NeverPressedSave ')
  const off = await admin.request.post('/api/modules/office/disable', { timeout: 180_000 })
  expect(off.ok()).toBeTruthy()
  try {
    await expect.poll(() => content(a, path), { timeout: 60_000 }).toContain('NeverPressedSave')
  } finally {
    expect((await admin.request.post('/api/modules/office/enable', { timeout: 180_000 })).ok()).toBeTruthy()
    await editorUp(a)
  }
  await admin.close()
  await a.context().close()
})

// An update is a reinstall over the running module: the editor must come back.
test('reinstalling the module leaves a working editor', async () => {
  const email = process.env.OFFICE_ADMIN_EMAIL
  test.skip(!email, 'set OFFICE_ADMIN_EMAIL and OFFICE_ADMIN_PASSWORD')
  const a = await signIn(users[0])
  const admin = await browser.newContext({ baseURL: base, ignoreHTTPSErrors: true })
  expect((await admin.request.post('/api/auth/login', { data: { email, password: process.env.OFFICE_ADMIN_PASSWORD } })).ok()).toBeTruthy()
  expect((await admin.request.post('/api/modules/office/install', { data: {} })).ok()).toBeTruthy()
  // The install runs in the background: first the platform finishes, then the
  // new container gets ready.
  await expect
    .poll(async () => (await (await admin.request.get('/api/modules')).json()).statuses.find((s: { module_id: string }) => s.module_id === 'office')?.status, { timeout: 300_000, intervals: [3000] })
    .toBe('running')
  await editorUp(a)
  const made = await a.request.post('/api/portal/office/new', { data: { path: group, kind: 'docx', name: `Again ${stamp}` } })
  await open(a, (await made.json()).path)
  await admin.close()
  await a.context().close()
})

async function signInAdmin() {
  const admin = await browser.newContext({ baseURL: base, ignoreHTTPSErrors: true })
  const login = await admin.request.post('/api/auth/login', { data: { email: process.env.OFFICE_ADMIN_EMAIL, password: process.env.OFFICE_ADMIN_PASSWORD } })
  expect(login.ok()).toBeTruthy()
  return admin
}

for (const how of ['disabled', 'deleted']) {
  test(`someone ${how} while editing is put out of the document`, async () => {
    test.skip(!process.env.OFFICE_ADMIN_EMAIL, 'set OFFICE_ADMIN_EMAIL and OFFICE_ADMIN_PASSWORD')
    const admin = await signInAdmin()
    const name = `leaver${how}${stamp}`
    const made = await admin.request.post('/api/users', { data: { username: name, email: `${name}@example.test`, name, password, groups: [group] } })
    expect(made.ok(), await made.text()).toBeTruthy()
    const a = await signIn(users[0])
    const b = await signIn(name)
    const doc = await a.request.post('/api/portal/office/new', { data: { path: group, kind: 'docx', name: `Leave ${how} ${stamp}` } })
    const path = (await doc.json()).path as string
    await open(a, path)
    await open(b, path)
    await type(b, 'BeforeLosing ')
    const off = how === 'disabled'
      ? await admin.request.post(`/api/users/${name}/disable`)
      : await admin.request.delete(`/api/users/${name}`)
    expect(off.ok(), await off.text()).toBeTruthy()
    await b.waitForTimeout(90_000) // the platform checks once a minute
    await type(b, 'AfterLosing ')
    await b.screenshot({ path: `test-results/office-${how}.png` })
    // At the end of the text, so the click can't split the other person's word.
    await a.frameLocator('iframe[name="frameEditor"]').locator('#editor_sdk').click({ position: { x: 400, y: 200 } })
    await a.keyboard.press('Control+End')
    await a.keyboard.type('StillHere ', { delay: 40 })
    await a.waitForTimeout(3000)
    await save(a)
    await b.screenshot({ path: `test-results/office-${how}-after.png` })
    await leave(a)
    await expect.poll(() => content(a, path), { timeout: 60_000 }).toContain('StillHere')
    expect(await content(a, path)).toContain('BeforeLosing')
    expect(await content(a, path)).not.toContain('AfterLosing')
    if (how === 'disabled') await admin.request.delete(`/api/users/${name}`)
    await admin.close()
    await a.context().close()
    await b.context().close()
  })
}

test('work closed while File Share is down is written when it is back', async () => {
  test.skip(!process.env.OFFICE_ADMIN_EMAIL, 'set OFFICE_ADMIN_EMAIL and OFFICE_ADMIN_PASSWORD')
  const admin = await signInAdmin()
  const a = await signIn(users[0])
  const doc = await a.request.post('/api/portal/office/new', { data: { path: group, kind: 'docx', name: `Down ${stamp}` } })
  const path = (await doc.json()).path as string
  await open(a, path)
  await type(a, 'ClosedWhileDown ')
  expect((await admin.request.post('/api/modules/fileshare-webdav/disable', { timeout: 180_000 })).ok()).toBeTruthy()
  try {
    await a.goto('about:blank') // the last person leaves
    await a.waitForTimeout(45_000) // the editor hands the document over
  } finally {
    expect((await admin.request.post('/api/modules/fileshare-webdav/enable', { timeout: 180_000 })).ok()).toBeTruthy()
  }
  await expect.poll(() => content(a, path), { timeout: 200_000, intervals: [10_000] }).toContain('ClosedWhileDown')
  await admin.close()
  await a.context().close()
})

import { test, expect, type Page } from '@playwright/test'

// Synthetic data only. A small stand-in for the service, enough to follow
// what the pages send and show.
type Card = { id: number; title: string; description: string; assignee: string | null; due: string | null; rev: number; archived?: boolean }
type Column = { id: number; name: string; cards: Card[] }

export async function tasksApi(page: Page, { admin = true, language = 'en' } = {}) {
  const state = {
    version: 1,
    name: 'Office move',
    gone: false,
    boards: [{ id: 1, name: 'Office move', admin }],
    members: [{ username: 'ann', admin: true, disabled: false }, { username: 'ben', admin: false, disabled: false }],
    columns: [
      { id: 10, name: 'To do', cards: [
        { id: 1, title: 'Order desks', description: '', assignee: 'ben', due: '2020-01-03', rev: 1 },
        { id: 2, title: 'Call the internet company', description: 'ask for fibre', assignee: null, due: null, rev: 1 },
      ] },
      { id: 11, name: 'Doing', cards: [{ id: 3, title: 'Sign lease', description: '', assignee: 'ann', due: null, rev: 1 }] },
      { id: 12, name: 'Done', cards: [] },
    ] as Column[],
    archived: [] as (Card & { column: string; columnId: number })[],
    sent: [] as { method: string; path: string; body: any }[],
  }
  const find = (id: number) => state.columns.flatMap(c => c.cards.map(card => ({ card, column: c }))).find(x => x.card.id === id)
  await page.context().route('**/api/**', async route => {
    const req = route.request()
    const url = new URL(req.url())
    const path = url.pathname.slice(4)
    const method = req.method()
    const body = method === 'GET' || method === 'DELETE' ? null : req.postDataJSON()
    if (method !== 'GET') state.sent.push({ method, path, body })
    const reply = (json: unknown, status = 200) => route.fulfill({ status, json })
    const done = () => { state.version++; return route.fulfill({ status: 204 }) }
    if (path === '/theme') return reply({ theme: 'slate' })
    if (path === '/portal/me') return reply({ username: 'ann', groups: [], language })
    if (path === '/portal/modules') return reply({ modules: { tasks: true } })
    const p = path.replace('/portal/tasks', '')
    if (p === '/boards' && method === 'GET') return reply(state.boards)
    if (p === '/boards' && method === 'POST') { state.boards.push({ id: 2, name: body.name, admin: true }); return reply({ id: 2 }) }
    if (p === '/people') return reply(['ann', 'ben', 'cat'])
    let m: RegExpMatchArray | null
    if ((m = p.match(/^\/boards\/(\d+)$/))) {
      if (state.gone) return reply({ detail: 'This board does not exist, or you are not on it.' }, 404)
      if (method !== 'GET') return done()
      if (url.searchParams.get('since') === String(state.version)) return route.fulfill({ status: 204 })
      return reply({ id: Number(m[1]), name: state.name, version: state.version, admin, members: state.members,
        columns: state.columns.map(c => ({ id: c.id, name: c.name, cards: c.cards.map(k => ({ id: k.id, title: k.title, assignee: k.assignee, due: k.due, has_description: !!k.description, rev: k.rev })) })) })
    }
    if (p.match(/^\/boards\/\d+\/archived$/)) return reply(state.archived.map(a => ({ id: a.id, title: a.title, column: a.column })))
    if (p.match(/^\/boards\/\d+\/cards$/)) {
      state.columns.find(c => c.id === body.column_id)!.cards.push({ id: 100 + state.sent.length, title: body.title, description: '', assignee: null, due: null, rev: 1 })
      state.version++
      return reply({ id: 100 })
    }
    if ((m = p.match(/^\/cards\/(\d+)$/))) {
      const id = Number(m[1])
      const hit = find(id)
      if (method === 'DELETE') { state.archived = state.archived.filter(a => a.id !== id); return done() }
      if (!hit) return reply({ detail: 'This card no longer exists.' }, 404)
      const full = () => ({ ...hit.card, board_id: 1, column_id: hit.column.id, archived: false })
      if (method === 'GET') return reply(full())
      if (body.rev !== hit.card.rev) return reply({ detail: 'Someone else changed this card.', card: full() }, 409)
      Object.assign(hit.card, body, { rev: hit.card.rev + 1 })
      state.version++
      return reply(full())
    }
    if ((m = p.match(/^\/cards\/(\d+)\/(move|archive|restore)$/))) {
      const id = Number(m[1])
      if (m[2] === 'archive') {
        const hit = find(id)!
        hit.column.cards.splice(hit.column.cards.indexOf(hit.card), 1)
        state.archived.push({ ...hit.card, column: hit.column.name, columnId: hit.column.id })
      } else if (m[2] === 'restore') {
        const a = state.archived.find(x => x.id === id)!
        state.archived = state.archived.filter(x => x.id !== id)
        state.columns.find(c => c.id === a.columnId)!.cards.push(a)
      } else {
        const hit = find(id)!
        hit.column.cards.splice(hit.column.cards.indexOf(hit.card), 1)
        const to = state.columns.find(c => c.id === body.column_id)!
        const at = to.cards.findIndex(c => c.id === body.before)
        to.cards.splice(at < 0 ? to.cards.length : at, 0, hit.card)
      }
      return done()
    }
    if ((m = p.match(/^\/boards\/\d+\/columns\/(\d+)\/move$/))) {
      const from = state.columns.findIndex(c => c.id === Number(m![1]))
      const [col] = state.columns.splice(from, 1)
      const at = state.columns.findIndex(c => c.id === body.before)
      state.columns.splice(at < 0 ? state.columns.length : at, 0, col)
      return done()
    }
    if (p.startsWith('/boards/')) return done()
    return reply({})
  })
  return state
}

const column = (page: Page, name: string) => page.locator('section.column').filter({ has: page.getByRole('heading', { name }) })

test('boards list: opens a board and creates one with translated columns', async ({ page }) => {
  const state = await tasksApi(page)
  await page.goto('/portal/tasks')
  await expect(page.getByRole('link', { name: 'Office move' })).toBeVisible()
  await page.getByLabel('Board name').fill('Year end')
  await page.getByRole('button', { name: 'Create board' }).click()
  await expect(page).toHaveURL(/\/portal\/tasks\/2$/)
  expect(state.sent[0].body).toEqual({ name: 'Year end', columns: ['To do', 'Doing', 'Done'] })
})

test('board: add a task, assign it with a due date, filter to my tasks', async ({ page }) => {
  const state = await tasksApi(page)
  await page.goto('/portal/tasks/1')
  await expect(column(page, 'To do').getByText('Order desks')).toBeVisible()
  await expect(column(page, 'To do').getByText('Overdue')).toBeVisible()

  await column(page, 'Doing').getByRole('button', { name: 'Add task' }).click()
  await page.getByLabel('Task title').fill('Buy chairs')
  await page.keyboard.press('Enter')
  await expect(column(page, 'Doing').getByText('Buy chairs')).toBeVisible()

  await column(page, 'Doing').getByText('Buy chairs').click()
  const dialog = page.getByRole('dialog')
  await dialog.getByLabel('Assigned to').selectOption('ann')
  await dialog.getByLabel('Due date').fill('2030-05-01')
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect(dialog).toBeHidden()
  expect(state.sent.at(-1)!.body).toMatchObject({ title: 'Buy chairs', assignee: 'ann', due: '2030-05-01', rev: 1 })

  await page.getByLabel('Only my tasks').check()
  await expect(page.getByText('Order desks')).toBeHidden()
  await expect(page.getByText('Buy chairs')).toBeVisible()
})

test('card: move to another column, archive, restore and delete for good', async ({ page }) => {
  const state = await tasksApi(page)
  page.on('dialog', d => d.accept())
  await page.goto('/portal/tasks/1')

  await page.getByText('Order desks').click()
  await page.getByRole('dialog').getByLabel('Move to').selectOption('12')
  await page.getByRole('dialog').getByRole('button', { name: 'Save' }).click()
  await expect(column(page, 'Done').getByText('Order desks')).toBeVisible()

  await page.getByText('Order desks').click()
  await page.getByRole('dialog').getByRole('button', { name: 'Archive', exact: true }).click()
  await expect(page.getByText('Order desks')).toBeHidden()
  await page.getByRole('button', { name: 'Archived' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Restore' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Close' }).click()
  await expect(column(page, 'Done').getByText('Order desks')).toBeVisible()

  await page.getByText('Order desks').click()
  await page.getByRole('dialog').getByRole('button', { name: 'Archive', exact: true }).click()
  await page.getByRole('button', { name: 'Archived' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Delete for good' }).click()
  await expect(page.getByRole('dialog').getByText('Nothing is archived.')).toBeVisible()
  expect(state.sent.some(s => s.method === 'DELETE' && s.path === '/portal/tasks/cards/1')).toBe(true)
})

test('board admin: columns and members', async ({ page }) => {
  const state = await tasksApi(page)
  page.on('dialog', d => d.accept())
  await page.goto('/portal/tasks/1')
  await page.getByRole('button', { name: '+ Add column' }).click()
  await page.getByLabel('Column name').fill('Later')
  await page.keyboard.press('Enter')

  await page.getByRole('button', { name: 'Options for Doing' }).click()
  await page.getByRole('button', { name: 'Move earlier' }).click()
  await expect(page.locator('section.column h2').first()).toHaveText('Doing')

  await page.getByRole('button', { name: 'Options for To do' }).click()
  await page.getByRole('button', { name: 'Remove column' }).click()
  await page.getByLabel('Move its cards to').selectOption('12')
  await page.getByRole('dialog').getByRole('button', { name: 'Remove column' }).click()

  await page.getByRole('button', { name: 'Members (2)' }).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByLabel('Add a person').selectOption('cat')
  await dialog.getByRole('button', { name: 'Add', exact: true }).click()
  await dialog.getByRole('button', { name: 'Remove ben' }).click()
  const paths = state.sent.map(s => `${s.method} ${s.path}`)
  expect(paths).toContain('POST /portal/tasks/boards/1/columns')
  expect(paths).toContain('PUT /portal/tasks/boards/1/members/cat')
  expect(paths).toContain('DELETE /portal/tasks/boards/1/members/ben')
  expect(state.sent.find(s => s.method === 'DELETE' && s.path.includes('/columns/10'))).toBeTruthy()
})

test('a member gets no column, member or delete controls', async ({ page }) => {
  const state = await tasksApi(page, { admin: false })
  await page.goto('/portal/tasks/1')
  await expect(page.getByText('Order desks')).toBeVisible()
  await expect(page.getByRole('button', { name: '+ Add column' })).toHaveCount(0)
  await expect(page.getByRole('button', { name: 'Options for To do' })).toHaveCount(0)
  await page.getByRole('button', { name: 'Members (2)' }).click()
  await expect(page.getByRole('dialog').getByLabel('Add a person')).toHaveCount(0)
  await expect(page.getByRole('dialog').getByRole('button', { name: 'Delete board' })).toHaveCount(0)
  await page.getByRole('dialog').getByRole('button', { name: 'Close' }).click()
  state.archived.push({ id: 9, title: 'Old', description: '', assignee: null, due: null, rev: 1, column: 'Done', columnId: 12 })
  await page.getByRole('button', { name: 'Archived' }).click()
  await expect(page.getByRole('dialog').getByRole('button', { name: 'Restore' })).toBeVisible()
  await expect(page.getByRole('dialog').getByRole('button', { name: 'Delete for good' })).toHaveCount(0)
})

test('a save over someone else’s change shows their version', async ({ page }) => {
  const state = await tasksApi(page)
  await page.goto('/portal/tasks/1')
  await page.getByText('Order desks').click()
  const dialog = page.getByRole('dialog')
  await expect(dialog.getByLabel('Task title')).toHaveValue('Order desks')
  Object.assign(state.columns[0].cards[0], { title: 'Order six desks', rev: 2 })
  await dialog.getByLabel('Task title').fill('Order two desks')
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect(dialog.getByRole('alert')).toContainText('Someone else changed this task')
  await expect(dialog.getByLabel('Task title')).toHaveValue('Order six desks')
})

test('removed from the board: back to the list, with a message', async ({ page }) => {
  const state = await tasksApi(page)
  await page.goto('/portal/tasks/1')
  await expect(page.getByText('Order desks')).toBeVisible()
  state.gone = true
  await expect(page).toHaveURL(/\/portal\/tasks$/, { timeout: 12000 })
  await expect(page.getByRole('alert')).toContainText('no longer available')
})

test('another person’s change appears without reloading', async ({ page }) => {
  const state = await tasksApi(page)
  await page.goto('/portal/tasks/1')
  await expect(page.getByText('Order desks')).toBeVisible()
  state.columns[2].cards.push({ id: 50, title: 'Paint the wall', description: '', assignee: null, due: null, rev: 1 })
  state.version++
  await expect(column(page, 'Done').getByText('Paint the wall')).toBeVisible({ timeout: 12000 })
})

const names = (page: Page, col: string) => column(page, col).locator('.cards .name')
const card = (page: Page, title: string) => page.locator('.cards li').filter({ hasText: title })

// Drag with the mouse, ending just inside the top of the target (or the bottom).
async function drag(page: Page, from: ReturnType<Page['locator']>, to: ReturnType<Page['locator']>, edge: 'top' | 'bottom' | 'start' | 'end' = 'top') {
  await page.waitForTimeout(200) // let the last drop settle
  const a = (await from.boundingBox())!
  const b = (await to.boundingBox())!
  await page.mouse.move(a.x + a.width / 2, a.y + a.height / 2)
  await page.mouse.down()
  await page.mouse.move(a.x + a.width / 2 + 8, a.y + a.height / 2 + 8, { steps: 3 })
  const x = edge === 'start' ? b.x + 8 : edge === 'end' ? b.x + b.width - 8 : b.x + b.width / 2
  const y = edge === 'top' ? b.y + 4 : edge === 'bottom' ? b.y + b.height - 4 : b.y + b.height / 2
  await page.mouse.move(x, y, { steps: 12 })
  await page.mouse.move(x, y + 1)
  await page.mouse.up()
}

test('drag: within a column and into another, kept after a reload', async ({ page }) => {
  const state = await tasksApi(page)
  await page.goto('/portal/tasks/1')
  await drag(page, card(page, 'Call the internet company'), card(page, 'Order desks'))
  await expect(names(page, 'To do')).toHaveText(['Call the internet company', 'Order desks'])
  expect(state.sent.at(-1)).toMatchObject({ path: '/portal/tasks/cards/2/move', body: { column_id: 10, before: 1 } })
  await expect(page.getByRole('dialog')).toHaveCount(0)

  await drag(page, card(page, 'Order desks'), card(page, 'Sign lease'))
  await expect(names(page, 'Doing')).toHaveText(['Order desks', 'Sign lease'])
  expect(state.sent.at(-1)).toMatchObject({ body: { column_id: 11, before: 3 } })

  await drag(page, card(page, 'Sign lease'), column(page, 'Done').locator('.cards'))
  await expect(names(page, 'Done')).toHaveText(['Sign lease'])
  expect(state.sent.at(-1)).toMatchObject({ body: { column_id: 12, before: null } })

  await page.reload()
  await expect(names(page, 'To do')).toHaveText(['Call the internet company'])
  await expect(names(page, 'Doing')).toHaveText(['Order desks'])
  await expect(names(page, 'Done')).toHaveText(['Sign lease'])
})

test('drag: an admin reorders columns, a member cannot', async ({ page }) => {
  const state = await tasksApi(page)
  await page.goto('/portal/tasks/1')
  await drag(page, column(page, 'Done').locator('h2'), column(page, 'To do'), 'start')
  await expect(page.locator('section.column h2')).toHaveText(['Done', 'To do', 'Doing'])
  expect(state.sent.at(-1)).toMatchObject({ path: '/portal/tasks/boards/1/columns/12/move', body: { before: 10 } })
  await page.reload()
  await expect(page.locator('section.column h2')).toHaveText(['Done', 'To do', 'Doing'])

  await page.context().unrouteAll()
  const other = await tasksApi(page, { admin: false })
  await page.reload()
  await drag(page, column(page, 'Done').locator('h2'), column(page, 'To do'), 'start')
  await expect(page.locator('section.column h2')).toHaveText(['To do', 'Doing', 'Done'])
  expect(other.sent).toHaveLength(0)
})

test('drag: right to left', async ({ page }) => {
  const state = await tasksApi(page, { language: 'fa' })
  await page.goto('/portal/tasks/1')
  await expect(page.locator('html')).toHaveAttribute('dir', 'rtl')
  await drag(page, card(page, 'Order desks'), card(page, 'Sign lease'))
  await expect(names(page, 'Doing')).toHaveText(['Order desks', 'Sign lease'])
  expect(state.sent.at(-1)).toMatchObject({ body: { column_id: 11, before: 3 } })
  await drag(page, column(page, 'Done').locator('h2'), column(page, 'To do'), 'end')
  await expect(page.locator('section.column h2')).toHaveText(['Done', 'To do', 'Doing'])
  // And back again, the other way.
  await drag(page, column(page, 'Done').locator('h2'), column(page, 'Doing'), 'start')
  await expect(page.locator('section.column h2')).toHaveText(['To do', 'Doing', 'Done'])
})

test.describe('on a phone', () => {
  test.use({ hasTouch: true, isMobile: true, viewport: { width: 390, height: 760 } })
  test('press and hold drags a card; a swipe does not', async ({ page }) => {
    const state = await tasksApi(page)
    await page.goto('/portal/tasks/1')
    const cdp = await page.context().newCDPSession(page)
    const touch = (type: string, x: number, y: number) =>
      cdp.send('Input.dispatchTouchEvent', { type: type as 'touchStart', touchPoints: type === 'touchEnd' ? [] : [{ x, y }] })
    async function swipe(hold: number) {
      const a = (await card(page, 'Call the internet company').boundingBox())!
      const b = (await card(page, 'Order desks').boundingBox())!
      const x = a.x + a.width / 2
      await touch('touchStart', x, a.y + a.height / 2)
      await page.waitForTimeout(hold)
      for (let i = 1; i <= 8; i++) await touch('touchMove', x, a.y + a.height / 2 + ((b.y + 4 - a.y - a.height / 2) * i) / 8)
      await touch('touchEnd', 0, 0)
    }
    await expect(card(page, 'Order desks')).toBeVisible()
    await swipe(0)
    await page.waitForTimeout(300)
    expect(state.sent).toHaveLength(0)
    await swipe(400)
    await expect(names(page, 'To do')).toHaveText(['Call the internet company', 'Order desks'])
    expect(state.sent.at(-1)).toMatchObject({ body: { column_id: 10, before: 1 } })
  })
})

test('platform admin: see who runs each board, appoint an admin, delete a board', async ({ page }) => {
  let boards = [{ id: 1, name: 'Office move', admins: ['ann'], members: 2, cards: 3 }, { id: 2, name: 'Abandoned', admins: [] as string[], members: 0, cards: 7 }]
  const sent: string[] = []
  await page.context().route('**/api/**', async route => {
    const req = route.request()
    const path = new URL(req.url()).pathname.slice(4)
    if (req.method() !== 'GET') sent.push(`${req.method()} ${path}`)
    const reply = (json: unknown) => route.fulfill({ status: 200, json })
    if (path === '/theme') return reply({ theme: 'slate' })
    if (path === '/auth/me') return reply({ email: 'admin@example.test' })
    if (path === '/tasks/boards') return reply(boards)
    if (path === '/tasks/people') return reply(['ann', 'ben'])
    if (path === '/tasks/boards/2/admins/ben') { boards[1] = { ...boards[1], admins: ['ben'], members: 1 }; return route.fulfill({ status: 204 }) }
    if (path === '/tasks/boards/1' && req.method() === 'DELETE') { boards = boards.slice(1); return route.fulfill({ status: 204 }) }
    return reply({})
  })
  page.on('dialog', d => d.accept())
  await page.goto('/tasks-admin')
  const row = (name: string) => page.locator('tbody tr').filter({ hasText: name })
  await expect(row('Office move')).toContainText('ann')
  await row('Abandoned').getByLabel('Add a person').selectOption('ben')
  await row('Abandoned').getByRole('button', { name: 'Make admin' }).click()
  await expect(row('Abandoned').locator('td').nth(1)).toHaveText('ben')
  await row('Office move').getByRole('button', { name: 'Delete board' }).click()
  await expect(row('Office move')).toHaveCount(0)
  expect(sent).toEqual(['PUT /tasks/boards/2/admins/ben', 'DELETE /tasks/boards/1'])
})

test('leaving a board stops it asking, even with a change still in flight', async ({ page }) => {
  await tasksApi(page)
  await page.goto('/portal/tasks/1')
  await page.route('**/api/portal/tasks/boards/1/columns/*/move', async r => {
    await new Promise(ok => setTimeout(ok, 1500))
    await r.fulfill({ status: 204 })
  })
  await page.getByRole('button', { name: 'Options for Doing' }).click()
  await page.getByRole('button', { name: 'Move earlier' }).click()
  await page.getByRole('link', { name: 'All boards' }).click()
  await expect(page.getByRole('link', { name: 'Office move' })).toBeVisible()
  await page.waitForTimeout(2000)
  let asked = 0
  page.on('request', r => { if (r.url().includes('/portal/tasks/boards/')) asked++ })
  await page.waitForTimeout(6000)
  expect(asked).toBe(0)
})

test('a refused role change leaves the box as the server has it', async ({ page }) => {
  await tasksApi(page)
  await page.goto('/portal/tasks/1')
  await page.route('**/api/portal/tasks/boards/1/members/*', r => r.fulfill({ status: 409, json: { detail: 'A board needs at least one admin.' } }))
  await page.getByRole('button', { name: 'Members (2)' }).click()
  const box = page.getByRole('dialog').getByRole('checkbox').first()
  await box.click()
  await expect(page.getByRole('dialog').getByRole('alert')).toContainText('at least one admin')
  await expect(box).toBeChecked()
})

test('a conflict keeps what was typed', async ({ page }) => {
  const state = await tasksApi(page)
  await page.goto('/portal/tasks/1')
  await page.getByText('Order desks').click()
  const dialog = page.getByRole('dialog')
  await expect(dialog.getByLabel('Task title')).toHaveValue('Order desks')
  Object.assign(state.columns[0].cards[0], { due: '2031-02-02', title: 'Order six desks', rev: 2 })
  await dialog.getByLabel('Description').fill('a long explanation')
  await dialog.getByLabel('Task title').fill('Order two desks')
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect(dialog.getByRole('alert')).toContainText('Someone else changed this task')
  // Only they changed the date; only we changed the description; both changed the title.
  await expect(dialog.getByLabel('Due date')).toHaveValue('2031-02-02')
  await expect(dialog.getByLabel('Description')).toHaveValue('a long explanation')
  await expect(dialog.getByLabel('Task title')).toHaveValue('Order six desks')
  await expect(dialog.getByText('Order two desks')).toBeVisible()
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect(dialog).toBeHidden()
  expect(state.columns[0].cards[0]).toMatchObject({ title: 'Order six desks', description: 'a long explanation', due: '2031-02-02' })
})

test('a failed "Move to" is sent again on the next save', async ({ page }) => {
  const state = await tasksApi(page)
  await page.goto('/portal/tasks/1')
  let tries = 0
  await page.route('**/api/portal/tasks/cards/1/move', r => (tries++ ? r.fallback() : r.fulfill({ status: 500, json: { detail: 'Something went wrong.' } })))
  await page.getByText('Order desks').click()
  const dialog = page.getByRole('dialog')
  await dialog.getByLabel('Task title').fill('Order the desks')
  await dialog.getByLabel('Move to').selectOption('12')
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect(dialog.getByRole('alert')).toBeVisible()
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect(column(page, 'Done').getByText('Order the desks')).toBeVisible()
  expect(tries).toBe(2)
  expect(state.columns[2].cards).toHaveLength(1)
})

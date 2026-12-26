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

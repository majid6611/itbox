import { test, expect, type Page } from '@playwright/test'

// Synthetic data only: a small in-memory file share behind /api/portal/files*.
async function fileshare(page: Page) {
  const state = { down: false, nextId: 1 }
  const fs = new Map<string, { dir: boolean; size: number }>([['alice', { dir: true, size: 0 }]])
  const trash: { id: string; name: string; dir: boolean; size: number; from: string; deleted: string }[] = []
  const children = (dir: string) =>
    [...fs.entries()]
      .filter(([p]) => p.startsWith(dir + '/') && !p.slice(dir.length + 1).includes('/'))
      .map(([p, v]) => ({ name: p.slice(dir.length + 1), dir: v.dir, size: v.size, modified: '2026-12-16T12:00:00Z' }))
      .sort((a, b) => Number(b.dir) - Number(a.dir) || a.name.localeCompare(b.name))
  await page.context().route('**/api/**', async route => {
    const url = new URL(route.request().url())
    const path = url.pathname.slice(4)
    const method = route.request().method()
    const reply = (json: unknown, status = 200) => route.fulfill({ status, json })
    if (path === '/theme') return reply({ theme: 'slate' })
    if (path === '/portal/me') return reply({ username: 'alice', groups: ['sales'] })
    if (path === '/portal/modules') return reply({ modules: {}, fileshare_hostname: 'files.example.test' })
    if (path === '/portal/vpn') return reply({ available: false })
    if (!path.startsWith('/portal/files')) return reply({ detail: 'unexpected ' + path }, 500)
    if (state.down) return reply({ detail: "The file share isn't available right now." }, 503)
    const p = url.searchParams.get('path') ?? ''
    if (path === '/portal/files' && method === 'GET') {
      if (p === '') return reply({ items: [{ name: 'alice', label: 'My files', dir: true, size: 0 }, { name: 'sales', label: 'sales', dir: true, size: 0 }, { name: 'shared', label: 'Shared', dir: true, size: 0 }] })
      return reply({ items: children(p) })
    }
    if (path === '/portal/files/search') {
      const q = (url.searchParams.get('q') ?? '').toLowerCase()
      return reply({ results: [...fs.entries()].filter(([k]) => k.split('/').pop()!.toLowerCase().includes(q)).map(([k, v]) => ({ name: k, dir: v.dir, size: v.size })), partial: false })
    }
    if (path === '/portal/files/upload' && method === 'PUT') {
      const name = url.searchParams.get('name')!
      fs.set(`${p}/${name}`, { dir: false, size: route.request().postDataBuffer()?.length ?? 0 })
      return reply({ name })
    }
    const body = method === 'POST' ? route.request().postDataJSON() : {}
    if (path === '/portal/files/folder') { fs.set(`${body.path}/${body.name}`, { dir: true, size: 0 }); return reply({ success: true }) }
    if (path === '/portal/files/rename') {
      const to = body.path.split('/').slice(0, -1).concat(body.name).join('/')
      fs.set(to, fs.get(body.path)!); fs.delete(body.path); return reply({ success: true })
    }
    if (path === '/portal/files/delete') {
      const v = fs.get(body.path)!; fs.delete(body.path)
      trash.push({ id: `1797422400-${String(state.nextId++).padStart(4, '0')}`, name: body.path.split('/').pop(), dir: v.dir, size: v.size, from: body.path.split('/').slice(0, -1).join('/'), deleted: '2026-12-16T12:00:00Z' })
      return reply({ success: true })
    }
    if (path === '/portal/files/trash') return reply({ items: trash })
    if (path === '/portal/files/trash/restore') {
      const i = trash.findIndex(t => t.id === body.id); const [t] = trash.splice(i, 1)
      fs.set(`${t.from}/${t.name}`, { dir: t.dir, size: t.size }); return reply({ path: `${t.from}/${t.name}` })
    }
    return reply({ detail: 'unexpected ' + path }, 500)
  })
  return state
}

test('browse, upload, search, folder, rename, delete to Trash, restore', async ({ page }) => {
  await fileshare(page)
  await page.goto('/portal/files')
  await expect(page.getByRole('tab', { name: 'My files' })).toBeVisible()
  await expect(page.getByRole('link', { name: 'sales' })).toBeVisible()
  await expect(page.getByRole('link', { name: 'Shared' })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Upload files' })).toHaveCount(0) // nothing can be put at the top level

  await page.getByRole('link', { name: 'My files', exact: true }).first().click()
  await expect(page.getByText('Nothing here yet — drag files or folders in, or press Upload files.')).toBeVisible()

  await page.getByLabel('Choose files to upload').setInputFiles({ name: 'Budget 2026.txt', mimeType: 'text/plain', buffer: Buffer.from('hello') })
  await expect(page.getByRole('link', { name: 'Budget 2026.txt' })).toBeVisible()

  await page.getByRole('button', { name: 'New folder' }).click()
  await page.getByLabel('Folder name').fill('Plans')
  await page.getByRole('button', { name: 'Create' }).click()
  await expect(page.getByRole('link', { name: 'Plans' })).toBeVisible()

  await page.getByLabel('Search by file name').fill('budg')
  await expect(page.getByText('Results for “budg”')).toBeVisible()
  await expect(page.getByRole('link', { name: 'Budget 2026.txt' })).toBeVisible()
  await expect(page.getByRole('link', { name: 'Plans' })).toHaveCount(0)
  await page.getByRole('button', { name: 'Clear search' }).click()

  await page.locator('li', { hasText: 'Budget 2026.txt' }).getByRole('button', { name: 'Rename' }).click()
  await page.getByLabel('New name').fill('Budget final.txt')
  await page.getByRole('button', { name: 'Save' }).click()
  await expect(page.getByRole('link', { name: 'Budget final.txt' })).toBeVisible()

  await page.locator('li', { hasText: 'Budget final.txt' }).getByRole('button', { name: 'Delete' }).click()
  await expect(page.getByText('moved to Trash')).toBeVisible()
  await expect(page.getByRole('link', { name: 'Budget final.txt' })).toHaveCount(0)

  await page.getByRole('button', { name: 'Trash', exact: true }).click()
  await expect(page.getByText('Deleted files stay here for 30 days')).toBeVisible()
  await expect(page.getByText('Budget final.txt')).toBeVisible()
  await page.getByRole('button', { name: 'Restore' }).click()
  await expect(page.getByText('Trash is empty.')).toBeVisible()
  await page.getByRole('button', { name: '← Back to my files' }).click()
  await expect(page.getByRole('link', { name: 'Budget final.txt' })).toBeVisible()
})

test('an unreachable file share says so in plain words and can be retried', async ({ page }) => {
  const state = await fileshare(page)
  state.down = true
  await page.goto('/portal/files')
  await expect(page.getByRole('alert')).toContainText("The file share isn't available right now.")
  state.down = false
  await page.getByRole('button', { name: 'Try again' }).click()
  await expect(page.getByRole('link', { name: 'Shared' })).toBeVisible()
})

test('the drive guide is one tab away', async ({ page }) => {
  await fileshare(page)
  await page.goto('/portal/files')
  await page.getByRole('tab', { name: 'Connect as a drive' }).click()
  await expect(page.getByText('Address to type')).toBeVisible()
})

// Drops files the way a browser does: dragenter, dragover, drop, all carrying real File objects.
async function dropFiles(page: Page, names: string[]) {
  await page.evaluate(names => {
    const dt = new DataTransfer()
    for (const n of names) dt.items.add(new File(['hello ' + n], n, { type: 'text/plain' }))
    const el = document.querySelector('.browser')!
    for (const type of ['dragenter', 'dragover', 'drop']) el.dispatchEvent(new DragEvent(type, { dataTransfer: dt, bubbles: true, cancelable: true }))
  }, names)
}

test('several files dropped at once all upload, and the outline shows while dragging', async ({ page }) => {
  await fileshare(page)
  await page.goto('/portal/files')
  await page.getByRole('link', { name: 'My files', exact: true }).first().click()
  await expect(page.getByText('Nothing here yet')).toBeVisible()
  await page.evaluate(() => {
    const dt = new DataTransfer(); dt.items.add(new File(['x'], 'a.txt'))
    document.querySelector('.browser')!.dispatchEvent(new DragEvent('dragenter', { dataTransfer: dt, bubbles: true, cancelable: true }))
  })
  await expect(page.getByText('Drop files or folders to upload them here')).toBeVisible()
  await dropFiles(page, ['one.txt', 'two.txt', 'three.txt'])
  for (const n of ['one.txt', 'two.txt', 'three.txt']) await expect(page.getByRole('link', { name: n })).toBeVisible()
  await expect(page.getByText('Drop files or folders')).toHaveCount(0)
})

test('dropping at the top level explains where to drop instead of doing nothing', async ({ page }) => {
  await fileshare(page)
  await page.goto('/portal/files')
  await expect(page.getByRole('link', { name: 'sales' })).toBeVisible()
  await dropFiles(page, ['lost.txt'])
  await expect(page.getByText('Open My files or a team folder first, then drop your files there.')).toBeVisible()
  await expect(page.getByRole('link', { name: 'lost.txt' })).toHaveCount(0)
})

test('choosing several files in the picker uploads them all', async ({ page }) => {
  await fileshare(page)
  await page.goto('/portal/files')
  await page.getByRole('link', { name: 'My files', exact: true }).first().click()
  await page.getByLabel('Choose files to upload').setInputFiles([
    { name: 'p1.txt', mimeType: 'text/plain', buffer: Buffer.from('1') },
    { name: 'p2.txt', mimeType: 'text/plain', buffer: Buffer.from('2') },
  ])
  await expect(page.getByRole('link', { name: 'p1.txt' })).toBeVisible()
  await expect(page.getByRole('link', { name: 'p2.txt' })).toBeVisible()
})

test('an old Office file is converted to a new copy and opened', async ({ page }) => {
  await fileshare(page)
  await page.route('**/api/portal/files?path=alice', route => route.fulfill({ json: { items: [{ name: 'Letter.doc', dir: false, size: 10, modified: '2026-12-16T12:00:00Z' }] } }))
  await page.route('**/api/portal/modules', route => route.fulfill({ json: { modules: { office: true }, fileshare_hostname: 'files.example.test' } }))
  const asked: unknown[] = []
  await page.route('**/api/portal/office/convert', route => {
    asked.push(route.request().postDataJSON())
    return route.fulfill({ json: { path: 'alice/Letter.docx' } })
  })
  await page.route('**/api/portal/office/config*', route => route.fulfill({ status: 503, json: { detail: 'not here' } }))
  await page.goto('/portal/files')
  await page.getByRole('link', { name: 'My files', exact: true }).first().click()

  page.once('dialog', d => d.dismiss()) // saying no does nothing
  await page.getByRole('link', { name: 'Letter.doc' }).click()
  expect(asked).toEqual([])

  page.once('dialog', d => d.accept())
  await page.getByRole('link', { name: 'Letter.doc' }).click()
  await expect(page).toHaveURL(/\/portal\/office\?path=alice(\/|%2F)Letter\.docx/)
  expect(asked).toEqual([{ path: 'alice/Letter.doc' }])
})

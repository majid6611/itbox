import { test, expect, type Page } from '@playwright/test'

// Synthetic data only. `wikiDown` makes one module fail to prove the rest still show.
async function company(page: Page, opts: { wikiDown?: boolean; modules?: Record<string, boolean> } = {}) {
  const now = new Date()
  const at = (h: number) => new Date(now.getFullYear(), now.getMonth(), now.getDate(), h).toISOString()
  await page.addInitScript(() => { (window as any).WebSocket = class { close() {} send() {} addEventListener() {} } })
  await page.context().route('**/api/**', async route => {
    const url = new URL(route.request().url())
    const path = url.pathname.slice(4)
    const reply = (json: unknown, status = 200) => route.fulfill({ status, json })
    if (path === '/theme') return reply({ theme: 'slate' })
    if (path === '/portal/me') return reply({ username: 'alice', groups: ['sales'] })
    if (path === '/portal/modules') return reply({ modules: opts.modules ?? { wiki: true, chat: true }, calendar_available: true, fileshare_hostname: 'files.example.test' })
    if (path === '/portal/vpn') return reply({ available: false })
    if (path === '/portal/chat/unread') return reply({ counts: { 'dm:bob': 2, 'group:sales': 5, 'dm:eve': 0 } })
    if (path === '/portal/chat/groups') return reply({ groups: [] })
    if (path === '/portal/chat/muted') return reply({ keys: [] })
    if (path === '/portal/calendar/settings') return reply({ start_time: '07:00', end_time: '20:00', slot_duration_minutes: 30, default_view: 'month', member_colors: {} })
    if (path === '/portal/directory/users') return reply({ users: [] })
    if (path === '/portal/calendar/events') return reply({ available: true, events: [
      { uid: 'b', calendar: 'company', title: 'Lunch', description: '', start: at(12), end: at(13), all_day: false },
      { uid: 'a', calendar: 'company', title: 'Standup', description: '', start: at(9), end: at(10), all_day: false },
    ] })
    if (path === '/portal/wiki/recent') return opts.wikiDown ? reply({ detail: 'down' }, 503) : reply({ pages: [{ id: 1, path: '/guides/onboarding', title: 'Onboarding', author: 'carol', updated_at: '2026-12-15T10:00:00Z' }] })
    if (path === '/portal/files/recent') return reply({ files: [{ name: 'alice/docs/Budget.xlsx', dir: false, size: 3, modified: '2026-12-16T09:00:00Z' }] })
    return reply({ detail: 'unexpected ' + path }, 500)
  })
}

test('home shows what needs you and what is new', async ({ page }) => {
  await company(page)
  await page.goto('/portal')
  await expect(page.getByRole('heading', { name: 'Needs you' })).toBeVisible()
  const unread = page.locator('.panel', { hasText: 'Unread chats' })
  await expect(unread.locator('li').first()).toContainText('sales')
  await expect(unread.locator('li').first()).toContainText('5')
  await expect(unread).not.toContainText('eve')
  const today = page.locator('.panel', { hasText: 'Today' })
  await expect(today.locator('li').first()).toContainText('Standup')
  await expect(page.getByRole('link', { name: /Onboarding/ })).toBeVisible()
  await expect(page.getByText('Budget.xlsx')).toBeVisible()
  // The side menu lists everything, so tiles appear only on an otherwise empty page.
  await expect(page.getByRole('heading', { name: 'Shortcuts' })).toHaveCount(0)
})

test('one module being down does not hide the others', async ({ page }) => {
  await company(page, { wikiDown: true })
  await page.goto('/portal')
  await expect(page.locator('.panel', { hasText: 'Latest wiki pages' })).toContainText('Couldn’t load')
  await expect(page.getByText('Budget.xlsx')).toBeVisible()
  await expect(page.locator('.panel', { hasText: 'Today' }).locator('li')).toHaveCount(2)
})

test('a module that is not installed gets no section', async ({ page }) => {
  await company(page, { modules: {} })
  await page.goto('/portal')
  await expect(page.getByText('Unread chats')).toHaveCount(0)
  await expect(page.getByText('Latest wiki pages')).toHaveCount(0)
  await expect(page.getByText('Recently changed files')).toBeVisible()
})

test('clicking a today event opens the calendar day view', async ({ page }) => {
  await company(page)
  await page.goto('/portal')
  await page.locator('.panel', { hasText: 'Today' }).getByRole('link', { name: /Standup/ }).click()
  await expect(page).toHaveURL(/\/portal\/calendar\?view=day/)
  await expect(page.locator('.fc-timeGridDay-view')).toBeVisible()
})

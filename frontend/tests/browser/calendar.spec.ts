import { test, expect } from '@playwright/test'

// Synthetic data only.
test('the calendar uses the whole window', async ({ page }) => {
  await page.setViewportSize({ width: 1600, height: 900 })
  await page.addInitScript(() => { (window as any).WebSocket = class { close() {} send() {} addEventListener() {} } })
  await page.context().route('**/api/**', async route => {
    const path = new URL(route.request().url()).pathname.slice(4)
    const reply = (json: unknown) => route.fulfill({ status: 200, json })
    if (path === '/theme') return reply({ theme: 'slate' })
    if (path === '/portal/me') return reply({ username: 'alice', groups: ['sales'] })
    if (path === '/portal/modules') return reply({ modules: {}, calendar_available: true, fileshare_hostname: '' })
    if (path === '/portal/chat/unread') return reply({ counts: {} })
    if (path === '/portal/calendar/settings') return reply({ start_time: '07:00', end_time: '20:00', slot_duration_minutes: 30, default_view: 'month', member_colors: {} })
    if (path === '/portal/directory/users') return reply({ users: [] })
    if (path === '/portal/calendar/events') return reply({ available: true, events: [] })
    return reply({})
  })
  await page.goto('/portal/calendar')
  const card = page.locator('.calendar-card')
  await expect(card).toBeVisible()
  const size = (await card.boundingBox())!
  expect(size.width).toBeGreaterThan(1250) // everything but the side menu and padding
  expect(size.height).toBeGreaterThan(550)
})

test('search jumps to the date, and a date changed on its own is read-only', async ({ page }) => {
  await page.addInitScript(() => { (window as any).WebSocket = class { close() {} send() {} addEventListener() {} } })
  const moved = { uid: 's1', calendar: 'company', title: 'Standup moved', description: '', start: '2031-03-12T16:00:00Z', end: '2031-03-12T16:30:00Z', all_day: false, changed_date: true }
  let asked = ''
  await page.context().route('**/api/**', async route => {
    const url = new URL(route.request().url())
    const path = url.pathname.slice(4)
    const reply = (json: unknown) => route.fulfill({ status: 200, json })
    if (path === '/theme') return reply({ theme: 'slate' })
    if (path === '/portal/me') return reply({ username: 'alice', groups: ['sales'] })
    if (path === '/portal/modules') return reply({ modules: {}, calendar_available: true, fileshare_hostname: '' })
    if (path === '/portal/chat/unread') return reply({ counts: {} })
    if (path === '/portal/calendar/settings') return reply({ start_time: '07:00', end_time: '20:00', slot_duration_minutes: 30, default_view: 'week', member_colors: {} })
    if (path === '/portal/directory/users') return reply({ users: [] })
    if (path === '/portal/calendar/search') { asked = url.searchParams.get('q') ?? ''; return reply({ available: true, events: asked === 'zzz' ? [] : [moved] }) }
    if (path === '/portal/calendar/events') return reply({ available: true, events: url.searchParams.get('start')!.startsWith('2031-0') ? [moved] : [] })
    return reply({})
  })
  await page.goto('/portal/calendar')
  const box = page.getByRole('searchbox', { name: 'Search events' })
  await box.fill('zzz')
  await expect(page.getByText('No events found.')).toBeVisible()
  await box.fill('stand')
  await page.getByRole('button', { name: /Standup moved/ }).click()
  expect(asked).toBe('stand')
  await expect(page.locator('.fc-toolbar-title')).toHaveText('March 2031')
  await page.locator('.fc-event', { hasText: 'Standup moved' }).click()
  await expect(page.getByText('This date was changed on its own')).toBeVisible()
  await expect(page.getByLabel('Title')).toBeDisabled()
  await expect(page.getByRole('button', { name: 'Delete' })).toHaveCount(0)
  await expect(page.getByRole('button', { name: 'Save' })).toHaveCount(0)
  if (process.env.SHOT) {
    await page.getByRole('button', { name: 'Close' }).click()
    await box.fill('stand')
    await page.getByRole('button', { name: /Standup moved/ }).first().waitFor()
    await page.screenshot({ path: process.env.SHOT })
  }
})

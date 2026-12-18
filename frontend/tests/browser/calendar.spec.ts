import { test, expect } from '@playwright/test'

// Synthetic data only.
test('wide view makes the calendar use the whole window, and is remembered', async ({ page }) => {
  await page.setViewportSize({ width: 1600, height: 900 })
  await page.addInitScript(() => { (window as any).WebSocket = class { close() {} send() {} addEventListener() {} } })
  await page.context().route('**/api/**', async route => {
    const path = new URL(route.request().url()).pathname.slice(4)
    const reply = (json: unknown) => route.fulfill({ status: 200, json })
    if (path === '/theme') return reply({ theme: 'slate' })
    if (path === '/portal/me') return reply({ username: 'alice', group: 'sales' })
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
  const normal = (await card.boundingBox())!
  expect(normal.width).toBeLessThan(1200) // limited by the page's max width

  await page.getByRole('button', { name: /Wide view/ }).click()
  await expect(page.getByRole('button', { name: /Normal width/ })).toBeVisible()
  await expect.poll(async () => (await card.boundingBox())!.width).toBeGreaterThan(1400)
  expect((await card.boundingBox())!.height).toBeGreaterThan(normal.height)

  await page.reload()
  await expect(page.getByRole('button', { name: /Normal width/ })).toBeVisible()
  await expect.poll(async () => (await card.boundingBox())!.width).toBeGreaterThan(1400)

  await page.getByRole('button', { name: /Normal width/ }).click()
  await expect.poll(async () => (await card.boundingBox())!.width).toBeLessThan(1200)
})

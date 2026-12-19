import { test, expect } from '@playwright/test'

// Synthetic data only.
test('network devices: a new device is flagged, approved with a name, and a dead scanner is reported', async ({ page }) => {
  const now = Date.now()
  const iso = (minsAgo: number) => new Date(now - minsAgo * 60000).toISOString()
  let devices: any[] = [
    { id: 1, mac: '00:11:22:33:44:55', ip: '192.168.1.1', vendor: 'TP-Link', name: 'Office router', approved: true, online: true, private_mac: false, first_seen: iso(9000), last_seen: iso(0) },
    { id: 2, mac: 'aa:bb:cc:dd:ee:01', ip: '192.168.1.77', vendor: '', name: '', approved: false, online: true, private_mac: true, first_seen: iso(30), last_seen: iso(0) },
    { id: 3, mac: '00:aa:00:aa:00:aa', ip: '192.168.1.30', vendor: 'HP', name: 'Printer', approved: true, online: false, private_mac: false, first_seen: iso(9000), last_seen: iso(300) },
  ]
  let scannerOK = true
  const sent: any[] = []
  await page.context().route('**/api/**', async route => {
    const req = route.request()
    const path = new URL(req.url()).pathname.slice(4)
    const reply = (json: unknown) => route.fulfill({ status: 200, json })
    if (path === '/theme') return reply({ theme: 'slate' })
    if (path === '/auth/me') return reply({ email: 'admin@example.test' })
    if (path === '/modules') return reply({ catalog: [], statuses: [{ module_id: 'network-devices', status: 'running' }], links: {}, updates: {}, fit: {} })
    if (path === '/devices/items' && req.method() === 'GET') return reply({ devices, scanner: { ok: scannerOK, at: iso(scannerOK ? 1 : 60), subnet: '192.168.1.0/24' } })
    if (path === '/devices/items/2' && req.method() === 'PUT') {
      const body = req.postDataJSON(); sent.push(body)
      devices = devices.map(d => d.id === 2 ? { ...d, ...body } : d)
      return reply({ success: true })
    }
    return reply({})
  })

  await page.goto('/devices')
  await expect(page.getByText('1 new')).toBeVisible()
  await expect(page.getByText('Scanning 192.168.1.0/24')).toBeVisible()
  // The unapproved device is listed first, and says what it probably is.
  const first = page.locator('tbody tr').first()
  await expect(first).toContainText('Phone or tablet (private address)')
  await expect(first.getByText('New', { exact: true })).toBeVisible()

  await first.getByRole('button', { name: 'Approve' }).click()
  await page.getByLabel('Name').fill("Visitor's phone")
  await page.locator('form').getByRole('button', { name: 'Approve' }).click()
  await expect(page.getByText("Visitor's phone")).toBeVisible()
  await expect(page.getByText('0 new')).toBeVisible()
  expect(sent[0]).toMatchObject({ name: "Visitor's phone", approved: true })

  await page.getByLabel('Search devices').fill('hp')
  await expect(page.locator('tbody tr')).toHaveCount(1)

  scannerOK = false
  await page.reload()
  await expect(page.getByText("The scanner hasn't reported for a while")).toBeVisible()
})

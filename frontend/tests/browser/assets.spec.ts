import { test, expect } from '@playwright/test'

// Synthetic data only.
test('equipment list: flags warranties, adds and removes an item', async ({ page }) => {
  let assets: any[] = [
    { id: 1, name: 'Old router', kind: 'network', assigned_to: 'Office', serial: 'R-1', purchased: '2020-01-01', warranty_ends: '2023-01-01', notes: '', warranty: 'expired' },
    { id: 2, name: 'Front desk laptop', kind: 'laptop', assigned_to: 'Alice A', serial: 'L-9', purchased: '2025-01-01', warranty_ends: '2035-01-01', notes: '', warranty: 'ok' },
    { id: 3, name: 'Printer', kind: 'printer', assigned_to: '', serial: '', purchased: '', warranty_ends: '2026-12-31', notes: '', warranty: 'soon' },
  ]
  const sent: any[] = []
  await page.context().route('**/api/**', async route => {
    const req = route.request()
    const path = new URL(req.url()).pathname.slice(4)
    const reply = (json: unknown) => route.fulfill({ status: 200, json })
    if (path === '/theme') return reply({ theme: 'slate' })
    if (path === '/auth/me') return reply({ email: 'admin@example.test' })
    if (path === '/modules') return reply({ catalog: [], statuses: [{ module_id: 'assets', status: 'running' }], links: {}, updates: {}, fit: {} })
    if (path === '/users') return reply({ available: true, users: [{ username: 'alice', name: 'Alice A', email: 'a@x.test', groups: ['sales'], disabled: false }] })
    if (path === '/assets/items' && req.method() === 'GET') return reply({ assets })
    if (path === '/assets/items' && req.method() === 'POST') {
      const body = req.postDataJSON(); sent.push(body)
      assets = [...assets, { id: 9, ...body, warranty: '' }]
      return reply({ id: 9 })
    }
    if (path === '/assets/items/9' && req.method() === 'DELETE') { assets = assets.filter(a => a.id !== 9); return reply({ success: true }) }
    return reply({})
  })
  page.on('dialog', d => d.accept())

  await page.goto('/assets')
  await expect(page.getByText('1 warranty ended')).toBeVisible()
  await expect(page.getByText('1 ending within 2 months')).toBeVisible()
  // The worst warranty is listed first.
  await expect(page.locator('tbody tr').first()).toContainText('Old router')
  await expect(page.locator('tbody tr').first().getByText('Ended', { exact: true })).toBeVisible()

  await page.getByLabel('Search equipment').fill('alice')
  await expect(page.locator('tbody tr')).toHaveCount(1)
  await page.getByLabel('Search equipment').fill('')

  await page.getByRole('button', { name: '+ Add equipment' }).click()
  await page.getByLabel('Name', { exact: true }).fill('Boss phone')
  await page.getByLabel('Type').selectOption('phone')
  await page.getByRole('button', { name: 'Save' }).click()
  await expect(page.getByText('Boss phone')).toBeVisible()
  expect(sent[0]).toMatchObject({ name: 'Boss phone', kind: 'phone' })

  await page.getByText('Boss phone').click()
  await page.getByRole('button', { name: 'Remove' }).click()
  await expect(page.getByText('Boss phone')).toHaveCount(0)
})

import { test, expect, type Page } from '@playwright/test'

// Synthetic data only.
async function platform(page: Page, company: string) {
  const state = { company, personal: '', admin: false }
  await page.context().route('**/api/**', async route => {
    const req = route.request()
    const path = new URL(req.url()).pathname.slice(4)
    const reply = (json: unknown, status = 200) => route.fulfill({ status, json })
    const me = () => ({ email: 'admin@example.test', language: state.personal })
    if (path === '/theme') return reply({ theme: 'slate', name: 'IT Platform', language: state.company })
    if (path === '/auth/me') return state.admin ? reply(me()) : reply({ detail: 'not authenticated' }, 401)
    if (path === '/auth/me/language') { state.personal = req.postDataJSON().language; return reply({ success: true }) }
    if (path === '/settings') {
      if (req.method() === 'POST') state.company = req.postDataJSON().language ?? state.company
      return reply({ base_domain: 'localhost', theme: 'slate', platform_version: '1.0', https: false, alert_webhook: '', brand_name: '', language: state.company, cert_mode: 'local', dns_providers: [] })
    }
    if (path === '/modules') return reply({ catalog: [], statuses: [], links: {}, updates: {}, fit: {} })
    return reply({ available: true, active: false, invoices: [], tickets: [] })
  })
  return state
}

test('sign-in page follows the company language, right to left for Persian', async ({ page }) => {
  await platform(page, 'fa')
  await page.goto('/login')
  await expect(page.locator('html')).toHaveAttribute('dir', 'rtl')
  await expect(page.locator('html')).toHaveAttribute('lang', 'fa')
  await expect(page.getByRole('button', { name: 'ورود' })).toBeVisible()
})

test('admin changes the company language, then picks another for themselves', async ({ page }) => {
  const state = await platform(page, 'en')
  state.admin = true
  await page.goto('/settings')
  await expect(page.locator('html')).toHaveAttribute('dir', 'ltr')
  await page.getByLabel('Company language').selectOption('fr')
  await page.getByRole('button', { name: 'Save', exact: true }).first().click()
  await expect(page.getByRole('heading', { name: 'Paramètres', exact: true })).toBeVisible()
  expect(state.company).toBe('fr')

  await page.getByRole('combobox', { name: 'Langue', exact: true }).selectOption('fa')
  await expect(page.locator('html')).toHaveAttribute('dir', 'rtl')
  expect(state.personal).toBe('fa')
  // The company default is untouched, and the choice survives a reload.
  await page.reload()
  await expect(page.locator('html')).toHaveAttribute('lang', 'fa')
  expect(state.company).toBe('fr')
})

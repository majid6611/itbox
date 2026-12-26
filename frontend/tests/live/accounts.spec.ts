import { test, expect } from '@playwright/test'

test('directory provisioning, session persistence and revocation', async ({ page, context }) => {
  const errors: string[] = []
  page.on('pageerror', e => errors.push(e.message))
  await page.goto('/users')
  async function signInAdmin() {
    await page.getByLabel('Email').fill('boss@example.test')
    await page.getByLabel('Password').fill('fixture-admin-2026')
    await page.getByRole('button', { name: 'Log in' }).click()
    await expect(page.getByRole('heading', { name: 'Overview' })).toBeVisible()
  }
  await signInAdmin()
  await page.goto('/modules')
  await expect(page.getByRole('heading', { name: 'Identity (OpenLDAP)' })).toBeVisible()
  await page.goto('/users')
  await page.getByLabel('New group name').fill('sales')
  await page.getByRole('button', { name: 'Create group' }).click()
  await page.getByLabel('Username').fill('alice')
  await page.getByLabel('Full name').fill('Alice Example')
  await page.getByLabel('Email').fill('alice@example.test')
  await page.getByRole('combobox', { name: 'Group' }).selectOption('sales')
  await page.getByPlaceholder('Leave blank to auto-generate').fill('fixture-alice-2026')
  await page.getByRole('button', { name: 'Create user' }).click()
  const alice = page.getByRole('row').filter({ hasText: 'alice@example.test' })
  await expect(alice).toContainText('active')
  await page.reload()
  await expect(alice).toContainText('Alice Example')

  const portal = await context.newPage()
  portal.on('pageerror', e => errors.push(e.message))
  await portal.goto('/portal')
  async function signInEmployee() {
    await portal.getByLabel('Username').fill('alice')
    await portal.getByLabel('Password').fill('fixture-alice-2026')
    await portal.getByRole('button', { name: 'Log in' }).click()
  }
  await signInEmployee()
  const welcome = portal.getByRole('heading', { name: 'Welcome, alice' })
  await expect(welcome).toBeVisible()
  await portal.reload()
  await expect(welcome).toBeVisible()
  expect(await (await context.request.get('/api/portal/me')).json()).toMatchObject({ username: 'alice', groups: ['sales'] })

  await page.getByRole('button', { name: 'Log out' }).click()
  await expect(page).toHaveURL(/\/login$/)
  expect((await context.request.get('/api/auth/me')).status()).toBe(401)
  await portal.reload()
  await expect(welcome).toBeVisible()
  await signInAdmin()
  await page.goto('/users')
  const secondPortal = await context.newPage()
  await secondPortal.goto('/portal')
  await expect(secondPortal.getByRole('heading', { name: 'Welcome, alice' })).toBeVisible()
  await portal.getByRole('button', { name: 'Log out' }).click()
  await expect(portal).toHaveURL(/\/portal\/login$/)
  await expect(secondPortal).toHaveURL(/\/portal\/login$/)
  expect((await context.request.get('/api/portal/me')).status()).toBe(401)
  expect((await context.request.get('/api/auth/me')).status()).toBe(200)
  await signInEmployee()
  await expect(welcome).toBeVisible()
  page.once('dialog', dialog => dialog.accept())
  await alice.getByRole('button', { name: 'Disable' }).click()
  await expect(alice).toContainText('disabled')
  expect((await context.request.get('/api/portal/me')).status()).toBe(401)
  await portal.reload()
  await expect(portal).toHaveURL(/\/portal\/login$/)
  await page.getByRole('button', { name: 'Log out' }).click()
  await expect(page).toHaveURL(/\/login$/)
  expect((await context.request.get('/api/auth/me')).status()).toBe(401)
  expect(errors).toEqual([])
})

for (const blocked of ['none', 'localStorage', 'BroadcastChannel']) {
  test(`admin logout clears other tabs and history (blocked: ${blocked})`, async ({ page, context }) => {
    if (blocked === 'BroadcastChannel') {
      await context.addInitScript(() => {
        Object.defineProperty(window, 'BroadcastChannel', { value: undefined })
      })
    } else if (blocked === 'localStorage') {
      await context.addInitScript(() => {
        Object.defineProperty(window, 'localStorage', {
          get() { throw new DOMException('Storage disabled', 'SecurityError') },
        })
      })
    }
    await page.goto('/login')
    await page.getByLabel('Email').fill('boss@example.test')
    await page.getByLabel('Password').fill('fixture-admin-2026')
    await page.getByRole('button', { name: 'Log in' }).click()
    await expect(page.getByRole('heading', { name: 'Overview' })).toBeVisible()
    await page.goto('/users')
    await expect(page.getByLabel('New group name')).toBeVisible()
    const other = await context.newPage()
    await other.goto('/modules')
    await expect(other.getByRole('heading', { name: 'Identity (OpenLDAP)' })).toBeVisible()
    await page.getByRole('button', { name: 'Log out' }).click()
    await expect(page).toHaveURL(/\/login$/)
    await expect(other).toHaveURL(/\/login$/)
    expect((await context.request.get('/api/auth/me')).status()).toBe(401)
    await page.goBack()
    await expect(page.getByLabel('Password')).toBeVisible()
    await expect(page.getByRole('heading', { name: 'Overview' })).toHaveCount(0)
  })
}

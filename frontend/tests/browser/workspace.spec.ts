import { test, expect, type Page } from '@playwright/test'

// Only synthetic accounts and in-memory data. Never forward a request to a deployment.
async function workspace(page: Page) {
  const state = {
    admin: true, employee: true, offline: false, modulesDown: false, portalDown: false, vpnDown: false,
    loginStatus: 200, logoutDown: false, installs: 0, logins: 0, installDown: false, installed: false,
  }
  const errors: string[] = []
  page.on('pageerror', e => errors.push(e.message))
  await page.context().route('**/api/**', async route => {
    const path = new URL(route.request().url()).pathname.slice(4)
    const reply = (json: unknown, status = 200) => route.fulfill({ status, json })
    const denied = () => reply({ detail: 'not authenticated' }, 401)
    const unavailable = () => reply({ detail: 'Service unavailable' }, 503)
    if (state.offline) return route.abort('connectionfailed')
    switch (path) {
      case '/theme': return reply({ theme: 'slate' })
      case '/platform/update': return reply({ current: '1.3.1', latest: '1.3.1', available: false, state: '', message: '' })
      case '/auth/me': return state.admin ? reply({ email: 'admin@example.test' }) : denied()
      case '/portal/me': return state.employee ? reply({ username: 'alice', groups: ['sales'] }) : denied()
      case '/auth/login':
      case '/portal/login':
        state.logins++
        if (state.loginStatus !== 200) return reply({ detail: 'Login request rejected' }, state.loginStatus)
        if (path === '/auth/login') {
          state.admin = true
          return reply({ email: 'admin@example.test' })
        }
        state.employee = true
        return reply({ username: 'alice' })
      case '/auth/logout':
      case '/portal/logout':
        if (state.logoutDown) return unavailable()
        if (path === '/auth/logout') state.admin = false
        else state.employee = false
        return reply({ success: true })
      case '/portal/files': return reply({ items: [] })
      case '/portal/files/recent': return reply({ files: [] })
      case '/portal/vpn': return state.vpnDown ? unavailable() : reply({ available: false })
      case '/portal/modules':
        if (state.portalDown) return unavailable()
        return reply({ modules: {}, fileshare_hostname: 'files.example.test' })
      case '/modules':
        if (!state.admin) return denied()
        if (state.modulesDown) return unavailable()
        return reply({
          catalog: [{ id: 'wiki', name: 'Wiki', version: '1.0.0', description: 'Guides', category: 'Office', available: true, config_schema: [] }],
          statuses: [{ module_id: 'wiki', status: state.installed ? 'running' : 'not_installed' }],
          updates: {}, links: {}, fit: {},
        })
      case '/modules/check-updates': return reply({ updates: [] })
      case '/modules/wiki/install':
        state.installs++
        if (state.installDown) return unavailable()
        state.installed = true
        return reply({ success: true })
      case '/users': return reply({ available: true, users: [] })
      case '/access': return reply({ modules: [], groups: [], off: [] })
      case '/health/report': return reply({ checks: [{ name: 'Disk', status: 'ok', detail: 'OK' }] })
      case '/health/history': return reply({ samples: [] })
      case '/billing/invoices': return reply({ available: true, invoices: [] })
      case '/support/access': return reply({ available: true, active: false, expires_at: '', code: '', claimed: false })
      case '/support/tickets': return reply({ available: true, tickets: [] })
      default: errors.push('Unexpected API call ' + path); return route.abort()
    }
  })
  return { state, errors }
}

test('session check can be retried on the requested page', async ({ page }) => {
  const { state, errors } = await workspace(page)
  state.offline = true
  await page.goto('/modules')
  await expect(page.getByRole('alert')).toContainText(/session/i)
  state.offline = false
  await page.getByRole('button', { name: 'Retry' }).click()
  await expect(page.getByRole('heading', { name: 'Wiki' })).toBeVisible()
  expect(errors).toEqual([])
})

for (const employee of [false, true]) {
  test((employee ? 'employee' : 'admin') + ' login distinguishes bad credentials, throttling and outages', async ({ page }) => {
    const { state, errors } = await workspace(page)
    state.admin = state.employee = false
    await page.goto(employee ? '/portal' : '/')
    await page.getByLabel(employee ? 'Username' : 'Email').fill(employee ? 'alice' : 'admin@example.test')
    await page.getByLabel('Password').fill('fixture-password')
    const login = page.getByRole('button', { name: 'Log in' })
    for (const [code, message] of [[401, /password/i], [429, /too many/i], [503, /unavailable/i]] as const) {
      state.loginStatus = code
      await login.click()
      await expect(page.getByRole('alert')).toContainText(message)
      await expect(page.getByRole('alert')).not.toContainText('{')
    }
    state.loginStatus = 200
    await login.click()
    await expect(page.getByRole('heading', { name: employee ? 'Welcome, alice' : 'Overview' })).toBeVisible()
    expect(state.logins).toBe(4)
    expect(errors).toEqual([])
  })
}

test('module catalog and install recover after a service outage', async ({ page }) => {
  const { state, errors } = await workspace(page)
  state.modulesDown = true
  await page.goto('/modules')
  await expect(page.getByRole('alert')).toContainText(/load/i)
  state.modulesDown = false
  await page.getByRole('button', { name: 'Retry' }).click()
  await page.getByRole('button', { name: 'Install', exact: true }).click()
  state.installDown = true
  const submit = page.getByRole('button', { name: 'Confirm install' })
  await submit.click()
  await expect(page.getByRole('alert')).toContainText(/unavailable/i)
  state.installDown = false
  await submit.click()
  await expect(page.getByRole('button', { name: 'Disable' })).toBeVisible()
  expect(state.installs).toBe(2)
  expect(errors).toEqual([])
})

test('employee home recovers from a failed module list on mobile', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 740 })
  const { state, errors } = await workspace(page)
  state.portalDown = true
  await page.goto('/portal')
  await expect(page.getByRole('alert')).toBeVisible()
  state.portalDown = false
  await page.getByRole('button', { name: 'Retry now' }).click()
  await page.getByRole('navigation').getByRole('link', { name: /Files/ }).click()
  await expect(page.getByRole('heading', { name: 'Files', exact: true })).toBeVisible()
  await page.getByRole('tab', { name: 'Connect as a drive' }).click()
  await expect(page.getByText(/files.example.test/).first()).toBeVisible()
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  expect(errors).toEqual([])
})

test('logout failure is visible and successful logout clears only matching tabs', async ({ page, context }) => {
  const { state, errors } = await workspace(page)
  const other = await context.newPage()
  const employee = await context.newPage()
  await Promise.all([page.goto('/'), other.goto('/modules'), employee.goto('/portal')])
  await expect(other.getByRole('heading', { name: 'Wiki' })).toBeVisible()
  state.logoutDown = true
  await page.getByRole('button', { name: 'Log out' }).click()
  await expect(page.getByRole('alert')).toContainText(/logout/)
  state.logoutDown = false
  await page.getByRole('button', { name: 'Log out' }).click()
  await expect(page).toHaveURL(/\/login$/)
  await expect(other).toHaveURL(/\/login$/)
  await expect(employee.getByRole('heading', { name: 'Welcome, alice' })).toBeVisible()
  expect(errors).toEqual([])
})

test('session expiry on dashboard refresh returns to sign-in', async ({ page }) => {
  const { state, errors } = await workspace(page)
  await page.goto('/')
  await expect(page.getByText('All health checks passed')).toBeVisible()
  state.admin = false
  await page.getByRole('button', { name: 'Refresh overview' }).click()
  await expect(page).toHaveURL(/\/login$/)
  expect(errors).toEqual([])
})

test('file sharing outage does not prompt a reinstall', async ({ page }) => {
  const { state, errors } = await workspace(page)
  state.modulesDown = true
  await page.goto('/file-share')
  await expect(page.getByRole('alert')).toContainText(/file sharing/)
  await expect(page.getByText(/Install and start/)).toHaveCount(0)
  state.modulesDown = false
  await page.getByRole('button', { name: 'Retry' }).click()
  await expect(page.getByText(/Install and start/)).toBeVisible()
  expect(errors).toEqual([])
})

test('VPN outage leaves employee files accessible', async ({ page }) => {
  const { state, errors } = await workspace(page)
  state.vpnDown = true
  await page.goto('/portal')
  await expect(page.getByRole('alert')).toContainText(/VPN/)
  await expect(page.getByRole('navigation').getByRole('link', { name: /Files/ })).toBeVisible()
  state.vpnDown = false
  await page.getByRole('button', { name: 'Retry VPN check' }).click()
  await expect(page.getByRole('alert')).toHaveCount(0)
  await expect(page.getByRole('status')).toHaveCount(0)
  expect(errors).toEqual([])
})

test('backup retries settings and the failed folder without claiming data is missing', async ({ page }) => {
  const { errors } = await workspace(page)
  let down = true
  await page.route('**/api/backup/**', route => {
    const url = new URL(route.request().url())
    if (down) return route.fulfill({ status: 503, json: { detail: 'Backup storage unavailable.' } })
    if (url.pathname.endsWith('/config')) return route.fulfill({ json: { destination: 'local', schedule: 'off' } })
    if (url.pathname.endsWith('/history')) return route.fulfill({ json: { runs: [] } })
    if (url.pathname.endsWith('/key')) return route.fulfill({ json: { saved: true } })
    const path = url.searchParams.get('path')
    return route.fulfill({ json: { path, entries: path ? [] : [{ name: 'sales', is_dir: true }] } })
  })
  await page.goto('/backup')
  await expect(page.getByRole('alert')).toContainText(/settings and history/)
  await expect(page.getByText('No backups yet')).toHaveCount(0)
  down = false
  const retry = page.getByRole('button', { name: 'Retry' })
  await retry.click()
  await page.getByRole('button', { name: 'Browse the backup' }).click()
  const folder = page.getByRole('button', { name: /sales/ })
  await expect(folder).toBeVisible()
  down = true
  await folder.click()
  await expect(page.getByRole('alert')).toContainText(/storage unavailable/)
  await expect(page.getByText('No backed-up files in this folder.')).toHaveCount(0)
  down = false
  await retry.click()
  await expect(page.getByText('No backed-up files in this folder.')).toBeVisible()
  await expect(page.getByRole('alert')).toHaveCount(0)
  expect(errors).toEqual([])
})

test('overview keeps sign-ins available when service counts cannot load', async ({ page }) => {
  const { state, errors } = await workspace(page)
  state.modulesDown = true
  await page.route('**/api/users', route => route.fulfill({ json: {
    available: true, users: [{ username: 'alice', name: 'Alice Example', groups: ['sales'], signed_in: true }],
  } }))
  await page.goto('/')
  await expect(page.getByRole('alert')).toContainText('Couldn’t load services')
  await expect(page.getByText('Installed services')).toHaveCount(0)
  await expect(page.getByText('Alice Example')).toBeVisible()
  state.modulesDown = false
  await page.getByRole('button', { name: 'Refresh overview' }).click()
  await expect(page.getByText('Installed services')).toBeVisible()
  await expect(page.getByRole('alert')).toHaveCount(0)
  expect(errors).toEqual([])
})

test('overview separates disabled services from failed checks and updates', async ({ page }) => {
  const { errors } = await workspace(page)
  await page.route('**/api/modules', route => route.fulfill({ json: {
    catalog: ['Wiki', 'Chat', 'Calendar'].map(name => ({ name, id: name.toLowerCase(), description: 'Service' })),
    statuses: [{ module_id: 'wiki', status: 'stopped' }, { module_id: 'chat', status: 'running' },
      { module_id: 'calendar', status: 'running' }],
    updates: { calendar: { status: 'failed' } }, links: {},
  } }))
  await page.route('**/api/health/report', route => route.fulfill({ json: { checks: [
    { name: 'Backup', status: 'warn', detail: 'No backup yet' },
    { name: 'Chat', status: 'bad', detail: 'Not running' },
  ] } }))
  await page.goto('/')
  await expect(page.getByRole('link', { name: 'Review backups' })).toHaveAttribute('href', '/backup')
  await expect(page.getByRole('link', { name: /Wiki.*Disabled/ })).toBeVisible()
  await page.getByRole('button', { name: 'Needs attention' }).click()
  await expect(page.getByRole('link', { name: /Wiki.*Disabled/ })).toHaveCount(0)
  await expect(page.getByRole('link', { name: /Chat.*Health check failed/ })).toBeVisible()
  await expect(page.getByRole('link', { name: /Calendar.*Update failed/ })).toBeVisible()
  await expect(page.locator('.stat').filter({ hasText: 'Needs attention' })).toContainText('2')
  await expect(page.locator('.stat').filter({ hasText: 'Running' })).toContainText('1')
  expect(errors).toEqual([])
})

test('directory outage offers retry and removal requires confirmation', async ({ page }) => {
  const { errors } = await workspace(page)
  let down = true
  let deletes = 0
  await page.route('**/api/groups', route => route.fulfill({ json: { available: true, groups: [] } }))
  await page.route('**/api/users', route => route.fulfill({
    status: down ? 503 : 200, json: { available: true, users: deletes ? [] : [{ username: 'alice', groups: ['sales'] }] },
  }))
  await page.route('**/api/users/alice', route => {
    if (route.request().method() === 'DELETE') deletes++
    return route.fulfill({ json: {} })
  })
  await page.goto('/users')
  await expect(page.getByRole('alert')).toContainText('Couldn’t load users and groups')
  await expect(page.getByText(/Identity module isn't installed/)).toHaveCount(0)
  down = false
  await page.getByRole('button', { name: 'Retry' }).click()
  const remove = page.getByRole('button', { name: 'Remove', exact: true })
  page.once('dialog', dialog => dialog.dismiss())
  await remove.click()
  await expect(remove).toBeVisible()
  expect(deletes).toBe(0)
  let message = ''
  page.once('dialog', dialog => { message = dialog.message(); return dialog.accept() })
  await remove.click()
  await expect(remove).toHaveCount(0)
  expect(message).toContain('alice')
  expect(deletes).toBe(1)
  expect(errors).toEqual([])
})

test('uninstall identifies the service and allows cancellation', async ({ page }) => {
  const { state, errors } = await workspace(page)
  state.installed = true
  let deletes = 0
  await page.route('**/api/modules/wiki', route => {
    if (route.request().method() === 'DELETE') deletes++
    state.installed = false
    return route.fulfill({ json: {} })
  })
  await page.goto('/modules')
  const uninstall = page.getByRole('button', { name: 'Uninstall' })
  let message = ''
  page.once('dialog', dialog => { message = dialog.message(); return dialog.dismiss() })
  await uninstall.click()
  expect(message).toContain('Uninstall Wiki')
  expect(deletes).toBe(0)
  page.once('dialog', dialog => dialog.accept())
  await uninstall.click()
  await expect(page.getByRole('button', { name: 'Install', exact: true })).toBeVisible()
  expect(deletes).toBe(1)
  expect(errors).toEqual([])
})

test('settings retain edits, show validation text and submit once', async ({ page }) => {
  const { errors } = await workspace(page)
  let down = true
  let saves = 0
  await page.route('**/api/settings', route => {
    if (down) return route.fulfill({ status: 503, json: { detail: 'save domain' } })
    const post = route.request().method() === 'POST'
    if (post && ++saves === 1) return route.fulfill({ status: 400, json: { detail: 'Enter the domain without https://' } })
    return route.fulfill({ json: { base_domain: post ? 'office.test' : 'localhost', theme: 'slate' } })
  })
  await page.goto('/settings')
  const input = page.getByLabel('Domain name')
  await expect(page.getByRole('alert')).toContainText('Couldn’t load settings')
  await expect(input).toHaveCount(0)
  down = false
  await page.getByRole('button', { name: 'Retry' }).click()
  await input.fill('https://office.test')
  const save = page.locator('.settings-form button[type=submit]')
  await save.click()
  await expect(page.getByRole('alert')).toHaveText('Enter the domain without https://')
  await expect(input).toHaveValue('https://office.test')
  down = true
  await input.fill('Office.test')
  await save.click()
  await expect(page.getByRole('alert')).toContainText('Your edits are still here')
  page.once('dialog', dialog => dialog.dismiss())
  await page.getByRole('link', { name: 'Dashboard' }).click()
  await expect(input).toHaveValue('Office.test')
  down = false
  await page.locator('.settings-form').evaluate(form => {
    form.dispatchEvent(new Event('submit', { cancelable: true }))
    form.dispatchEvent(new Event('submit', { cancelable: true }))
  })
  await expect(page.locator('.settings-form [role=status]')).toHaveText('Saved.')
  await expect(input).toHaveValue('office.test')
  expect(saves).toBe(2)
  expect(errors).toEqual([])
})

test('wiki cannot save unread rules and preserves unsaved changes', async ({ page }) => {
  const { state, errors } = await workspace(page)
  state.installed = true
  state.modulesDown = true
  let unreadable = true
  const writes: unknown[] = []
  await page.route('**/api/groups', route => route.fulfill({ json: { available: true, groups: [{ name: 'staff' }] } }))
  await page.route('**/api/wiki/pages', route => route.fulfill({ json: { pages: [{ id: 1, path: 'Guide' }, { id: 2, path: 'Notes' }] } }))
  await page.route('**/api/wiki/permissions**', route => {
    if (route.request().method() === 'POST') {
      writes.push(route.request().postDataJSON())
      return route.fulfill({ status: writes.length === 1 ? 503 : 200, json: {} })
    }
    return route.fulfill({ status: unreadable ? 503 : 200, json: { rules: [{ group: 'staff', access: 'read' }] } })
  })
  await page.goto('/wiki-permissions')
  await expect(page.getByRole('alert')).toContainText('pages and groups')
  state.modulesDown = false
  const retry = page.getByRole('button', { name: 'Retry' })
  await retry.click()
  await page.getByRole('button', { name: 'Guide' }).click()
  await expect(page.getByRole('alert')).toContainText('load permissions')
  const save = page.getByRole('button', { name: 'Save', exact: true })
  await expect(save).toHaveCount(0)
  unreadable = false
  await retry.click()
  const access = page.getByLabel('Access', { exact: true })
  await access.selectOption('write')
  await save.click()
  await expect(page.getByRole('alert')).toContainText('edits are still here')
  page.once('dialog', dialog => dialog.dismiss())
  await page.getByRole('button', { name: 'Notes' }).click()
  await expect(access).toHaveValue('write')
  await save.click()
  await expect(page.getByText('Saved.', { exact: true })).toBeVisible()
  expect(writes[1]).toEqual({ path: 'Guide', rules: [{ group: 'staff', access: 'write' }] })
  await page.getByRole('button', { name: 'Remove' }).click()
  let message = ''
  page.once('dialog', dialog => { message = dialog.message(); return dialog.dismiss() })
  await save.click()
  expect(message).toContain('Every signed-in employee')
  expect(writes).toHaveLength(2)
  expect(errors).toEqual([])
})

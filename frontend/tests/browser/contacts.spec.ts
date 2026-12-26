import { test, expect } from '@playwright/test'

// Synthetic data only.
test('contacts: search, add and delete a contact', async ({ page }) => {
  let contacts: any[] = [
    { id: 'a', book: 'company', name: 'Ann Lee', organization: 'Acme Ltd', title: 'Accountant', phones: [{ label: 'mobile', value: '(403) 555-0100' }], emails: [{ label: 'work', value: 'ann@acme.example' }] },
    { id: 'b', book: 'personal', name: 'Bob Ray', phones: [], emails: [] },
    { id: 'c', book: 'personal', name: 'Abe Fox', phones: [], emails: [] },
  ]
  const sent: any[] = []
  await page.addInitScript(() => { (window as any).WebSocket = class { close() {} send() {} addEventListener() {} } })
  page.on('dialog', d => d.accept())
  await page.context().route('**/api/**', async route => {
    const req = route.request()
    const path = new URL(req.url()).pathname.slice(4)
    const reply = (json: unknown) => route.fulfill({ status: 200, json })
    if (path === '/theme') return reply({ theme: 'slate' })
    if (path === '/portal/me') return reply({ username: 'alice', groups: ['sales'] })
    if (path === '/portal/modules') return reply({ modules: {}, contacts_available: true, contacts_carddav_base_url: 'http://contacts.example.test', fileshare_hostname: '' })
    if (path === '/portal/chat/unread') return reply({ counts: {} })
    if (path === '/portal/contacts' && req.method() === 'GET') return reply({ available: true, contacts })
    if (path === '/portal/contacts' && req.method() === 'POST') {
      const body = req.postDataJSON(); sent.push(body)
      contacts = [...contacts, { id: 'n', ...body, phones: body.phones ?? [], emails: body.emails ?? [] }]
      return reply({ id: 'n' })
    }
    if (path.startsWith('/portal/contacts/') && req.method() === 'DELETE') {
      contacts = contacts.filter(c => !path.endsWith('/' + c.id)); return reply({ success: true })
    }
    return reply({})
  })

  await page.goto('/portal/contacts')
  await expect(page.getByRole('link', { name: /Contacts/ })).toBeVisible()
  await expect(page.getByText('Ann Lee')).toBeVisible()
  await expect(page.getByText('Bob Ray')).toBeVisible()
  // One alphabetical list, with a single heading per letter, whichever book a contact is in.
  await expect(page.locator('.letter')).toHaveText(['A', 'B'])

  // Search by part of a phone number, then by something that matches nothing.
  const search = page.getByLabel('Search contacts')
  await search.fill('403 555')
  await expect(page.getByText('Ann Lee')).toBeVisible()
  await expect(page.getByText('Bob Ray')).toHaveCount(0)
  await search.fill('zzz')
  await expect(page.getByText('No contact matches')).toBeVisible()
  await search.fill('')

  // Only mine
  await page.getByRole('button', { name: 'Only mine' }).click()
  await expect(page.getByText('Ann Lee')).toHaveCount(0)
  await page.getByRole('button', { name: 'All' }).click()

  // Add one
  await page.getByRole('button', { name: '+ New contact' }).click()
  await page.getByLabel('Name', { exact: true }).fill('Cy Young')
  await page.getByLabel('Phone number').fill('555 1234')
  await page.getByRole('button', { name: 'Save' }).click()
  await expect(page.getByText('Cy Young')).toBeVisible()
  expect(sent[0]).toMatchObject({ book: 'company', name: 'Cy Young', phones: [{ label: 'mobile', value: '555 1234' }] })

  // Delete it
  await page.getByText('Cy Young').click()
  await page.getByRole('button', { name: 'Delete' }).click()
  await expect(page.getByText('Cy Young')).toHaveCount(0)

  // Phone setup card
  await page.getByRole('button', { name: /Add to phone/ }).click()
  await expect(page.locator('input[readonly]').first()).toHaveValue('http://contacts.example.test/company/contacts/')
  await expect(page.locator('input[readonly]').nth(1)).toHaveValue('http://contacts.example.test/alice/contacts/')
})

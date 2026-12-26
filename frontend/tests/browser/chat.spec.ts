import { test, expect, type Page } from '@playwright/test'

// Synthetic data only: a tiny chat service behind /api/portal/chat*.
async function chatService(page: Page) {
  const state = { failSends: 0, sent: [] as string[], muted: [] as string[], reactions: [] as { emoji: string; users: string[] }[] }
  await page.addInitScript(() => { (window as any).WebSocket = class { close() {} send() {} addEventListener() {} } })
  const base = { sender_username: 'bob', recipient_username: 'alice', created_at: '2026-12-17T10:00:00Z' }
  await page.context().route('**/api/**', async route => {
    const url = new URL(route.request().url())
    const path = url.pathname.slice(4)
    const method = route.request().method()
    const reply = (json: unknown, status = 200) => route.fulfill({ status, json })
    if (path === '/theme') return reply({ theme: 'slate' })
    if (path === '/portal/me') return reply({ username: 'alice', groups: ['sales'] })
    if (path === '/portal/modules') return reply({ modules: { chat: true } })
    if (path === '/portal/vpn') return reply({ available: false })
    if (path === '/portal/chat/channels') return reply({ channels: ['sales'] })
    if (path === '/portal/chat/users') return reply({ users: [{ username: 'bob', online: true }, { username: 'bobby', online: false }, { username: 'carol', online: false }] })
    if (path === '/portal/chat/groups') return reply({ groups: [] })
    if (path === '/portal/chat/unread') return reply({ counts: {}, mentions: {}, latest: { 'dm:carol': 9, 'dm:bob': 5 } })
    if (path === '/portal/chat/muted' && method === 'GET') return reply({ keys: [] })
    if (path === '/portal/chat/muted' && method === 'PUT') { const b = route.request().postDataJSON(); state.muted = b.muted ? [b.key] : []; return reply({ success: true }) }
    if (path === '/portal/chat/read') return reply({ success: true })
    if (path === '/portal/chat/messages' && method === 'GET') {
      if (url.searchParams.get('with') === 'bob') {
        return reply({ messages: [
          { ...base, id: 1, content: 'hello @alice' },
          { ...base, id: 2, content: '', attachment: { id: 5, filename: 'shot.png', size_bytes: 10 } },
          { ...base, id: 3, content: 'plain', reactions: state.reactions },
        ] })
      }
      return reply({ messages: [] })
    }
    if (path === '/portal/chat/messages' && method === 'POST') {
      if (state.failSends > 0) { state.failSends--; return reply({ detail: 'You are sending messages too fast.' }, 429) }
      const b = route.request().postDataJSON()
      state.sent.push(b.content)
      return reply({ id: 100 + state.sent.length, sender_username: 'alice', recipient_username: b.recipient_username, content: b.content, created_at: '2026-12-17T10:05:00Z' })
    }
    if (path === '/portal/chat/messages/3/reactions') {
      const e = route.request().postDataJSON().emoji
      const had = state.reactions.find(r => r.emoji === e)?.users.includes('alice')
      state.reactions = had ? [] : [{ emoji: e, users: ['alice'] }]
      return reply({ ...base, id: 3, content: 'plain', reactions: state.reactions })
    }
    if (path.startsWith('/portal/chat/attachments/')) return route.fulfill({ status: 200, contentType: 'image/png', body: Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR4nGP4z8DwHwAFAAH/q842iQAAAABJRU5ErkJggg==', 'base64') })
    return reply({ detail: 'unexpected ' + path }, 500)
  })
  return state
}

test('a message that fails stays visible with the reason, and Retry sends it', async ({ page }) => {
  const state = await chatService(page)
  state.failSends = 1
  await page.goto('/portal/chat?kind=dm&name=bob')
  await page.getByPlaceholder(/Type a message/).fill('see you at ten')
  await page.getByRole('button', { name: 'Send' }).click()
  await expect(page.getByRole('alert').filter({ hasText: 'Not sent — You are sending messages too fast.' })).toBeVisible()
  await expect(page.getByText('see you at ten')).toBeVisible()
  await page.getByRole('button', { name: 'Retry' }).click()
  await expect(page.getByText('Not sent')).toHaveCount(0)
  await expect(page.getByText('see you at ten')).toHaveCount(1)
  expect(state.sent).toEqual(['see you at ten'])
})

test('typing @ offers people and picks one', async ({ page }) => {
  await chatService(page)
  await page.goto('/portal/chat?kind=dm&name=bob')
  const box = page.getByPlaceholder(/Type a message/)
  await box.click()
  await box.pressSequentially('hi @bo')
  await expect(page.getByRole('option')).toHaveText(['@bob', '@bobby'])
  await page.keyboard.press('ArrowDown')
  await page.keyboard.press('Enter')
  await expect(box).toHaveValue('hi @bobby ')
})

test('a mention of me is highlighted, and pictures show inline', async ({ page }) => {
  await chatService(page)
  await page.goto('/portal/chat?kind=dm&name=bob')
  await expect(page.locator('.mention-tag.me', { hasText: '@alice' })).toBeVisible()
  await expect(page.locator('.message.mentions-me')).toHaveCount(1)
  await expect(page.getByRole('img', { name: 'shot.png' })).toBeVisible()
})

test('reacting adds a chip, clicking it again takes it back', async ({ page }) => {
  await chatService(page)
  await page.goto('/portal/chat?kind=dm&name=bob')
  const msg = page.locator('.message', { hasText: 'plain' })
  await msg.getByRole('button', { name: 'React', exact: true }).click()
  await msg.getByRole('button', { name: 'React with 🎉' }).click()
  const chip = msg.getByRole('button', { name: '🎉 1' })
  await expect(chip).toBeVisible()
  await expect(chip).toHaveAttribute('aria-pressed', 'true')
  await chip.click()
  await expect(msg.locator('.reaction-chip')).toHaveCount(0)
})

test('muting a conversation is remembered by the server and shown', async ({ page }) => {
  const state = await chatService(page)
  await page.goto('/portal/chat?kind=dm&name=bob')
  await page.getByRole('button', { name: '🔔 Mute' }).click()
  await expect(page.getByRole('button', { name: '🔕 Muted' })).toBeVisible()
  expect(state.muted).toEqual(['dm:bob'])
  await expect(page.getByTitle('Muted')).toBeVisible()
})

test('conversations are listed by latest activity', async ({ page }) => {
  await chatService(page)
  await page.goto('/portal/chat')
  const dms = page.locator('.sidebar .target-list').last().locator('li')
  await expect(dms).toHaveText([/carol/, /bob\b/, /bobby/])
})

test('a conversation can be muted from the sidebar without opening it', async ({ page }) => {
  const state = await chatService(page)
  await page.goto('/portal/chat')
  const row = page.locator('.sidebar li', { hasText: 'carol' })
  await row.hover()
  await row.getByRole('button', { name: 'Mute carol' }).click()
  expect(state.muted).toEqual(['dm:carol'])
  const undo = row.getByRole('button', { name: 'Unmute carol' })
  await expect(undo).toBeVisible()
  await expect(undo).toHaveAttribute('aria-pressed', 'true')
  await undo.click()
  expect(state.muted).toEqual([])
  // the other conversations were not touched
  await expect(page.getByRole('button', { name: 'Unmute bob' })).toHaveCount(0)
})

test('the desktop app link downloads the installer for this computer', async ({ page }) => {
  await chatService(page)
  await page.route('https://api.github.com/**', route => route.fulfill({ json: [
    { tag_name: 'v1.0.2', assets: [] },
    { tag_name: 'desktop-v1.0.1', assets: [
      { name: 'ITBox.Chat.Setup.1.0.1.exe', browser_download_url: 'https://dl.test/win.exe' },
      { name: 'ITBox-Chat-1.0.1.dmg', browser_download_url: 'https://dl.test/mac.dmg' },
      { name: 'ITBox-Chat-1.0.1.AppImage', browser_download_url: 'https://dl.test/linux.AppImage' },
    ] },
  ] }))
  await page.route('https://dl.test/**', route => route.fulfill({ status: 200, contentType: 'text/html', body: 'download' }))
  await page.goto('/portal/chat')
  const link = page.getByRole('link', { name: /Download for Linux/ })
  await expect(link).toBeVisible()
  await link.click()
  await expect(page).toHaveURL('https://dl.test/linux.AppImage')
})

test('the desktop app link falls back to the downloads page when GitHub is unreachable', async ({ page, context }) => {
  await chatService(page)
  await page.route('https://api.github.com/**', route => route.abort())
  await context.route('https://github.com/**', route => route.fulfill({ status: 200, contentType: 'text/html', body: 'releases' }))
  await page.goto('/portal/chat')
  const popup = page.waitForEvent('popup')
  await page.getByRole('link', { name: /Download for Linux/ }).click()
  expect((await popup).url()).toContain('github.com/majid6611/itbox/releases')
})

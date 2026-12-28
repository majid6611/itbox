import { afterEach, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { api, ApiError } from '../../src/api/client'
import SettingsSupport from '../../src/components/SettingsSupport.vue'

afterEach(() => vi.restoreAllMocks())

it('sends once per click, then confirms', async () => {
  let done!: () => void
  const post = vi.spyOn(api, 'post').mockReturnValue(new Promise((r) => (done = () => r({ sent: true }))))
  const w = mount(SettingsSupport)
  const btn = w.get('button')
  await btn.trigger('click')
  await btn.trigger('click')
  expect(post).toHaveBeenCalledTimes(1)
  expect(post).toHaveBeenCalledWith('/support/send')
  expect(btn.attributes('disabled')).toBeDefined()
  done()
  await flushPromises()
  expect(w.text()).toContain('Sent.')
  expect(btn.attributes('disabled')).toBeUndefined()
})

it('shows the server reason and lets the admin retry', async () => {
  vi.spyOn(api, 'post').mockRejectedValue(new ApiError(400, JSON.stringify({ detail: 'Sending to support needs a licence.' })))
  const w = mount(SettingsSupport)
  await w.get('button').trigger('click')
  await flushPromises()
  expect(w.get('[role="alert"]').text()).toContain('needs a licence')
  expect(w.get('button').attributes('disabled')).toBeUndefined()
})

import { afterEach as after2 } from 'vitest'
import SettingsSupportAccess from '../../src/components/SettingsSupportAccess.vue'

after2(() => vi.useRealTimers())

const off = { available: true, active: false, expires_at: '', code: '', claimed: false }
const on = { available: true, active: true, expires_at: '2026-12-16T14:00:00Z', code: 'ABC-DEFG', claimed: false }

it('support access: allows, shows the code, stops', async () => {
  vi.spyOn(api, 'get').mockResolvedValue(off)
  const post = vi.spyOn(api, 'post').mockResolvedValue(on)
  const del = vi.spyOn(api, 'delete').mockResolvedValue(off)
  const w = mount(SettingsSupportAccess)
  await flushPromises()
  await w.get('button').trigger('click')
  await flushPromises()
  expect(post).toHaveBeenCalledWith('/support/access')
  expect(w.get('[data-testid="access-code"]').text()).toBe('ABC-DEFG')
  expect(w.text()).toContain('Support access is on')
  await w.get('button').trigger('click')
  await flushPromises()
  expect(del).toHaveBeenCalledWith('/support/access')
  expect(w.text()).toContain('Allow support access')
})

it('support access: once support used the code it is no longer shown', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({ ...on, code: '', claimed: true })
  const w = mount(SettingsSupportAccess)
  await flushPromises()
  expect(w.find('[data-testid="access-code"]').exists()).toBe(false)
  expect(w.text()).toContain('Support has used the code')
})

it('support access: needs a licence, and shows the server reason on failure', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({ ...off, available: false })
  let w = mount(SettingsSupportAccess)
  await flushPromises()
  expect(w.text()).toContain('needs a licence key')
  expect(w.find('button').exists()).toBe(false)

  vi.spyOn(api, 'get').mockResolvedValue(off)
  vi.spyOn(api, 'post').mockRejectedValue(new ApiError(502, JSON.stringify({ detail: 'You opened support access a moment ago. Try again in 30 seconds.' })))
  w = mount(SettingsSupportAccess)
  await flushPromises()
  await w.get('button').trigger('click')
  await flushPromises()
  expect(w.get('[role="alert"]').text()).toContain('30 seconds')
  expect(w.get('button').attributes('disabled')).toBeUndefined()
})

it('support access: the button still works when the status cannot be read', async () => {
  vi.spyOn(api, 'get').mockRejectedValue(new ApiError(404, 'not found'))
  const post = vi.spyOn(api, 'post').mockResolvedValue(on)
  const w = mount(SettingsSupportAccess)
  await flushPromises()
  expect(w.text()).toContain('Could not check')
  expect(w.find('[role="alert"]').exists()).toBe(false) // a hint, not an alarm
  expect(w.get('button').attributes('disabled')).toBeUndefined()
  await w.get('button').trigger('click')
  await flushPromises()
  expect(post).toHaveBeenCalled()
  expect(w.text()).toContain('Support access is on')
})

import SettingsBilling from '../../src/components/SettingsBilling.vue'

const inv = (o: object = {}) => ({
  id: 4, number: 'INV-2026-0004', note: 'December', items: [{ description: 'Support plan', qty: 1, unit_cents: 10000 }],
  subtotal_cents: 10000, tax_cents: 500, total_cents: 10500, currency: 'cad', status: 'open', issued_at: '2026-12-16T12:00:00Z',
  due_at: '2026-12-30', paid_at: null, overdue: false, pay_online: true, ...o,
})

it('billing: lists invoices with their totals and pays one in a new tab', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({ available: true, invoices: [inv(), inv({ id: 3, number: 'INV-2026-0003', status: 'paid', paid_at: '2026-12-10T10:00:00Z', pay_online: false })] })
  const post = vi.spyOn(api, 'post').mockResolvedValue({ url: 'https://checkout.stripe.com/c/pay/cs_1' })
  const open = vi.spyOn(window, 'open').mockReturnValue(null)
  const w = mount(SettingsBilling)
  await flushPromises()
  expect(w.text()).toContain('INV-2026-0004')
  expect(w.text()).toContain('CAD 105.00')
  expect(w.text()).toContain('tax CAD 5.00 included')
  expect(w.findAll('button')).toHaveLength(1) // only the open invoice can be paid
  await w.get('button').trigger('click')
  await flushPromises()
  expect(post).toHaveBeenCalledWith('/billing/invoices/4/pay')
  expect(open).toHaveBeenCalledWith('https://checkout.stripe.com/c/pay/cs_1', '_blank', 'noopener')
  expect(w.text()).toContain('updates by itself')
})

it('billing: overdue is flagged, and unpayable invoices say who to contact', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({ available: true, invoices: [inv({ overdue: true, pay_online: false })] })
  const w = mount(SettingsBilling)
  await flushPromises()
  expect(w.text()).toContain('overdue')
  expect(w.text()).toContain('support@yycit.net')
  expect(w.find('button').exists()).toBe(false)
})

it('billing: needs a licence, may be empty, and shows the server reason when paying fails', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({ available: false, invoices: [] })
  expect(await (async () => { const w = mount(SettingsBilling); await flushPromises(); return w.text() })()).toContain('licence key')
  vi.spyOn(api, 'get').mockResolvedValue({ available: true, invoices: [] })
  expect(await (async () => { const w = mount(SettingsBilling); await flushPromises(); return w.text() })()).toContain('No invoices yet')
  vi.spyOn(api, 'get').mockResolvedValue({ available: true, invoices: [inv()] })
  vi.spyOn(api, 'post').mockRejectedValue(new ApiError(503, JSON.stringify({ detail: 'Online payment is not set up yet. Please contact support@yycit.net to pay.' })))
  const w = mount(SettingsBilling)
  await flushPromises()
  await w.get('button').trigger('click')
  await flushPromises()
  expect(w.get('[role="alert"]').text()).toContain('not set up yet')
  expect(w.get('button').attributes('disabled')).toBeUndefined()
})

it('billing: a failed load says so instead of showing nothing', async () => {
  vi.spyOn(api, 'get').mockRejectedValue(new ApiError(502, 'x'))
  const w = mount(SettingsBilling)
  await flushPromises()
  expect(w.text()).toContain('Could not load your invoices')
})

it('support access: says who from support has used the code', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({ ...on, code: '', claimed: true, technician: 'Sara Ahmadi' })
  const w = mount(SettingsSupportAccess)
  await flushPromises()
  expect(w.text()).toContain('Sara Ahmadi from support has used the code and can connect.')
})

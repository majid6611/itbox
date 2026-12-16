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

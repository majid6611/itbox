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

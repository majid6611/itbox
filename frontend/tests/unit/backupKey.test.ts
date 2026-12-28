import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { api } from '../../src/api/client'
import Backup from '../../src/views/Backup.vue'

beforeEach(() => setActivePinia(createPinia()))
afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

it('allows no backup until the key is confirmed, then stops showing it', async () => {
  vi.spyOn(api, 'get').mockImplementation(async (url: string): Promise<any> => {
    if (url === '/backup/config') return { destination: 'local', schedule: 'daily' }
    if (url === '/backup/history') return { runs: [] }
    return { saved: false, key: 'ABCDE-FGHIJ-KLMNO-PQRST-UVWXY-2' }
  })
  const post = vi.spyOn(api, 'post').mockResolvedValue({ saved: true })
  const confirm = vi.fn(() => false)
  vi.stubGlobal('confirm', confirm)
  const w = mount(Backup, { global: { plugins: [createPinia()] } })
  await flushPromises()
  const button = (label: string) => w.findAll('button').find((b) => b.text() === label)!

  expect(w.text()).toContain('ABCDE-FGHIJ-KLMNO-PQRST-UVWXY-2')
  expect(button('Back up now').attributes('disabled')).toBeDefined()
  await button('I saved it').trigger('click')
  await flushPromises()
  expect(post).not.toHaveBeenCalled()

  confirm.mockReturnValue(true)
  await button('I saved it').trigger('click')
  await flushPromises()
  expect(post).toHaveBeenCalledWith('/backup/key/confirm')
  expect(w.text()).not.toContain('ABCDE')
  expect(button('Back up now').attributes('disabled')).toBeUndefined()
})

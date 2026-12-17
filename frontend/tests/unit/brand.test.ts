import { beforeEach, afterEach, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { api } from '../../src/api/client'
import { useSettingsStore } from '../../src/stores/settings'
import { useThemeStore } from '../../src/stores/theme'

beforeEach(() => setActivePinia(createPinia()))
afterEach(() => vi.restoreAllMocks())

it('saving a name sends it and shows it at once', async () => {
  const post = vi.spyOn(api, 'post').mockResolvedValue({ base_domain: 'x.test', theme: 'slate', brand_name: 'Acme Corp' })
  await useSettingsStore().save('x.test', 'slate', 'Acme Corp')
  expect(post).toHaveBeenCalledWith('/settings', { base_domain: 'x.test', theme: 'slate', brand_name: 'Acme Corp' })
  expect(useThemeStore().name).toBe('Acme Corp')
})

it('the public theme call sets the name, and keeps the default when it is missing', async () => {
  const theme = useThemeStore()
  vi.spyOn(api, 'get').mockResolvedValueOnce({ theme: 'stone', name: 'Acme Corp' })
  await theme.fetch()
  expect(theme.name).toBe('Acme Corp')
  setActivePinia(createPinia())
  vi.spyOn(api, 'get').mockResolvedValueOnce({ theme: 'stone' })
  const t2 = useThemeStore()
  await t2.fetch()
  expect(t2.name).toBe('IT Platform')
})

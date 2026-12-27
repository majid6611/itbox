import { afterEach, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { api } from '../../src/api/client'
import { lastDark, showDark } from '../../src/darkMode'
import { usePortalStore } from '../../src/stores/portal'

afterEach(() => vi.restoreAllMocks())

it('shows the choice and remembers it for the sign-in page', () => {
  showDark(true)
  expect([document.documentElement.dataset.mode, lastDark()]).toEqual(['dark', true])
  showDark(false)
  expect([document.documentElement.dataset.mode, lastDark()]).toEqual(['light', false])
})

it('saves the choice on the account', async () => {
  setActivePinia(createPinia())
  const put = vi.spyOn(api, 'put').mockResolvedValue({ dark: true })
  const portal = usePortalStore()
  await portal.setDark(true)
  expect(put).toHaveBeenCalledWith('/portal/me/dark', { dark: true })
  expect(portal.dark).toBe(true)
})

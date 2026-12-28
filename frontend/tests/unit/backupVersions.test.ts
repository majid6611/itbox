import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { api } from '../../src/api/client'
import Backup from '../../src/views/Backup.vue'

beforeEach(() => setActivePinia(createPinia()))
afterEach(() => vi.restoreAllMocks())

it('lists the copies of a file and restores one beside the current file', async () => {
  const get = vi.spyOn(api, 'get').mockImplementation(async (url: string): Promise<any> => {
    if (url === '/backup/config') return { destination: 'local', schedule: 'daily' }
    if (url === '/backup/history') return { runs: [] }
    if (url === '/backup/key') return { saved: true }
    if (url.startsWith('/backup/files')) return { path: '', entries: [{ name: 'month end.xlsx', is_dir: false, size: 900, mod_time: '2026-12-20T10:00:00Z' }] }
    return {
      versions: [
        { version: '', size: 900, mod_time: '2026-12-20T10:00:00Z' },
        { version: '20261219T020000Z', size: 5000, mod_time: '2026-12-18T15:00:00Z' },
      ],
    }
  })
  const post = vi.spyOn(api, 'post').mockResolvedValue({ restored_as: 'month end (saved 2026-12-18 15-00-00 UTC).xlsx' })
  const w = mount(Backup, { global: { plugins: [createPinia()] } })
  await flushPromises()
  const press = async (label: string, at = 0) => {
    await w.findAll('button').filter((b) => b.text() === label)[at].trigger('click')
    await flushPromises()
  }

  await press('Browse the backup')
  await press('Versions')
  expect(get).toHaveBeenCalledWith('/backup/versions?path=month%20end.xlsx')
  const rows = w.findAll('.versions li')
  expect(rows).toHaveLength(2)
  expect(rows[0].text()).toContain('Latest backup')
  expect(rows[1].text()).not.toContain('Latest backup')

  await press('Restore a copy', 1)
  expect(post).toHaveBeenCalledWith('/backup/restore-version', { path: 'month end.xlsx', version: '20261219T020000Z' })
  expect(w.text()).toContain('month end (saved 2026-12-18 15-00-00 UTC).xlsx')

  await press('Versions')
  expect(w.find('.versions').exists()).toBe(false)
})

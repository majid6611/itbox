import { describe, it, expect, vi, beforeEach } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import SettingsUpdate from '../../src/components/SettingsUpdate.vue'
import { api } from '../../src/api/client'

const status = { current: '1.3.1', latest: '1.4.0', available: true, state: '', message: '' }

describe('updating from Settings', () => {
  beforeEach(() => vi.restoreAllMocks())

  it('asks before updating, then shows it is running', async () => {
    vi.spyOn(api, 'get').mockResolvedValue(status)
    const post = vi.spyOn(api, 'post').mockResolvedValue({ ...status, state: 'running' })
    const w = mount(SettingsUpdate)
    await flushPromises()
    expect(w.text()).toContain('1.4.0')
    await w.get('[data-testid=update-start]').trigger('click')
    expect(post).not.toHaveBeenCalled()
    await w.get('[data-testid=update-confirm]').trigger('click')
    await flushPromises()
    expect(post).toHaveBeenCalledWith('/platform/update')
    expect(w.text()).toContain('Updating')
    w.unmount()
  })

  it('offers no button on the newest version, and shows why an update failed', async () => {
    vi.spyOn(api, 'get').mockResolvedValue({ ...status, available: false, state: 'failed', message: 'No connection' })
    const w = mount(SettingsUpdate)
    await flushPromises()
    expect(w.find('[data-testid=update-start]').exists()).toBe(false)
    expect(w.text()).toContain('No connection')
    w.unmount()
  })
})

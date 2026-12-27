import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import AccessTable from '../../src/components/AccessTable.vue'
import { api, ApiError } from '../../src/api/client'

vi.mock('../../src/api/client', async (original) => ({
  ...(await original<typeof import('../../src/api/client')>()),
  api: { get: vi.fn(), put: vi.fn() },
}))

const modules = [
  { id: 'fileshare-webdav', name: 'File Share (WebDAV)' },
  { id: 'chat', name: 'Chat' },
]

beforeEach(() => {
  vi.mocked(api.get).mockReset().mockResolvedValue({ modules, groups: ['sales', 'warehouse'], off: [{ group: 'warehouse', module: 'chat' }] })
  vi.mocked(api.put).mockReset().mockResolvedValue({})
})

async function table(groups = ['sales', 'warehouse']) {
  const w = mount(AccessTable, { props: { groups } })
  await flushPromises()
  return w
}
const box = (w: Awaited<ReturnType<typeof table>>, label: string) => w.get<HTMLInputElement>(`input[aria-label="${label}"]`)

describe('access table', () => {
  it('ticks everything that is not switched off', async () => {
    const w = await table()
    expect(box(w, 'warehouse: Chat').element.checked).toBe(false)
    expect(box(w, 'sales: Chat').element.checked).toBe(true)
    expect(box(w, 'warehouse: Files and office documents').element.checked).toBe(true)
    expect(w.text()).toContain('People in no group can use everything.')
  })

  it('saves exactly the unticked boxes', async () => {
    const w = await table()
    await box(w, 'warehouse: Chat').setValue(true)
    await box(w, 'sales: Files and office documents').setValue(false)
    await w.get('form').trigger('submit')
    await flushPromises()
    expect(api.put).toHaveBeenCalledWith('/access', { off: [{ group: 'sales', module: 'fileshare-webdav' }] })
    expect(w.text()).toContain('Saved')
  })

  it('shows why a save failed and keeps the boxes', async () => {
    vi.mocked(api.put).mockRejectedValue(new ApiError(500, JSON.stringify({ detail: 'Restart the Chat module.' })))
    const w = await table()
    await box(w, 'sales: Chat').setValue(false)
    await w.get('form').trigger('submit')
    await flushPromises()
    expect(w.get('[role=alert]').text()).toContain('Restart the Chat module.')
    expect(box(w, 'sales: Chat').element.checked).toBe(false)
  })

  it('shows a new group with everything ticked', async () => {
    const w = await table()
    await w.setProps({ groups: ['new', 'sales', 'warehouse'] })
    await flushPromises()
    expect(box(w, 'new: Chat').element.checked).toBe(true)
  })

  it('stays away when there are no groups or no modules', async () => {
    expect((await table([])).find('table').exists()).toBe(false)
    vi.mocked(api.get).mockResolvedValue({ modules: [], groups: ['sales'], off: [] })
    expect((await table(['sales'])).find('table').exists()).toBe(false)
  })
})

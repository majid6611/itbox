import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import App from '../../src/App.vue'
import router from '../../src/router'
import { api } from '../../src/api/client'

vi.mock('../../src/api/client', async (original) => ({
  ...(await original<typeof import('../../src/api/client')>()),
  api: { get: vi.fn(), post: vi.fn(), put: vi.fn() },
}))

const socket = vi.fn()
vi.stubGlobal('WebSocket', socket)
enableAutoUnmount(afterEach)

beforeEach(() => {
  setActivePinia(createPinia())
  vi.mocked(api.get).mockReset().mockImplementation(async (path: string) => {
    if (path === '/portal/me') return { username: 'dana', groups: ['warehouse'] } as never
    if (path === '/portal/modules') return { modules: { chat: false, wiki: true }, denied: ['chat'] } as never
    return {} as never
  })
})

async function open(path: string) {
  await router.push(path)
  const w = mount(App, { global: { plugins: [router], stubs: { 'router-view': true, Icon: true } } })
  await flushPromises()
  return w
}

describe('a module the person has not got', () => {
  it('says so instead of showing the page, and opens no chat connection', async () => {
    const w = await open('/portal/chat')
    expect(w.text()).toContain('You don’t have access to this.')
    expect(w.find('router-view-stub').exists()).toBe(false)
    expect(w.find('a[href="/portal/chat"]').exists()).toBe(false)
    expect(socket).not.toHaveBeenCalled()
  })

  it('leaves the other pages alone', async () => {
    const w = await open('/portal/wiki')
    expect(w.text()).not.toContain('You don’t have access to this.')
    expect(w.find('router-view-stub').exists()).toBe(true)
  })

  it('asks again on each page, so a change shows without signing in again', async () => {
    await open('/portal/wiki')
    const before = vi.mocked(api.get).mock.calls.filter(([p]) => p === '/portal/modules').length
    await router.push('/portal/account')
    await flushPromises()
    expect(vi.mocked(api.get).mock.calls.filter(([p]) => p === '/portal/modules').length).toBeGreaterThan(before)
  })
})

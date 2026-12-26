import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { flushPromises, mount } from '@vue/test-utils'
import { api, ApiError } from '../../src/api/client'
import { useModulesStore } from '../../src/stores/modules'
import { usePortalModulesStore } from '../../src/stores/portalModules'
import { usePortalStore } from '../../src/stores/portal'
import Login from '../../src/views/Login.vue'

vi.mock('vue-router', () => ({ useRouter: () => ({ replace: vi.fn() }) }))

beforeEach(() => {
  setActivePinia(createPinia())
})
afterEach(() => {
  vi.restoreAllMocks()
  vi.useRealTimers()
})

it('allows one login at a time and re-enables submit after failure', async () => {
  const post = vi.spyOn(api, 'post').mockRejectedValue(new ApiError(429, ''))
  const wrapper = mount(Login, { global: { plugins: [createPinia()], stubs: { RouterLink: true } } })
  const form = wrapper.get('form')
  await Promise.all([form.trigger('submit'), form.trigger('submit')])
  await flushPromises()
  expect(post).toHaveBeenCalledTimes(1)
  expect(wrapper.get('[role="alert"]').text()).toMatch(/Too many/)
  expect(wrapper.get('button').attributes('disabled')).toBeUndefined()
  wrapper.unmount()
})

it('only treats a definitive session response as checked', async () => {
  const portal = usePortalStore()
  portal.groups = ['sales']
  vi.spyOn(api, 'get').mockRejectedValueOnce(new Error('offline')).mockRejectedValueOnce(new ApiError(401, ''))
  await expect(portal.fetchMe()).rejects.toThrow('offline')
  expect(portal.checked).toBe(false)
  await portal.fetchMe()
  expect(portal.checked).toBe(true)
  expect(portal.groups).toEqual([])
})

it('manual portal retry cancels automatic retry and accepts an empty list', async () => {
  vi.useFakeTimers()
  const store = usePortalModulesStore()
  const get = vi.spyOn(api, 'get').mockRejectedValueOnce(new Error()).mockResolvedValue({ modules: {} })
  await Promise.all([store.fetchAll(), store.fetchAll()])
  expect(store.failed).toBe(true)
  await store.fetchAll()
  expect(store.checked).toBe(true)
  expect(store.failed).toBe(false)
  await vi.advanceTimersByTimeAsync(5000)
  expect(get).toHaveBeenCalledTimes(2)
})

it('reports failed status refresh separately from accepted installation', async () => {
  const store = useModulesStore()
  const post = vi.spyOn(api, 'post').mockResolvedValue({})
  vi.spyOn(api, 'get').mockRejectedValue(new Error('offline'))
  await store.install('wiki', {})
  expect(store.loadFailed).toBe(true)
  expect(post).toHaveBeenCalledTimes(1)
})

it('resumes polling after an outage and stops when the update finishes', async () => {
  vi.useFakeTimers()
  const store = useModulesStore()
  const get = vi.spyOn(api, 'get')
    .mockResolvedValueOnce({ statuses: [], updates: { wiki: { status: 'updating' } } })
    .mockRejectedValueOnce(new Error('offline'))
    .mockResolvedValue({ statuses: [], updates: {} })
  await store.fetchAll()
  await vi.advanceTimersByTimeAsync(3000)
  expect(store.loadFailed).toBe(true)
  await vi.advanceTimersByTimeAsync(9000)
  expect(store.loadFailed).toBe(false)
  expect(get).toHaveBeenCalledTimes(3)
})

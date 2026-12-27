import { afterEach, expect, it, vi } from 'vitest'
import { flushPromises, mount, RouterLinkStub } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'
import { createPinia } from 'pinia'
import { api, ApiError } from '../../src/api/client'
import Assistant from '../../src/views/portal/Assistant.vue'
import AiAssistant from '../../src/views/AiAssistant.vue'
import TranscriptSummary from '../../src/components/TranscriptSummary.vue'

afterEach(() => vi.restoreAllMocks())

const global = { stubs: { RouterLink: RouterLinkStub } }
const ask = async (w: ReturnType<typeof mount>, text: string) => {
  await w.get('textarea').setValue(text)
  await w.get('form').trigger('submit')
  await flushPromises()
}

it('answers with links to the pages, and sends the earlier exchange along', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({ ready: true })
  const post = vi.spyOn(api, 'post').mockResolvedValue({ answer: 'Three weeks.', sources: [{ path: 'hr/leave', title: 'Leave' }] })
  const w = mount(Assistant, { global })
  await flushPromises()
  await ask(w, 'How early?')
  expect(w.text()).toContain('Three weeks.')
  expect(w.findComponent(RouterLinkStub).props('to')).toEqual({ name: 'portal-wiki', params: { pathMatch: ['hr', 'leave'] } })
  await ask(w, 'And part-time?')
  expect(post).toHaveBeenLastCalledWith('/portal/ai/ask', { question: 'And part-time?', today: expect.any(String), history: [{ question: 'How early?', answer: 'Three weeks.' }] })
})

it('says plainly why there is no answer, and keeps the question', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({ ready: true })
  vi.spyOn(api, 'post').mockRejectedValue(new ApiError(409, '{"detail":"no_wiki"}'))
  const w = mount(Assistant, { global })
  await flushPromises()
  await ask(w, 'Leave?')
  expect(w.text()).toContain('the wiki')
  expect(w.text()).not.toContain('no_wiki')
  expect((w.get('textarea').element as HTMLTextAreaElement).value).toBe('Leave?')
})

it('asks about one file and shows the paragraphs it read', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({ ready: true })
  const post = vi.spyOn(api, 'post').mockResolvedValue({ answer: '90 days.', partial: true, passages: [{ page: 4, text: 'Ninety days notice.' }] })
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/portal/assistant', name: 'portal-assistant', component: Assistant }] })
  await router.push('/portal/assistant?file=ann/contract.pdf')
  const w = mount(Assistant, { global: { plugins: [router] } })
  await flushPromises()
  expect(w.text()).toContain('contract.pdf')
  await ask(w, 'Notice?')
  expect(post).toHaveBeenCalledWith('/portal/ai/file-ask', { path: 'ann/contract.pdf', question: 'Notice?', history: [] })
  expect(w.text()).toContain('Page 4')
  expect(w.text()).toContain('Ninety days notice.')
})

it('offers a contact card in the chat and saves it there', async () => {
  vi.spyOn(api, 'get').mockImplementation(async (path: string) => (path === '/portal/contacts' ? { available: true, contacts: [] } : { ready: true, contacts: true }))
  const offer = { name: 'Sara', phones: ['403 555 0100'], emails: [], book: 'personal' }
  const post = vi.spyOn(api, 'post').mockImplementation(async (path: string) => (path === '/portal/contacts' ? { id: '1' } : { contact: offer, request: 'add Sara 403 555 0100' }))
  const w = mount(Assistant, { global: { ...global, plugins: [createPinia()] } })
  await flushPromises()
  await ask(w, 'add Sara 403 555 0100')
  expect(post).toHaveBeenCalledTimes(1) // nothing is saved until the button
  await w.get('.contact form').trigger('submit')
  await flushPromises()
  expect(post).toHaveBeenLastCalledWith('/portal/contacts', { book: 'personal', name: 'Sara', organization: '', title: '', phones: [{ label: 'mobile', value: '403 555 0100' }], emails: [], notes: '' })
  expect(w.text()).toContain('Saved to My contacts')
})

it('offers an event card and saves what was corrected on it', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({ ready: true, calendar: true })
  const offer = { kind: 'event', title: 'Meeting with Sara', date: '2027-01-01', start: '15:00', end: '16:00', book: 'personal' }
  const post = vi.spyOn(api, 'post').mockImplementation(async (path: string) => (path === '/portal/ai/ask' ? { plan: offer, request: 'meeting' } : { uid: '1' }))
  const w = mount(Assistant, { global: { ...global, plugins: [createPinia()] } })
  await flushPromises()
  await ask(w, 'meeting with Sara Friday at 3pm')
  expect(post).toHaveBeenCalledTimes(1) // nothing is saved until the button
  await w.get('input[name="start"]').setValue('17:00')
  await w.get('.plan form').trigger('submit')
  await flushPromises()
  expect(post).toHaveBeenLastCalledWith('/portal/calendar/events', expect.objectContaining({ calendar: 'personal', title: 'Meeting with Sara', all_day: false, start: new Date('2027-01-01T17:00').toISOString(), end: new Date('2027-01-01T18:00').toISOString() }))
  expect(w.text()).toContain('Saved to My calendar')
})

it('saves a task on a new board when the person has none', async () => {
  vi.spyOn(api, 'get').mockImplementation(async (path: string) => {
    if (path === '/portal/ai/status') return { ready: true, tasks: true }
    if (path === '/portal/tasks/boards') return []
    if (path === '/portal/tasks/boards/7') return { columns: [{ id: 3 }], members: [] }
    return { rev: 0, description: '' }
  })
  const offer = { kind: 'task', title: 'Order toner', date: '2026-12-28', book: 'personal' }
  const post = vi.spyOn(api, 'post').mockImplementation(async (path: string) => {
    if (path === '/portal/ai/ask') return { plan: offer, request: 'remind me' }
    return { id: path.endsWith('/cards') ? 9 : 7 }
  })
  const patch = vi.spyOn(api, 'patch').mockResolvedValue({})
  const w = mount(Assistant, { global: { ...global, plugins: [createPinia()] } })
  await flushPromises()
  await ask(w, 'remind me to order toner tomorrow')
  await w.get('.plan form').trigger('submit')
  await flushPromises()
  expect(post).toHaveBeenLastCalledWith('/portal/tasks/boards/7/cards', { column_id: 3, title: 'Order toner' })
  expect(patch).toHaveBeenCalledWith('/portal/tasks/cards/9', expect.objectContaining({ title: 'Order toner', due: '2026-12-28' }))
  expect(w.text()).toContain('Saved to My tasks')
})

it('offers the recommended model and refuses one that does not fit', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    hardware: { memory_gb: 15.4, threads: 8, free_disk_gb: 90, avx2: true },
    models: [
      { id: 'light', tag: 'a', download_gb: 2.7, needs_gb: 4, downloaded: false },
      { id: 'standard', tag: 'b', download_gb: 3.4, needs_gb: 6, downloaded: false },
      { id: 'better', tag: 'c', download_gb: 6.6, needs_gb: 11, downloaded: false, unfit: 'memory' },
    ],
    chosen: '', recommended: 'standard', state: 'none', progress: 0,
  })
  const put = vi.spyOn(api, 'put').mockResolvedValue(undefined)
  const w = mount(AiAssistant, { global })
  await flushPromises()
  const radios = w.findAll<HTMLInputElement>('input[type="radio"]')
  expect(radios.map((r) => [r.element.checked, r.element.disabled])).toEqual([[false, false], [true, false], [false, true]])
  await w.get('form').trigger('submit')
  await flushPromises()
  expect(put).toHaveBeenCalledWith('/ai/model', { model: 'standard' })
  w.unmount()
})

it('shows nothing for a transcript when the assistant is not there', async () => {
  vi.spyOn(api, 'get').mockRejectedValue(new ApiError(404, ''))
  const w = mount(TranscriptSummary, { props: { path: '/portal/ai/summaries/1' }, global })
  await flushPromises()
  expect(w.find('section').exists()).toBe(false)
})

it('asks for a summary and then shows it as a draft', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({ status: 'none', summary: '', ready: true })
  const post = vi.spyOn(api, 'post').mockResolvedValue({ status: 'done', summary: 'We move in March.', ready: true })
  const w = mount(TranscriptSummary, { props: { path: '/portal/ai/summaries/1' }, global })
  await flushPromises()
  await w.get('button').trigger('click')
  await flushPromises()
  expect(post).toHaveBeenCalledWith('/portal/ai/summaries/1')
  expect(w.text()).toContain('We move in March.')
  expect(w.text()).toContain('Check it')
})

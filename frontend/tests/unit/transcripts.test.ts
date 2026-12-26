import { afterEach, expect, it, vi } from 'vitest'
import { flushPromises, mount, RouterLinkStub } from '@vue/test-utils'
import { api, ApiError } from '../../src/api/client'
import { transcriptPath } from '../../src/transcripts'
import Transcripts from '../../src/views/Transcripts.vue'

afterEach(() => vi.restoreAllMocks())

const meeting = { id: 3, started_at: '2026-12-26T15:00:00Z', status: 'done', kind: 'group', conversation: 'payroll', speakers: ['Ann', 'Ben'] }
const open = async (props: { admin?: boolean; id?: string }) => {
  const w = mount(Transcripts, { props, global: { stubs: { RouterLink: RouterLinkStub } } })
  await flushPromises()
  return w
}

it('knows a transcript link in a chat message, and nothing that only looks like one', () => {
  expect(transcriptPath('/portal/transcripts/12')).toBe('/portal/transcripts/12')
  for (const other of ['/portal/transcripts/', '/portal/transcripts/1/../x', 'see /portal/transcripts/1', '//evil/portal/transcripts/1']) {
    expect(transcriptPath(other)).toBeNull()
  }
})

it('shows who said what, with the time into the call', async () => {
  const get = vi.spyOn(api, 'get').mockResolvedValue({ ...meeting, lines: [{ start_ms: 4000, speaker: 'Ann', text: 'Payroll is due.' }, { start_ms: 3725000, speaker: 'Ben', text: 'Done.' }] })
  const w = await open({ id: '3' })
  expect(get).toHaveBeenCalledWith('/portal/transcripts/3')
  const rows = w.findAll('.lines li').map((l) => l.findAll('span.at, strong, span[dir]').map((c) => c.text()))
  expect(rows).toEqual([['0:04', 'Ann', 'Payroll is due.'], ['1:02:05', 'Ben', 'Done.']])
})

it('says when the text is not ready yet', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({ ...meeting, status: 'queued' })
  expect((await open({ id: '3' })).text()).toContain('still being written')
})

it('lists the calls, and explains a missing one', async () => {
  const get = vi.spyOn(api, 'get').mockResolvedValueOnce({ transcripts: [meeting] })
  const list = await open({})
  expect(get).toHaveBeenCalledWith('/portal/transcripts/list')
  expect(list.text()).toContain('payroll')
  expect(list.findComponent(RouterLinkStub).props('to')).toBe('/portal/transcripts/3')

  get.mockRejectedValue(new ApiError(404, ''))
  expect((await open({ id: '9' })).get('[role="alert"]').text()).toContain('not available')
})

it('lets the admin delete, and keeps a group call unreadable to them', async () => {
  const get = vi.spyOn(api, 'get').mockResolvedValue({ transcripts: [meeting] })
  const del = vi.spyOn(api, 'delete').mockResolvedValue(undefined)
  vi.spyOn(window, 'confirm').mockReturnValue(true)
  const w = await open({ admin: true })
  expect(get).toHaveBeenCalledWith('/transcripts/list')
  expect(w.findComponent(RouterLinkStub).exists()).toBe(false)
  await w.findAll('button').find((b) => b.text() === 'Delete')!.trigger('click')
  await flushPromises()
  expect(del).toHaveBeenCalledWith('/transcripts/3')
})

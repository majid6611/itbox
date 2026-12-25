import { beforeEach, afterEach, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { api, ApiError } from '../../src/api/client'
import { useFilesStore, itemPath, editable } from '../../src/stores/files'

beforeEach(() => setActivePinia(createPinia()))
afterEach(() => vi.restoreAllMocks())

const file = (name: string) => new File(['x'], name)

it('open builds the right query and fills items', async () => {
  const get = vi.spyOn(api, 'get').mockResolvedValue({ items: [{ name: 'a.txt', dir: false, size: 3 }] })
  const s = useFilesStore()
  await s.open('alice/docs')
  expect(get).toHaveBeenCalledWith('/portal/files?path=alice%2Fdocs')
  expect(s.path).toBe('alice/docs')
  expect(s.items).toEqual([{ name: 'a.txt', dir: false, size: 3 }])
  expect(s.error).toBe('')
})

it('names with # ? % & survive the query string', async () => {
  const get = vi.spyOn(api, 'get').mockResolvedValue({ items: [] })
  const s = useFilesStore()
  await s.open('alice/R&D #1 100%?')
  expect(get).toHaveBeenCalledWith('/portal/files?path=alice%2FR%26D%20%231%20100%25%3F')
  vi.spyOn(api, 'putFile').mockResolvedValue({ name: 'x' })
  await s.upload([file('R&D #1 100%?.txt')])
  expect(api.putFile).toHaveBeenCalledWith('alice/R&D #1 100%?', 'R&D #1 100%?.txt', expect.any(File))
})

it('search ignores a slower earlier response', async () => {
  let first!: (v: unknown) => void
  vi.spyOn(api, 'get')
    .mockReturnValueOnce(new Promise((r) => (first = r)))
    .mockResolvedValueOnce({ results: [{ name: 'alice/abc.txt', dir: false, size: 1 }], partial: false })
  const s = useFilesStore()
  const slow = s.search('a')
  await s.search('ab')
  first({ results: [{ name: 'alice/OLD.txt', dir: false, size: 1 }], partial: true })
  await slow
  expect(s.results?.map((r) => r.name)).toEqual(['alice/abc.txt'])
  expect(s.partial).toBe(false)
})

it('search with empty text clears results without calling the server', async () => {
  const get = vi.spyOn(api, 'get').mockResolvedValue({ results: [{ name: 'x', dir: false, size: 1 }], partial: true })
  const s = useFilesStore()
  await s.search('x')
  expect(s.results).not.toBeNull()
  get.mockClear()
  await s.search('   ')
  expect(s.results).toBeNull()
  expect(get).not.toHaveBeenCalled()
})

it('upload sends one PUT per file, reports a failure by name and still sends the rest', async () => {
  const put = vi
    .spyOn(api, 'putFile')
    .mockResolvedValueOnce({ name: 'a.txt' })
    .mockRejectedValueOnce(new ApiError(413, JSON.stringify({ detail: 'That file is too big to upload here.' })))
    .mockResolvedValueOnce({ name: 'c (2).txt' })
  const get = vi.spyOn(api, 'get').mockResolvedValue({ items: [] })
  const s = useFilesStore()
  s.path = 'alice'
  await s.upload([file('a.txt'), file('b.txt'), file('c.txt')])
  expect(put).toHaveBeenCalledTimes(3)
  expect(s.error).toContain('b.txt')
  expect(s.error).toContain('too big')
  expect(get).toHaveBeenCalledWith('/portal/files?path=alice') // list refreshed afterwards
  expect(s.uploading).toBe(false)
})

it('new folder, rename and delete post the right bodies and refresh the list', async () => {
  const post = vi.spyOn(api, 'post').mockResolvedValue({ success: true })
  const get = vi.spyOn(api, 'get').mockResolvedValue({ items: [] })
  const s = useFilesStore()
  s.path = 'alice'
  await s.newFolder('2026 plans')
  expect(post).toHaveBeenLastCalledWith('/portal/files/folder', { path: 'alice', name: '2026 plans' })
  await s.rename({ name: 'a.txt', dir: false, size: 1 }, 'b.txt')
  expect(post).toHaveBeenLastCalledWith('/portal/files/rename', { path: 'alice/a.txt', name: 'b.txt' })
  await s.remove({ name: 'b.txt', dir: false, size: 1 })
  expect(post).toHaveBeenLastCalledWith('/portal/files/delete', { path: 'alice/b.txt' })
  expect(get).toHaveBeenCalledTimes(3)
})

it('restore posts the id and reloads the trash', async () => {
  const post = vi.spyOn(api, 'post').mockResolvedValue({ path: 'alice/a.txt' })
  const get = vi.spyOn(api, 'get').mockResolvedValue({ items: [] })
  const s = useFilesStore()
  const to = await s.restore('1797422400-ab12')
  expect(post).toHaveBeenCalledWith('/portal/files/trash/restore', { id: '1797422400-ab12' })
  expect(get).toHaveBeenCalledWith('/portal/files/trash')
  expect(to).toBe('alice/a.txt')
})

it('a 503 shows the file-share-not-available sentence and keeps what was on screen', async () => {
  const get = vi.spyOn(api, 'get')
  get.mockResolvedValueOnce({ items: [{ name: 'a.txt', dir: false, size: 1 }] })
  const s = useFilesStore()
  await s.open('alice')
  get.mockRejectedValueOnce(new ApiError(503, JSON.stringify({ detail: "The file share isn't available right now." })))
  await s.open('alice/docs')
  expect(s.error).toBe("The file share isn't available right now.")
  expect(s.items).toHaveLength(1)
  expect(s.path).toBe('alice')
})

it('a failure with no sentence from the server gets a plain one', async () => {
  vi.spyOn(api, 'get').mockRejectedValue(new TypeError('network down'))
  const s = useFilesStore()
  await s.open('')
  expect(s.error).toBe("Couldn't reach the file share. Check your connection and try again.")
})

it('itemPath joins folder and name, and uses the full path for search results', () => {
  expect(itemPath('', { name: 'alice', dir: true, size: 0 }, false)).toBe('alice')
  expect(itemPath('alice/docs', { name: 'a b.txt', dir: false, size: 0 }, false)).toBe('alice/docs/a b.txt')
  expect(itemPath('alice', { name: 'shared/x.txt', dir: false, size: 0 }, true)).toBe('shared/x.txt')
})

it('uploading a folder makes its folders first (parents before children) and sends each file into its own folder', async () => {
  const calls: string[] = []
  vi.spyOn(api, 'post').mockImplementation(async (p: string, b?: unknown) => {
    const body = b as { path: string; name: string }
    calls.push(`mkdir ${body.path}/${body.name}`)
    return { success: true }
  })
  vi.spyOn(api, 'putFile').mockImplementation(async (folder: string, name: string) => {
    calls.push(`put ${folder}/${name}`)
    return { name }
  })
  vi.spyOn(api, 'get').mockResolvedValue({ items: [] })
  const s = useFilesStore()
  s.path = 'alice'
  await s.uploadItems([
    { file: file('x.jpg'), dir: 'Photos/2026' },
    { file: file('1.jpg'), dir: 'Photos' },
    { file: file('loose.txt'), dir: '' },
  ], ['Empty'])
  expect(calls).toEqual([
    'mkdir alice/Empty',
    'mkdir alice/Photos',
    'mkdir alice/Photos/2026',
    'put alice/Photos/2026/x.jpg',
    'put alice/Photos/1.jpg',
    'put alice/loose.txt',
  ])
})

it('a folder that already exists is fine, and the progress counts files as they finish', async () => {
  vi.spyOn(api, 'post').mockRejectedValue(new ApiError(409, JSON.stringify({ detail: 'exists' })))
  const seen: string[] = []
  const s = useFilesStore()
  vi.spyOn(api, 'putFile').mockImplementation(async (_f: string, name: string) => {
    seen.push(`${s.progress.done}/${s.progress.total} ${s.progress.current}`)
    return { name }
  })
  vi.spyOn(api, 'get').mockResolvedValue({ items: [] })
  s.path = 'alice'
  await s.uploadItems([{ file: file('a.txt'), dir: 'D' }, { file: file('b.txt'), dir: 'D' }], [])
  expect(seen).toEqual(['0/2 a.txt', '1/2 b.txt'])
  expect(s.error).toBe('')
  expect(s.progress.total).toBe(0) // cleared afterwards
})

it('files inside a folder that could not be made are reported, not silently dropped', async () => {
  vi.spyOn(api, 'post').mockRejectedValue(new ApiError(500, JSON.stringify({ detail: 'disk full' })))
  const put = vi.spyOn(api, 'putFile').mockResolvedValue({ name: 'x' })
  vi.spyOn(api, 'get').mockResolvedValue({ items: [] })
  const s = useFilesStore()
  s.path = 'alice'
  await s.uploadItems([{ file: file('a.txt'), dir: 'D' }, { file: file('b.txt'), dir: '' }], [])
  expect(put).toHaveBeenCalledTimes(1) // only b.txt
  expect(s.error).toContain('a.txt')
  expect(s.error).toContain('D')
})

it('only Word, Excel and PowerPoint files are editable', () => {
  for (const n of ['A.DOCX', 'b.xlsx', 'c.Pptx']) expect(editable(n)).toBe(true)
  for (const n of ['a.doc', 'a.pdf', 'docx', 'a.docx.zip']) expect(editable(n)).toBe(false)
})

it('newDocument creates in the open folder and returns the new path', async () => {
  const post = vi.spyOn(api, 'post').mockResolvedValue({ path: 'alice/docs/Plan.docx' })
  const s = useFilesStore()
  s.path = 'alice/docs'
  expect(await s.newDocument('docx', 'Plan')).toBe('alice/docs/Plan.docx')
  expect(post).toHaveBeenCalledWith('/portal/office/new', { path: 'alice/docs', kind: 'docx', name: 'Plan' })
})

it('newDocument reports a failure and returns null', async () => {
  vi.spyOn(api, 'post').mockRejectedValue(new ApiError(503, 'The editor is off'))
  const s = useFilesStore()
  expect(await s.newDocument('xlsx', 'x')).toBeNull()
  expect(s.error).not.toBe('')
})

import { beforeEach, afterEach, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { api, ApiError } from '../../src/api/client'
import { useFilesStore, itemPath } from '../../src/stores/files'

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

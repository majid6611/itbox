import { expect, it } from 'vitest'
import { foldersNeeded, itemsFromDrop, itemsFromFileList, MAX_FILES } from '../../src/utils/dropEntries'

const file = (name: string) => new File(['x'], name)
const fileEntry = (name: string) => ({ isFile: true, isDirectory: false, name, file: (ok: (f: File) => void) => ok(file(name)) })
// readEntries hands back at most a few at a time, then an empty list — like the browser.
const dirEntry = (name: string, kids: unknown[], page = 2) => ({
  isFile: false,
  isDirectory: true,
  name,
  createReader: () => {
    let at = 0
    return { readEntries: (ok: (e: unknown[]) => void) => { const out = kids.slice(at, at + page); at += page; ok(out) } }
  },
})
const dt = (entries: unknown[], files: File[] = []) =>
  ({ items: entries.map((e) => ({ kind: 'file', webkitGetAsEntry: () => e })), files }) as unknown as DataTransfer

it('plain dropped files have no folder', async () => {
  const r = await itemsFromDrop(dt([fileEntry('a.txt'), fileEntry('b.txt')]))
  expect(r.items.map((i) => [i.file.name, i.dir])).toEqual([['a.txt', ''], ['b.txt', '']])
})

it('a dropped folder is walked, including every page of its listing', async () => {
  const tree = dirEntry('Photos', [fileEntry('1.jpg'), fileEntry('2.jpg'), fileEntry('3.jpg'), dirEntry('2026', [fileEntry('x.jpg')])])
  const r = await itemsFromDrop(dt([tree, fileEntry('loose.txt')]))
  expect(r.items.map((i) => `${i.dir}|${i.file.name}`).sort()).toEqual(['Photos/2026|x.jpg', 'Photos|1.jpg', 'Photos|2.jpg', 'Photos|3.jpg', '|loose.txt'])
  expect(foldersNeeded(r.items)).toEqual(['Photos', 'Photos/2026'])
})

it('an empty folder still gets made', async () => {
  const r = await itemsFromDrop(dt([dirEntry('Empty', [])]))
  expect(r.items).toEqual([])
  expect(r.folders).toEqual(['Empty'])
})

it('stops at the file limit and says so', async () => {
  const many = Array.from({ length: MAX_FILES + 5 }, (_, i) => fileEntry(`f${i}.txt`))
  const r = await itemsFromDrop(dt([dirEntry('Big', many, 500)]))
  expect(r.items).toHaveLength(MAX_FILES)
  expect(r.truncated).toBe(true)
})

it('falls back to the plain file list when the browser has no entry API', async () => {
  const noEntries = { items: [{ kind: 'file', webkitGetAsEntry: undefined }], files: [file('a.txt')] } as unknown as DataTransfer
  const r = await itemsFromDrop(noEntries)
  expect(r.items.map((i) => i.file.name)).toEqual(['a.txt'])
})

it('a folder chosen with the picker keeps its structure', () => {
  const f = file('a.txt')
  Object.defineProperty(f, 'webkitRelativePath', { value: 'Docs/sub/a.txt' })
  const g = file('b.txt')
  expect(itemsFromFileList([f, g]).map((i) => [i.file.name, i.dir])).toEqual([['a.txt', 'Docs/sub'], ['b.txt', '']])
})

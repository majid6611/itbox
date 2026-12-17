// Turning what was dropped (files and folders) or picked into a flat list of
// files, each with the folder it belongs in, so folders keep their structure.

export interface UploadItem {
  file: File
  dir: string // '' or 'Photos/2026' — relative to the folder being uploaded into
}

// A drop of a huge tree would take forever and fill the disk; stop somewhere sane.
export const MAX_FILES = 1000

interface FsEntry {
  isFile: boolean
  isDirectory: boolean
  name: string
  file?: (ok: (f: File) => void, fail: (e: unknown) => void) => void
  createReader?: () => { readEntries: (ok: (e: FsEntry[]) => void, fail: (e: unknown) => void) => void }
}

export interface Dropped {
  items: UploadItem[]
  folders: string[] // folders to make even if they hold no files
  truncated: boolean
}

export async function itemsFromDrop(dt: DataTransfer): Promise<Dropped> {
  const out: Dropped = { items: [], folders: [], truncated: false }
  const entries: FsEntry[] = []
  for (const it of Array.from(dt.items ?? [])) {
    if (it.kind !== 'file') continue
    const entry = typeof it.webkitGetAsEntry === 'function' ? (it.webkitGetAsEntry() as unknown as FsEntry | null) : null
    if (entry) entries.push(entry)
  }
  // No entry support (or nothing usable): the plain list still works for files.
  if (!entries.length) {
    for (const file of Array.from(dt.files ?? [])) out.items.push({ file, dir: '' })
    return out
  }
  for (const e of entries) await walk(e, '', out)
  return out
}

async function walk(entry: FsEntry, dir: string, out: Dropped): Promise<void> {
  if (out.items.length >= MAX_FILES) {
    out.truncated = true
    return
  }
  if (entry.isFile && entry.file) {
    const file = await new Promise<File>((ok, fail) => entry.file!(ok, fail))
    out.items.push({ file, dir })
  } else if (entry.isDirectory && entry.createReader) {
    const here = dir ? `${dir}/${entry.name}` : entry.name
    out.folders.push(here)
    const reader = entry.createReader()
    for (;;) {
      const batch = await new Promise<FsEntry[]>((ok, fail) => reader.readEntries(ok, fail))
      if (!batch.length) break
      for (const child of batch) await walk(child, here, out)
    }
  }
}

// Files from a "choose a folder" picker carry their path in webkitRelativePath.
export function itemsFromFileList(files: File[]): UploadItem[] {
  return files.map((file) => {
    const rel = (file as File & { webkitRelativePath?: string }).webkitRelativePath || ''
    const i = rel.lastIndexOf('/')
    return { file, dir: i < 0 ? '' : rel.slice(0, i) }
  })
}

// Every folder that has to exist, parents before children.
export function foldersNeeded(items: UploadItem[], extra: string[] = []): string[] {
  const all = new Set<string>()
  for (const d of [...items.map((i) => i.dir), ...extra]) {
    const parts = d.split('/').filter(Boolean)
    for (let n = 1; n <= parts.length; n++) all.add(parts.slice(0, n).join('/'))
  }
  return [...all].sort((a, b) => a.split('/').length - b.split('/').length || a.localeCompare(b))
}

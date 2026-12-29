import { t } from '../i18n'
import { defineStore } from 'pinia'
import { api, ApiError, errorText } from '../api/client'
import { foldersNeeded, type UploadItem } from '../utils/dropEntries'

// One row in the web file browser. `label` is only set for the three top-level
// folders (My files, the team folder, Shared); in search results `name` is the
// full path from the top.
export interface FileItem {
  name: string
  label?: string
  dir: boolean
  size: number
  modified?: string
}

export interface TrashEntry {
  id: string
  name: string
  dir: boolean
  size: number
  deleted: string
  from: string
}

const unreachable = () => t('files.shareUnreachable')

// The path to send for a row: a search result already carries its full path.
export function itemPath(folder: string, item: FileItem, fromSearch: boolean): string {
  if (fromSearch || !folder) return item.name
  return `${folder}/${item.name}`
}

// What the Office module's editor can open.
export type DocumentKind = 'docx' | 'xlsx' | 'pptx'
export const editable = (name: string) => /\.(docx|xlsx|pptx)$/i.test(name)

// Old formats it can read: converted to a new copy first.
export const convertible = (name: string) => /\.(doc|xls|ppt)$/i.test(name)

const q = (p: string) => encodeURIComponent(p)

export const useFilesStore = defineStore('files', {
  state: () => ({
    path: '', // '' is the top: My files, the team folder, Shared
    items: [] as FileItem[],
    labels: {} as Record<string, string>, // top-level folder name -> what to call it
    results: null as FileItem[] | null, // non-null while a search is showing
    partial: false,
    trash: [] as TrashEntry[],
    loading: false,
    uploading: false,
    progress: { done: 0, total: 0, current: '' },
    error: '',
    searchSeq: 0,
  }),
  actions: {
    fail(e: unknown) {
      this.error = errorText(e, unreachable())
    },
    async open(path: string) {
      this.loading = true
      this.error = ''
      try {
        const res = await api.get<{ items: FileItem[] }>(`/portal/files?path=${q(path)}`)
        this.items = res.items ?? []
        this.path = path
        this.results = null
        if (path === '') {
          this.labels = Object.fromEntries(this.items.map((i) => [i.name, i.label ?? i.name]))
        }
      } catch (e) {
        this.fail(e)
      } finally {
        this.loading = false
      }
    },
    async refresh() {
      await this.open(this.path)
    },
    async search(text: string) {
      const seq = ++this.searchSeq
      if (text.trim() === '') {
        this.results = null
        this.partial = false
        return
      }
      try {
        const res = await api.get<{ results: FileItem[]; partial: boolean }>(`/portal/files/search?q=${q(text.trim())}`)
        if (seq !== this.searchSeq) return // a newer search started; this answer is stale
        this.results = res.results ?? []
        this.partial = res.partial
        this.error = ''
      } catch (e) {
        if (seq === this.searchSeq) this.fail(e)
      }
    },
    async upload(files: File[]) {
      await this.uploadItems(files.map((file) => ({ file, dir: '' })))
    },
    // Uploads files (each into its own sub-folder of the open folder), making the
    // folders first. One failure never stops the rest; every failure is named.
    async uploadItems(items: UploadItem[], extraFolders: string[] = []) {
      this.uploading = true
      this.error = ''
      const failed: string[] = []
      const base = this.path
      const broken = new Set<string>() // folders that could not be made
      const total = items.length
      try {
        for (const dir of foldersNeeded(items, extraFolders)) {
          const i = dir.lastIndexOf('/')
          const parent = i < 0 ? base : `${base}/${dir.slice(0, i)}`
          try {
            await api.post('/portal/files/folder', { path: parent, name: dir.slice(i + 1) })
          } catch (e) {
            // "already there" is fine — dropping into an existing folder merges.
            if (!(e instanceof ApiError && e.status === 409)) {
              broken.add(dir)
              failed.push(t('files.folderFailed', { name: dir, reason: errorText(e, t('files.couldNotCreate')) }))
            }
          }
        }
        let done = 0
        for (const { file, dir } of items) {
          this.progress = { done, total, current: file.name }
          const label = dir ? `${dir}/${file.name}` : file.name
          if ([...broken].some((b) => dir === b || dir.startsWith(b + '/'))) {
            failed.push(t('files.parentFailed', { name: label }))
          } else {
            try {
              await api.putFile(dir ? `${base}/${dir}` : base, file.name, file)
            } catch (e) {
              failed.push(`${label}: ${errorText(e, t('files.couldNotUpload'))}`)
            }
          }
          done++
        }
      } finally {
        this.uploading = false
        this.progress = { done: 0, total: 0, current: '' }
      }
      await this.open(base)
      if (failed.length) this.error = t('files.notUploaded', { list: failed.join(' ') })
    },
    // Makes a blank document in the open folder; returns its path, or null.
    async newDocument(kind: DocumentKind, name: string): Promise<string | null> {
      this.error = ''
      try {
        const res = await api.post<{ path: string }>('/portal/office/new', { path: this.path, kind, name })
        return res.path
      } catch (e) {
        this.fail(e)
        return null
      }
    },
    // Makes an editable copy of an old Office file; returns its path, or null.
    async convert(path: string): Promise<string | null> {
      this.error = ''
      try {
        const res = await api.post<{ path: string }>('/portal/office/convert', { path })
        return res.path
      } catch (e) {
        this.fail(e)
        return null
      }
    },
    async newFolder(name: string) {
      await this.change(() => api.post('/portal/files/folder', { path: this.path, name }))
    },
    async rename(item: FileItem, name: string) {
      const path = itemPath(this.path, item, this.results !== null)
      await this.change(() => api.post('/portal/files/rename', { path, name }))
    },
    async remove(item: FileItem) {
      const path = itemPath(this.path, item, this.results !== null)
      await this.change(() => api.post('/portal/files/delete', { path }))
    },
    // Runs a change, then shows the folder again (or the error, leaving the list as it was).
    async change(run: () => Promise<unknown>) {
      this.error = ''
      try {
        await run()
      } catch (e) {
        this.fail(e)
        return
      }
      const searching = this.results !== null
      await this.open(this.path)
      if (searching) this.results = null
    },
    async loadTrash() {
      this.error = ''
      try {
        const res = await api.get<{ items: TrashEntry[] }>('/portal/files/trash')
        this.trash = res.items ?? []
      } catch (e) {
        this.fail(e)
      }
    },
    async restore(id: string): Promise<string> {
      this.error = ''
      try {
        const res = await api.post<{ path: string }>('/portal/files/trash/restore', { id })
        await this.loadTrash()
        return res.path
      } catch (e) {
        this.fail(e)
        return ''
      }
    },
  },
})

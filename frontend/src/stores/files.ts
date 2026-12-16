import { defineStore } from 'pinia'
import { api, errorText } from '../api/client'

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

const UNREACHABLE = "Couldn't reach the file share. Check your connection and try again."

// The path to send for a row: a search result already carries its full path.
export function itemPath(folder: string, item: FileItem, fromSearch: boolean): string {
  if (fromSearch || !folder) return item.name
  return `${folder}/${item.name}`
}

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
    error: '',
    searchSeq: 0,
  }),
  actions: {
    fail(e: unknown) {
      this.error = errorText(e, UNREACHABLE)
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
      this.uploading = true
      this.error = ''
      const failed: string[] = []
      try {
        for (const f of files) {
          try {
            await api.putFile(this.path, f.name, f)
          } catch (e) {
            failed.push(`${f.name}: ${errorText(e, 'could not be uploaded')}`)
          }
        }
      } finally {
        this.uploading = false
      }
      const folder = this.path
      await this.open(folder)
      if (failed.length) this.error = `Not uploaded — ${failed.join(' ')}`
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

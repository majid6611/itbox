import { defineStore } from 'pinia'
import { api } from '../api/client'
import type { Asset } from '../api/types'

export type AssetInput = Omit<Asset, 'id' | 'warranty'>

export const useAssetsStore = defineStore('assets', {
  state: () => ({
    assets: [] as Asset[],
    loading: false,
    loaded: false,
  }),
  getters: {
    expired: (s) => s.assets.filter((a) => a.warranty === 'expired').length,
    soon: (s) => s.assets.filter((a) => a.warranty === 'soon').length,
  },
  actions: {
    async fetchAll() {
      this.loading = true
      try {
        const res = await api.get<{ assets: Asset[] }>('/assets/items')
        this.assets = res.assets ?? []
        this.loaded = true
      } finally {
        this.loading = false
      }
    },
    async create(input: AssetInput) {
      await api.post('/assets/items', input)
    },
    async update(id: number, input: AssetInput) {
      await api.put(`/assets/items/${id}`, input)
    },
    async remove(id: number) {
      await api.delete(`/assets/items/${id}`)
    },
  },
})

// What the search box matches: anything written on the row.
export function matchesAsset(a: Asset, query: string): boolean {
  const q = query.trim().toLowerCase()
  if (!q) return true
  return [a.name, a.kind, a.assigned_to, a.serial, a.notes].join('\n').toLowerCase().includes(q)
}

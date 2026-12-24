import { t, tn } from '../i18n'
import { defineStore } from 'pinia'
import { api } from '../api/client'
import type { DeviceScanner, NetworkDevice } from '../api/types'

export const useDevicesStore = defineStore('devices', {
  state: () => ({
    devices: [] as NetworkDevice[],
    scanner: { ok: false, at: '', subnet: '' } as DeviceScanner,
    loaded: false,
  }),
  getters: {
    fresh: (s) => s.devices.filter((d) => !d.approved).length,
    online: (s) => s.devices.filter((d) => d.online).length,
  },
  actions: {
    async fetchAll() {
      const res = await api.get<{ devices: NetworkDevice[]; scanner: DeviceScanner }>('/devices/items')
      this.devices = res.devices ?? []
      this.scanner = res.scanner
      this.loaded = true
    },
    async approve(id: number, name: string) {
      await api.put(`/devices/items/${id}`, { name, approved: true })
    },
    async rename(id: number, name: string, approved: boolean) {
      await api.put(`/devices/items/${id}`, { name, approved })
    },
    async forget(id: number) {
      await api.delete(`/devices/items/${id}`)
    },
  },
})

// What the search box matches: anything written on the row.
export function matchesDevice(d: NetworkDevice, query: string): boolean {
  const q = query.trim().toLowerCase()
  if (!q) return true
  return [d.name, d.vendor, d.ip, d.mac].join('\n').toLowerCase().includes(q)
}

// "just now", "5 minutes ago", "3 hours ago", "2 days ago".
export function ago(iso: string, now = Date.now()): string {
  const at = Date.parse(iso)
  if (Number.isNaN(at)) return '—'
  const mins = Math.max(0, Math.floor((now - at) / 60000))
  if (mins < 2) return t('time.justNow')
  if (mins < 60) return tn('time.minutes', mins)
  const hours = Math.floor(mins / 60)
  if (hours < 48) return tn('time.hours', hours)
  return tn('time.days', Math.floor(hours / 24))
}

// What to show where there is no name: the maker if known, otherwise a hint.
export function deviceTitle(d: NetworkDevice): string {
  if (d.name) return d.name
  if (d.vendor) return d.vendor
  return d.private_mac ? t('devices.privatePhone') : t('devices.unknown')
}

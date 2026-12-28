import { t } from '../i18n'
import { defineStore } from 'pinia'
import { api } from '../api/client'
import type {
  CheckUpdatesResponse,
  Manifest,
  ModuleFit,
  ModuleLink,
  ModuleStatus,
  ModulesResponse,
  ModuleUpdate,
} from '../api/types'

const POLL_INTERVAL_MS = 3000

let pollTimer: ReturnType<typeof setTimeout> | undefined

export const useModulesStore = defineStore('modules', {
  state: () => ({
    catalog: [] as Manifest[],
    statuses: {} as Record<string, ModuleStatus>,
    links: {} as Record<string, ModuleLink[]>,
    updates: {} as Record<string, ModuleUpdate>,
    fit: {} as Record<string, ModuleFit>,
    loading: false,
    loadFailed: false,
    checkingUpdates: false,
    updateCheckError: '',
  }),
  actions: {
    async fetchAll() {
      this.loading = true
      try {
        const res = await api.get<ModulesResponse>('/modules')
        this.catalog = res.catalog
        this.statuses = Object.fromEntries(res.statuses.map((s) => [s.module_id, s]))
        this.links = res.links
        this.updates = res.updates
        this.fit = res.fit ?? {}
        this.loadFailed = false
      } catch (e) {
        this.loadFailed = true
        throw e
      } finally {
        this.loading = false
        this.ensurePolling()
      }
    },
    // Schedule after completion so slow requests never overlap with the next poll.
    ensurePolling() {
      clearTimeout(pollTimer)
      if (Object.values(this.statuses).some(s => s.status === 'installing') ||
          Object.values(this.updates).some(u => u.status === 'updating')) {
        pollTimer = setTimeout(() => this.refreshStatus(), POLL_INTERVAL_MS)
      }
    },
    async refreshStatus() {
      // The action succeeded. A failed status read is shown separately via loadFailed.
      await this.fetchAll().catch(() => {})
    },
    async install(id: string, config: Record<string, string>, server = 0) {
      await api.post(`/modules/${id}/install${server ? `?server=${server}` : ''}`, config)
      await this.refreshStatus()
    },
    async enable(id: string) {
      await api.post(`/modules/${id}/enable`)
      await this.refreshStatus()
    },
    async disable(id: string) {
      await api.post(`/modules/${id}/disable`)
      await this.refreshStatus()
    },
    async uninstall(id: string) {
      await api.delete(`/modules/${id}`)
      await this.refreshStatus()
    },
    async setVisibility(id: string, visibility: 'public' | 'private') {
      await api.post(`/modules/${id}/visibility`, { visibility })
      await this.refreshStatus()
    },
    async checkForUpdates() {
      this.checkingUpdates = true
      this.updateCheckError = ''
      try {
        const res = await api.post<CheckUpdatesResponse>('/modules/check-updates')
        this.updates = Object.fromEntries(res.updates.map((u) => [u.module_id, u]))
        // A brand-new module's files aren't reflected in the catalog we
        // already loaded — refresh it so it shows up without a manual
        // page reload.
        if (res.updates.some((u) => u.new)) {
          await this.refreshStatus()
        }
      } catch {
        this.updateCheckError = t('common.updateCheck')
      } finally {
        this.checkingUpdates = false
      }
    },
    async applyUpdate(id: string) {
      await api.post(`/modules/${id}/update`)
      await this.refreshStatus()
    },
  },
})

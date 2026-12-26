import { defineStore } from 'pinia'
import { api } from '../api/client'
import type { BackupConfig, BackupRun } from '../api/types'

export const useBackupStore = defineStore('backup', {
  state: () => ({
    config: null as BackupConfig | null,
    runs: [] as BackupRun[],
    loading: false,
  }),
  actions: {
    async fetchAll() {
      this.loading = true
      try {
        const [config, history] = await Promise.all([
          api.get<BackupConfig>('/backup/config'),
          api.get<{ runs: BackupRun[] }>('/backup/history'),
        ])
        this.config = config
        this.runs = history.runs ?? []
      } finally {
        this.loading = false
      }
    },
    async saveConfig(config: BackupConfig) {
      await api.post('/backup/config', config)
      await this.fetchAll()
    },
    async runNow() {
      await api.post('/backup/run')
      await this.fetchAll()
    },
    async restorePlatformNow() {
      await api.post('/backup/restore-platform')
      await this.fetchAll()
    },
    async browse(path: string) {
      return api.get<{ path: string; entries: { name: string; is_dir: boolean; size: number; mod_time: string }[] }>(
        `/backup/files?path=${encodeURIComponent(path)}`,
      )
    },
    async restorePath(path: string) {
      await api.post('/backup/restore-path', { path })
    },
    async versions(path: string) {
      return api.get<{ versions: { version: string; size: number; mod_time: string }[] }>(
        `/backup/versions?path=${encodeURIComponent(path)}`,
      )
    },
    async restoreVersion(path: string, version: string) {
      return api.post<{ restored_as: string }>('/backup/restore-version', { path, version })
    },
    async restoreNow() {
      await api.post('/backup/restore')
      await this.fetchAll()
    },
  },
})

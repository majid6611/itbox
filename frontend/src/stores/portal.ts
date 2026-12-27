import { setPersonalLanguage, t } from '../i18n'
import { defineStore } from 'pinia'
import { api, ApiError } from '../api/client'
import type { PortalMe } from '../api/types'

// Employee portal's own auth — a separate LDAP-backed login and session
// cookie (itp_employee_session) from the admin's (itp_session). Deliberately
// kept apart: a regular employee should never end up with admin access just
// by logging into the wiki.
export const usePortalStore = defineStore('portal', {
  state: () => ({
    username: null as string | null,
    groups: [] as string[],
    language: '',
    dark: false,
    checked: false,
  }),
  actions: {
    async fetchMe() {
      try {
        const res = await api.get<PortalMe>('/portal/me')
        this.username = res.username
        this.groups = res.groups
        this.language = res.language ?? ''
        this.dark = !!res.dark
      } catch (e) {
        if (e instanceof ApiError && e.status === 401) {
          this.username = null
          this.groups = []
        } else {
          throw e
        }
      }
      this.checked = true
    },
    async login(username: string, password: string) {
      await api.post('/portal/login', { username, password })
      await this.fetchMe()
      if (!this.username) throw new Error(t('common.sessionUnavailable'))
    },
    async setLanguage(language: string) {
      await api.put('/portal/me/language', { language })
      this.language = language
      await setPersonalLanguage(language)
    },
    async setDark(dark: boolean) {
      this.dark = dark // shown at once; saving can follow
      await api.put('/portal/me/dark', { dark })
    },
    async logout() {
      await api.post('/portal/logout')
      this.username = null
      this.groups = []
    },
  },
})

import { defineStore } from 'pinia'
import { api, ApiError } from '../api/client'
import { setPersonalLanguage } from '../i18n'

export const useAuthStore = defineStore('auth', {
  state: () => ({
    email: null as string | null,
    language: '',
    dark: false,
    checked: false,
  }),
  actions: {
    async fetchMe() {
      try {
        const res = await api.get<{ email: string; language?: string; dark?: boolean }>('/auth/me')
        this.email = res.email
        this.language = res.language ?? ''
        this.dark = !!res.dark
      } catch (e) {
        if (e instanceof ApiError && e.status === 401) {
          this.email = null
        } else {
          throw e
        }
      }
      this.checked = true
    },
    async login(email: string, password: string) {
      const res = await api.post<{ email: string; language?: string; dark?: boolean }>('/auth/login', { email, password })
      this.email = res.email
      this.language = res.language ?? ''
      this.dark = !!res.dark
    },
    async setLanguage(language: string) {
      await api.put('/auth/me/language', { language })
      this.language = language
      await setPersonalLanguage(language)
    },
    async setDark(dark: boolean) {
      this.dark = dark // shown at once; saving can follow
      await api.put('/auth/me/dark', { dark })
    },
    async logout() {
      await api.post('/auth/logout')
      this.email = null
    },
  },
})

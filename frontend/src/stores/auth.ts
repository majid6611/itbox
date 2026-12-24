import { defineStore } from 'pinia'
import { api, ApiError } from '../api/client'
import { setPersonalLanguage } from '../i18n'

export const useAuthStore = defineStore('auth', {
  state: () => ({
    email: null as string | null,
    language: '',
    checked: false,
  }),
  actions: {
    async fetchMe() {
      try {
        const res = await api.get<{ email: string; language?: string }>('/auth/me')
        this.email = res.email
        this.language = res.language ?? ''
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
      const res = await api.post<{ email: string; language?: string }>('/auth/login', { email, password })
      this.email = res.email
      this.language = res.language ?? ''
    },
    async setLanguage(language: string) {
      await api.put('/auth/me/language', { language })
      this.language = language
      await setPersonalLanguage(language)
    },
    async logout() {
      await api.post('/auth/logout')
      this.email = null
    },
  },
})

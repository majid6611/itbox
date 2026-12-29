import { defineStore } from 'pinia'
import { api } from '../api/client'
import { setCompanyLanguage } from '../i18n'
import type { CertInfo, CertMode, DnsProvider, LetsEncryptStatus, SettingsResponse, ThemeName } from '../api/types'
import { useThemeStore } from './theme'

export const useSettingsStore = defineStore('settings', {
  state: () => ({
    baseDomain: '',
    theme: 'slate' as ThemeName,
    platformVersion: '',
    timeZone: '',
    serverTime: '',
    https: false,
    alertWebhook: '',
    brandName: '',
    language: 'en',
    certMode: 'local' as CertMode,
    cert: undefined as CertInfo | undefined,
    letsEncrypt: undefined as LetsEncryptStatus | undefined,
    dnsProviders: [] as DnsProvider[],
    loading: false,
  }),
  actions: {
    async fetch() {
      this.loading = true
      try {
        const res = await api.get<SettingsResponse>('/settings')
        this.timeZone = res.time_zone
        this.serverTime = res.server_time
        this.baseDomain = res.base_domain
        this.theme = res.theme
        this.platformVersion = res.platform_version
        this.https = res.https
        this.alertWebhook = res.alert_webhook
        this.brandName = res.brand_name
        this.language = res.language || 'en'
        this.takeCert(res)
      } finally {
        this.loading = false
      }
    },
    async save(baseDomain: string, theme: ThemeName, brandName: string, language?: string, timeZone?: string) {
      const res = await api.post<SettingsResponse>('/settings', { base_domain: baseDomain, theme, brand_name: brandName, language, time_zone: timeZone })
      this.timeZone = res.time_zone
      this.serverTime = res.server_time
      this.baseDomain = res.base_domain
      this.theme = res.theme
      this.brandName = res.brand_name
      useThemeStore().name = res.brand_name
      if (res.language) {
        this.language = res.language
        useThemeStore().language = res.language
        void setCompanyLanguage(res.language)
      }
      // Applies to this tab immediately — no reload needed to see your own change.
      useThemeStore().apply(res.theme)
    },
    // The two below change one setting and leave the rest as they are (the API
    // needs the domain and theme sent along, so send what is already saved).
    async saveHttps(on: boolean) {
      const res = await api.post<SettingsResponse>('/settings', { base_domain: this.baseDomain, theme: this.theme, https: on })
      this.https = res.https
    },
    takeCert(res: SettingsResponse) {
      this.certMode = res.cert_mode
      this.cert = res.cert
      this.letsEncrypt = res.lets_encrypt
      this.dnsProviders = res.dns_providers ?? []
    },
    async saveCertificate(body: Record<string, unknown>) {
      const res = await api.put<SettingsResponse>('/settings/certificate', body)
      this.takeCert(res)
    },
    async saveAlertWebhook(url: string) {
      const res = await api.post<SettingsResponse>('/settings', { base_domain: this.baseDomain, theme: this.theme, alert_webhook: url })
      this.alertWebhook = res.alert_webhook
    },
  },
})

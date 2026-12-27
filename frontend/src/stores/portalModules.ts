import { defineStore } from 'pinia'
import { api, ApiError } from '../api/client'

export const usePortalModulesStore = defineStore('portalModules', {
  state: () => ({
    modules: {} as Record<string, boolean>,
    videoCallBaseURL: '',
    calendarAvailable: false,
    calendarCalDAVBaseURL: '',
    contactsAvailable: false,
    contactsCardDAVBaseURL: '',
    fileshareHostname: '',
    // Installed modules this person's groups don't have.
    denied: [] as string[],
    checked: false,
    loading: false,
    retry: undefined as ReturnType<typeof setTimeout> | undefined,
    // The last try couldn't reach the server — pages say so (with a Retry)
    // instead of claiming a module isn't set up.
    failed: false,
  }),
  actions: {
    async fetchAll() {
      if (this.loading) return
      clearTimeout(this.retry)
      this.loading = true
      this.failed = false
      try {
        const res = await api.get<{
          modules: Record<string, boolean>
          video_call_base_url?: string
          calendar_available?: boolean
          calendar_caldav_base_url?: string
          contacts_available?: boolean
          contacts_carddav_base_url?: string
          fileshare_hostname?: string
          denied?: string[]
        }>('/portal/modules')
        this.modules = res.modules ?? {}
        this.videoCallBaseURL = res.video_call_base_url ?? ''
        this.calendarAvailable = res.calendar_available ?? false
        this.calendarCalDAVBaseURL = res.calendar_caldav_base_url ?? ''
        this.contactsAvailable = res.contacts_available ?? false
        this.contactsCardDAVBaseURL = res.contacts_carddav_base_url ?? ''
        this.fileshareHostname = res.fileshare_hostname ?? ''
        this.denied = res.denied ?? []
        this.checked = true
      } catch (e) {
        // A blip must not look like "nothing is installed": stay unchecked and try again shortly.
        this.failed = true
        if (!this.checked && !(e instanceof ApiError && e.status === 401)) {
          this.retry = setTimeout(() => this.fetchAll(), 4000)
        }
      } finally {
        this.loading = false
      }
    },
  },
})

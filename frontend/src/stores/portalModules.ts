import { defineStore } from 'pinia'
import { api } from '../api/client'

export const usePortalModulesStore = defineStore('portalModules', {
  state: () => ({
    modules: {} as Record<string, boolean>,
    videoCallBaseURL: '',
    calendarAvailable: false,
    calendarCalDAVBaseURL: '',
    fileshareHostname: '',
    checked: false,
    // The last try couldn't reach the server — pages say so (with a Retry)
    // instead of claiming a module isn't set up.
    failed: false,
  }),
  actions: {
    async fetchAll() {
      this.failed = false
      try {
        const res = await api.get<{
          modules: Record<string, boolean>
          video_call_base_url?: string
          calendar_available?: boolean
          calendar_caldav_base_url?: string
          fileshare_hostname?: string
        }>('/portal/modules')
        this.modules = res.modules ?? {}
        this.videoCallBaseURL = res.video_call_base_url ?? ''
        this.calendarAvailable = res.calendar_available ?? false
        this.calendarCalDAVBaseURL = res.calendar_caldav_base_url ?? ''
        this.fileshareHostname = res.fileshare_hostname ?? ''
        this.checked = true
      } catch {
        // A blip must not look like "nothing is installed": stay unchecked and try again shortly.
        this.failed = true
        setTimeout(() => {
          if (!this.checked) this.fetchAll()
        }, 4000)
      }
    },
  },
})

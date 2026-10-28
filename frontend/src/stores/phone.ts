import { defineStore } from 'pinia'
import { api } from '../api/client'
import type { MyCall, MyPhone, PhoneDirectoryEntry, VoicemailMessage } from '../api/types'

export const usePhoneStore = defineStore('phone', {
  state: () => ({
    mine: null as MyPhone | null,
    serverAddress: '',
    directory: [] as PhoneDirectoryEntry[],
    voicemail: [] as VoicemailMessage[],
    calls: [] as MyCall[],
    loaded: false,
  }),
  getters: {
    newVoicemail: (state) => state.voicemail.filter((m) => m.new).length,
  },
  actions: {
    async fetchVoicemail() {
      const res = await api.get<{ messages: VoicemailMessage[] }>('/portal/voip/voicemail')
      this.voicemail = res.messages ?? []
    },
    async fetchCalls() {
      const res = await api.get<{ calls: MyCall[] }>('/portal/voip/calls')
      this.calls = res.calls ?? []
    },
    async markHeard(id: string) {
      await api.post(`/portal/voip/voicemail/${encodeURIComponent(id)}/heard`, {})
      const m = this.voicemail.find((x) => x.id === id)
      if (m) m.new = false
    },
    async deleteVoicemail(id: string) {
      await api.delete(`/portal/voip/voicemail/${encodeURIComponent(id)}`)
      this.voicemail = this.voicemail.filter((m) => m.id !== id)
    },
    async saveSettings(dnd: boolean, forwardTo: string) {
      await api.put('/portal/voip/me/settings', { dnd, forward_to: forwardTo })
      if (this.mine) {
        this.mine.dnd = dnd
        this.mine.forward_to = forwardTo
      }
    },
    async fetchAll() {
      try {
        const [me, dir] = await Promise.all([
          api.get<{ extension: MyPhone | null; server_address: string }>('/portal/voip/me'),
          api.get<{ entries: PhoneDirectoryEntry[] }>('/portal/voip/directory'),
        ])
        this.mine = me.extension
        this.serverAddress = me.server_address
        this.directory = dir.entries ?? []
        if (this.mine) await Promise.all([this.fetchVoicemail(), this.fetchCalls()]).catch(() => {})
      } finally {
        this.loaded = true
      }
    },
  },
})

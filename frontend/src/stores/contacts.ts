import { defineStore } from 'pinia'
import { api } from '../api/client'
import type { Contact, ContactBook, ContactField, ContactsResponse } from '../api/types'

export interface ContactInput {
  book: ContactBook
  name: string
  organization: string
  title: string
  phones: ContactField[]
  emails: ContactField[]
  notes: string
}

// What the search box matches: the name, company, job title, notes, and every
// phone number and email. Phone numbers are compared by their digits alone, so
// "403 555" finds "(403) 555-0100".
export function matchesContact(c: Contact, query: string): boolean {
  const q = query.trim().toLowerCase()
  if (!q) return true
  const text = [c.name, c.organization, c.title, c.notes, ...c.emails.map((e) => e.value), ...c.phones.map((p) => p.value)]
    .filter(Boolean)
    .join('\n')
    .toLowerCase()
  if (text.includes(q)) return true
  const digits = q.replace(/\D/g, '')
  return digits.length >= 3 && c.phones.some((p) => p.value.replace(/\D/g, '').includes(digits))
}

export const useContactsStore = defineStore('contacts', {
  state: () => ({
    available: true,
    contacts: [] as Contact[],
    loading: false,
    loaded: false,
    failed: false,
  }),
  actions: {
    async fetchAll() {
      this.loading = true
      this.failed = false
      try {
        const res = await api.get<ContactsResponse>('/portal/contacts')
        this.available = res.available
        this.contacts = res.contacts
        this.loaded = true
      } catch (e) {
        this.failed = true
        throw e
      } finally {
        this.loading = false
      }
    },
    async create(input: ContactInput) {
      const res = await api.post<{ id: string }>('/portal/contacts', input)
      return res.id
    },
    async update(book: ContactBook, id: string, input: ContactInput) {
      await api.patch(`/portal/contacts/${book}/${encodeURIComponent(id)}`, input)
    },
    async remove(book: ContactBook, id: string) {
      await api.delete(`/portal/contacts/${book}/${encodeURIComponent(id)}`)
    },
  },
})

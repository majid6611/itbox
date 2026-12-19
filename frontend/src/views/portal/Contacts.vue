<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { errorText } from '../../api/client'
import { matchesContact, useContactsStore } from '../../stores/contacts'
import { usePortalModulesStore } from '../../stores/portalModules'
import { usePortalStore } from '../../stores/portal'
import type { Contact, ContactBook, ContactField } from '../../api/types'

const contacts = useContactsStore()
const portalModules = usePortalModulesStore()
const portal = usePortalStore()

const query = ref('')
const show = ref<'all' | ContactBook>('all')
const showPhoneInfo = ref(false)
const loadError = ref('')

const companyURL = computed(() => portalModules.contactsCardDAVBaseURL + '/company/contacts/')
const personalURL = computed(() =>
  portal.username ? `${portalModules.contactsCardDAVBaseURL}/${portal.username}/contacts/` : '',
)

async function load() {
  loadError.value = ''
  try {
    await contacts.fetchAll()
  } catch (e) {
    loadError.value = errorText(e, "Couldn't load the contacts. Try again.")
  }
}
onMounted(load)

// The server sends the company book and the personal book one after the
// other; mixed together they must be in one alphabetical order.
const shown = computed(() =>
  contacts.contacts
    .filter((c) => (show.value === 'all' || c.book === show.value) && matchesContact(c, query.value))
    .sort((a, b) => a.name.localeCompare(b.name, undefined, { sensitivity: 'base' }) || a.id.localeCompare(b.id)),
)

// Contacts are listed under the first letter of their name, so a long list
// can be scanned like a paper address book.
const groups = computed(() => {
  const out: { letter: string; items: Contact[] }[] = []
  for (const c of shown.value) {
    const ch = (c.name.trim()[0] ?? '#').toUpperCase()
    const letter = /\p{L}/u.test(ch) ? ch : '#'
    const last = out[out.length - 1]
    if (last && last.letter === letter) last.items.push(c)
    else out.push({ letter, items: [c] })
  }
  return out
})

const showForm = ref(false)
const saving = ref(false)
const error = ref('')
const editing = ref<{ book: ContactBook; id: string } | null>(null)
const form = reactive({
  book: 'company' as ContactBook,
  name: '',
  organization: '',
  title: '',
  phones: [] as ContactField[],
  emails: [] as ContactField[],
  notes: '',
})

function blankField(label: string): ContactField {
  return { label, value: '' }
}

function openNew() {
  editing.value = null
  error.value = ''
  Object.assign(form, {
    book: show.value === 'personal' ? 'personal' : 'company',
    name: '',
    organization: '',
    title: '',
    phones: [blankField('mobile')],
    emails: [blankField('work')],
    notes: '',
  })
  showForm.value = true
}

function openEdit(c: Contact) {
  editing.value = { book: c.book, id: c.id }
  error.value = ''
  Object.assign(form, {
    book: c.book,
    name: c.name,
    organization: c.organization ?? '',
    title: c.title ?? '',
    phones: c.phones.length ? c.phones.map((p) => ({ ...p })) : [blankField('mobile')],
    emails: c.emails.length ? c.emails.map((e) => ({ ...e })) : [blankField('work')],
    notes: c.notes ?? '',
  })
  showForm.value = true
}

async function save() {
  saving.value = true
  error.value = ''
  const input = {
    book: form.book,
    name: form.name,
    organization: form.organization,
    title: form.title,
    phones: form.phones.filter((p) => p.value.trim()),
    emails: form.emails.filter((e) => e.value.trim()),
    notes: form.notes,
  }
  try {
    if (editing.value) await contacts.update(editing.value.book, editing.value.id, input)
    else await contacts.create(input)
    showForm.value = false
    await load()
  } catch (e) {
    error.value = errorText(e, "Couldn't save this contact. Try again.")
  } finally {
    saving.value = false
  }
}

async function remove() {
  if (!editing.value) return
  if (!window.confirm(`Delete ${form.name || 'this contact'}? This can't be undone.`)) return
  saving.value = true
  error.value = ''
  try {
    await contacts.remove(editing.value.book, editing.value.id)
    showForm.value = false
    await load()
  } catch (e) {
    error.value = errorText(e, "Couldn't delete this contact. Try again.")
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <div>
    <h1>Contacts</h1>
    <p class="subtitle">The company address book everyone shares, plus your own private one.</p>

    <div v-if="loadError" class="notice">
      {{ loadError }} <button class="secondary" @click="load">Retry</button>
    </div>
    <div v-else-if="contacts.loaded && !contacts.available" class="notice">
      The Contacts module isn't available right now — ask an admin to check it in the Module Store.
    </div>

    <template v-else>
      <div class="toolbar">
        <input v-model="query" type="search" class="search" placeholder="Search name, company, phone or email" aria-label="Search contacts" />
        <div class="tabs" role="group" aria-label="Show">
          <button type="button" :class="{ active: show === 'all' }" @click="show = 'all'">All</button>
          <button type="button" :class="{ active: show === 'company' }" @click="show = 'company'">Company</button>
          <button type="button" :class="{ active: show === 'personal' }" @click="show = 'personal'">Only mine</button>
        </div>
        <button v-if="portalModules.contactsCardDAVBaseURL" type="button" class="secondary" @click="showPhoneInfo = !showPhoneInfo">
          📱 Add to phone/computer
        </button>
        <button type="button" @click="openNew">+ New contact</button>
      </div>

      <div v-if="showPhoneInfo" class="card phone-card">
        <p class="hint">
          Add these as CardDAV accounts in your phone or desktop contacts app (iPhone, Android with DAVx5,
          Outlook, Thunderbird, ...), using your portal username (<strong>{{ portal.username }}</strong>) and the
          same password you log in here with.
        </p>
        <label class="phone-field">
          Company contacts
          <input :value="companyURL" type="text" readonly @focus="($event.target as HTMLInputElement).select()" />
        </label>
        <label class="phone-field">
          Your own contacts
          <input :value="personalURL" type="text" readonly @focus="($event.target as HTMLInputElement).select()" />
        </label>
        <p class="hint">
          If your app refuses a plain http:// address, it needs a real domain with HTTPS set up first — ask an admin.
        </p>
      </div>

      <p v-if="contacts.loading && !contacts.loaded" class="hint">Loading…</p>
      <div v-else-if="!shown.length" class="card empty">
        <template v-if="query">No contact matches “{{ query }}”.</template>
        <template v-else>No contacts yet. Click “New contact” to add the first one.</template>
      </div>

      <div v-for="g in groups" :key="g.letter" class="group">
        <div class="letter">{{ g.letter }}</div>
        <div class="card list">
          <div v-for="c in g.items" :key="c.book + c.id" class="row" tabindex="0" role="button" @click="openEdit(c)" @keydown.enter="openEdit(c)">
            <div class="who">
              <strong>{{ c.name }}</strong>
              <span v-if="c.organization || c.title" class="sub">{{ [c.title, c.organization].filter(Boolean).join(' · ') }}</span>
            </div>
            <div class="reach">
              <a v-for="(p, i) in c.phones" :key="'p' + i" :href="'tel:' + p.value" @click.stop>{{ p.value }}</a>
              <a v-for="(e, i) in c.emails" :key="'e' + i" :href="'mailto:' + e.value" @click.stop>{{ e.value }}</a>
            </div>
            <span class="badge" :class="c.book">{{ c.book === 'company' ? 'Company' : 'Only me' }}</span>
          </div>
        </div>
      </div>

      <div v-if="showForm" class="modal-backdrop" @click.self="showForm = false">
        <form class="modal card" @submit.prevent="save">
          <h2>{{ editing ? 'Edit contact' : 'New contact' }}</h2>
          <label v-if="!editing">
            Address book
            <select v-model="form.book">
              <option value="company">Company (everyone can see and edit)</option>
              <option value="personal">Personal (only you)</option>
            </select>
          </label>
          <label>
            Name
            <input v-model="form.name" type="text" required autofocus />
          </label>
          <label>
            Company
            <input v-model="form.organization" type="text" />
          </label>
          <label>
            Job title
            <input v-model="form.title" type="text" />
          </label>

          <div class="multi">
            <span class="multi-label">Phone</span>
            <div v-for="(p, i) in form.phones" :key="'fp' + i" class="multi-row">
              <select v-model="p.label" aria-label="Phone type">
                <option value="mobile">Mobile</option>
                <option value="work">Work</option>
                <option value="home">Home</option>
                <option value="other">Other</option>
              </select>
              <input v-model="p.value" type="tel" aria-label="Phone number" />
              <button type="button" class="secondary small" aria-label="Remove phone" @click="form.phones.splice(i, 1)">✕</button>
            </div>
            <button type="button" class="secondary small add" @click="form.phones.push(blankField('mobile'))">+ Add phone</button>
          </div>

          <div class="multi">
            <span class="multi-label">Email</span>
            <div v-for="(e, i) in form.emails" :key="'fe' + i" class="multi-row">
              <select v-model="e.label" aria-label="Email type">
                <option value="work">Work</option>
                <option value="home">Home</option>
                <option value="other">Other</option>
              </select>
              <input v-model="e.value" type="email" aria-label="Email address" />
              <button type="button" class="secondary small" aria-label="Remove email" @click="form.emails.splice(i, 1)">✕</button>
            </div>
            <button type="button" class="secondary small add" @click="form.emails.push(blankField('work'))">+ Add email</button>
          </div>

          <label>
            Notes
            <textarea v-model="form.notes" rows="3"></textarea>
          </label>
          <p v-if="error" class="error-message">{{ error }}</p>
          <div class="modal-actions">
            <button type="submit" :disabled="saving">{{ saving ? 'Saving…' : 'Save' }}</button>
            <button type="button" class="secondary" @click="showForm = false">Cancel</button>
            <button v-if="editing" type="button" class="danger" :disabled="saving" @click="remove">Delete</button>
          </div>
        </form>
      </div>
    </template>
  </div>
</template>

<style scoped>
h1 {
  margin-bottom: 0.35rem;
}
.subtitle {
  color: var(--text-dim);
  font-size: 0.92rem;
  margin: 0 0 1.25rem;
}
.hint {
  font-size: 0.85rem;
  color: var(--text-dim);
}
.notice {
  border: 1px solid var(--border);
  background: var(--surface);
  border-radius: 10px;
  padding: 1rem;
  max-width: 32rem;
  color: var(--text-dim);
  font-size: 0.9rem;
}
.toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.6rem;
  margin-bottom: 1rem;
}
.search {
  flex: 1 1 14rem;
  min-width: 12rem;
}
.tabs {
  display: inline-flex;
  border: 1px solid var(--border);
  border-radius: 8px;
  overflow: hidden;
}
.tabs button {
  border: 0;
  border-radius: 0;
  background: transparent;
  color: var(--text-dim);
  font-size: 0.85rem;
}
.tabs button.active {
  background: var(--surface);
  color: var(--text);
  font-weight: 600;
}
.phone-card {
  padding: 1rem 1.2rem;
  margin-bottom: 1rem;
  display: flex;
  flex-direction: column;
  gap: 0.6rem;
  max-width: 34rem;
}
.phone-field {
  display: flex;
  flex-direction: column;
  gap: 0.3rem;
  font-size: 0.85rem;
  font-weight: 500;
}
.phone-field input {
  font-family: var(--font-mono, monospace);
  font-size: 0.82rem;
}
.empty {
  padding: 1.2rem;
  color: var(--text-dim);
  font-size: 0.92rem;
}
.group {
  margin-bottom: 0.9rem;
}
.letter {
  font-size: 0.8rem;
  font-weight: 700;
  color: var(--text-dim);
  margin: 0 0 0.3rem 0.3rem;
}
.list {
  padding: 0;
  overflow: hidden;
}
.row {
  display: grid;
  grid-template-columns: minmax(10rem, 1.2fr) minmax(0, 2fr) auto;
  gap: 0.4rem 1rem;
  align-items: center;
  padding: 0.65rem 1rem;
  cursor: pointer;
  border-top: 1px solid var(--border);
}
.row:first-child {
  border-top: 0;
}
.row:hover,
.row:focus-visible {
  background: var(--surface);
}
.who {
  display: flex;
  flex-direction: column;
  min-width: 0;
}
.who strong {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.sub {
  font-size: 0.82rem;
  color: var(--text-dim);
}
.reach {
  display: flex;
  flex-wrap: wrap;
  gap: 0.15rem 1rem;
  font-size: 0.88rem;
  min-width: 0;
}
.reach a {
  overflow-wrap: anywhere;
}
.badge {
  font-size: 0.75rem;
  border-radius: 999px;
  padding: 0.05rem 0.55rem;
  border: 1px solid var(--border);
  color: var(--text-dim);
  white-space: nowrap;
}
@media (max-width: 640px) {
  .row {
    grid-template-columns: 1fr auto;
  }
  .reach {
    grid-column: 1 / -1;
  }
}
.modal-backdrop {
  position: fixed;
  inset: 0;
  background: rgba(0, 0, 0, 0.45);
  display: flex;
  align-items: center;
  justify-content: center;
  z-index: 50;
}
.modal {
  width: 100%;
  max-width: 28rem;
  max-height: 92vh;
  overflow-y: auto;
  padding: 1.25rem 1.4rem;
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
}
.modal h2 {
  font-size: 1.05rem;
  margin: 0 0 0.25rem;
}
.modal label {
  display: flex;
  flex-direction: column;
  gap: 0.3rem;
  font-size: 0.85rem;
  font-weight: 500;
}
.multi {
  display: flex;
  flex-direction: column;
  gap: 0.4rem;
}
.multi-label {
  font-size: 0.85rem;
  font-weight: 500;
}
.multi-row {
  display: flex;
  gap: 0.4rem;
}
.multi-row select {
  flex: 0 0 6.2rem;
}
.multi-row input {
  flex: 1;
  min-width: 0;
}
.small {
  font-size: 0.8rem;
  padding: 0.25rem 0.6rem;
}
.add {
  align-self: flex-start;
}
.modal-actions {
  display: flex;
  gap: 0.5rem;
  margin-top: 0.4rem;
}
.error-message {
  color: var(--danger-text);
  font-size: 0.85rem;
  margin: 0;
}
button.danger {
  margin-left: auto;
  color: var(--danger-text);
  border-color: var(--danger-text);
  background: transparent;
}
</style>

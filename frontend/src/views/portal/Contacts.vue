<script setup lang="ts">
import { t } from '../../i18n'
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
    loadError.value = errorText(e, t('contacts.loadFailed'))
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
    error.value = errorText(e, t('contacts.saveFailed'))
  } finally {
    saving.value = false
  }
}

async function remove() {
  if (!editing.value) return
  if (!window.confirm(t('contacts.confirmDelete', { name: form.name || t('contacts.thisContact') }))) return
  saving.value = true
  error.value = ''
  try {
    await contacts.remove(editing.value.book, editing.value.id)
    showForm.value = false
    await load()
  } catch (e) {
    error.value = errorText(e, t('contacts.deleteFailed'))
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <div>
    <h1>{{ t('nav.contacts') }}</h1>
    <p class="subtitle">{{ t('contacts.subtitle') }}</p>

    <div v-if="loadError" class="notice">
      {{ loadError }} <button class="secondary" @click="load">{{ t('common.retry') }}</button>
    </div>
    <div v-else-if="contacts.loaded && !contacts.available" class="notice">
      {{ t('contacts.unavailable') }}
    </div>

    <template v-else>
      <div class="toolbar">
        <input v-model="query" type="search" class="search" :placeholder="t('contacts.searchPlaceholder')" :aria-label="t('contacts.search')" />
        <div class="tabs" role="group" :aria-label="t('contacts.show')">
          <button type="button" :class="{ active: show === 'all' }" @click="show = 'all'">{{ t('contacts.all') }}</button>
          <button type="button" :class="{ active: show === 'company' }" @click="show = 'company'">{{ t('contacts.company') }}</button>
          <button type="button" :class="{ active: show === 'personal' }" @click="show = 'personal'">{{ t('contacts.onlyMine') }}</button>
        </div>
        <button v-if="portalModules.contactsCardDAVBaseURL" type="button" class="secondary" @click="showPhoneInfo = !showPhoneInfo">
          📱 {{ t('contacts.addToDevice') }}
        </button>
        <button type="button" @click="openNew">+ {{ t('contacts.new') }}</button>
      </div>

      <div v-if="showPhoneInfo" class="card phone-card">
        <i18n-t keypath="contacts.phoneHint" tag="p" class="hint">
          <template #username><strong dir="ltr">{{ portal.username }}</strong></template>
        </i18n-t>
        <label class="phone-field">
          {{ t('contacts.companyContacts') }}
          <input :value="companyURL" dir="ltr" type="text" readonly @focus="($event.target as HTMLInputElement).select()" />
        </label>
        <label class="phone-field">
          {{ t('contacts.ownContacts') }}
          <input :value="personalURL" dir="ltr" type="text" readonly @focus="($event.target as HTMLInputElement).select()" />
        </label>
        <p class="hint">
          {{ t('contacts.httpsHint') }}
        </p>
      </div>

      <p v-if="contacts.loading && !contacts.loaded" class="hint">{{ t('common.loading') }}</p>
      <div v-else-if="!shown.length" class="card empty">
        <template v-if="query">{{ t('contacts.noMatch', { query }) }}</template>
        <template v-else>{{ t('contacts.empty') }}</template>
      </div>

      <div class="card contact-list">
      <div v-for="g in groups" :key="g.letter" class="group">
        <div class="letter">{{ g.letter }}</div>
        <div class="list">
          <div v-for="c in g.items" :key="c.book + c.id" class="row" tabindex="0" role="button" @click="openEdit(c)" @keydown.enter="openEdit(c)">
            <div class="who">
              <strong dir="auto">{{ c.name }}</strong>
              <span v-if="c.organization || c.title" class="sub">{{ [c.title, c.organization].filter(Boolean).join(' · ') }}</span>
            </div>
            <div class="reach">
              <a v-for="(p, i) in c.phones" :key="'p' + i" :href="'tel:' + p.value" dir="ltr" @click.stop>{{ p.value }}</a>
              <a v-for="(e, i) in c.emails" :key="'e' + i" :href="'mailto:' + e.value" dir="ltr" @click.stop>{{ e.value }}</a>
            </div>
            <span class="badge" :class="c.book">{{ c.book === 'company' ? t('contacts.company') : t('contacts.onlyMe') }}</span>
          </div>
        </div>
      </div>
      </div>

      <div v-if="showForm" class="modal-backdrop" @click.self="showForm = false">
        <form class="modal card" @submit.prevent="save">
          <h2>{{ editing ? t('contacts.edit') : t('contacts.new') }}</h2>
          <label v-if="!editing">
            {{ t('contacts.addressBook') }}
            <select v-model="form.book">
              <option value="company">{{ t('contacts.bookCompany') }}</option>
              <option value="personal">{{ t('contacts.bookPersonal') }}</option>
            </select>
          </label>
          <label>
            {{ t('common.name') }}
            <input v-model="form.name" type="text" required autofocus />
          </label>
          <label>
            {{ t('contacts.organization') }}
            <input v-model="form.organization" type="text" />
          </label>
          <label>
            {{ t('contacts.jobTitle') }}
            <input v-model="form.title" type="text" />
          </label>

          <div class="multi">
            <span class="multi-label">{{ t('nav.phone') }}</span>
            <div v-for="(p, i) in form.phones" :key="'fp' + i" class="multi-row">
              <select v-model="p.label" :aria-label="t('contacts.phoneType')">
                <option value="mobile">{{ t('contacts.mobile') }}</option>
                <option value="work">{{ t('contacts.work') }}</option>
                <option value="home">{{ t('contacts.home') }}</option>
                <option value="other">{{ t('contacts.other') }}</option>
              </select>
              <input v-model="p.value" type="tel" dir="ltr" :aria-label="t('contacts.phoneNumber')" />
              <button type="button" class="secondary small" :aria-label="t('contacts.removePhone')" @click="form.phones.splice(i, 1)">✕</button>
            </div>
            <button type="button" class="secondary small add" @click="form.phones.push(blankField('mobile'))">+ {{ t('contacts.addPhone') }}</button>
          </div>

          <div class="multi">
            <span class="multi-label">{{ t('common.email') }}</span>
            <div v-for="(e, i) in form.emails" :key="'fe' + i" class="multi-row">
              <select v-model="e.label" :aria-label="t('contacts.emailType')">
                <option value="work">{{ t('contacts.work') }}</option>
                <option value="home">{{ t('contacts.home') }}</option>
                <option value="other">{{ t('contacts.other') }}</option>
              </select>
              <input v-model="e.value" type="email" dir="ltr" :aria-label="t('contacts.emailAddress')" />
              <button type="button" class="secondary small" :aria-label="t('contacts.removeEmail')" @click="form.emails.splice(i, 1)">✕</button>
            </div>
            <button type="button" class="secondary small add" @click="form.emails.push(blankField('work'))">+ {{ t('contacts.addEmail') }}</button>
          </div>

          <label>
            {{ t('contacts.notes') }}
            <textarea v-model="form.notes" rows="3"></textarea>
          </label>
          <p v-if="error" class="error-message">{{ error }}</p>
          <div class="modal-actions">
            <button type="submit" :disabled="saving">{{ saving ? t('common.saving') : t('common.save') }}</button>
            <button type="button" class="secondary" @click="showForm = false">{{ t('common.cancel') }}</button>
            <button v-if="editing" type="button" class="danger" :disabled="saving" @click="remove">{{ t('common.delete') }}</button>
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
.contact-list { overflow: hidden; }
.letter { margin: 0; padding: 0.35rem 1rem; font-size: 0.8rem; font-weight: 700; color: var(--text-dim); background: var(--bg); border-block-end: 1px solid var(--border); }
.group + .group .letter { border-block-start: 1px solid var(--border); }
.list { padding: 0; }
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
  background: var(--surface-hover);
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
  margin-inline-start: auto;
  color: var(--danger-text);
  border-color: var(--danger-text);
  background: transparent;
}
</style>

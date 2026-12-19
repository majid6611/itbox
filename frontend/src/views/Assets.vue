<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { errorText } from '../api/client'
import { matchesAsset, useAssetsStore } from '../stores/assets'
import { useModulesStore } from '../stores/modules'
import { useUsersStore } from '../stores/users'
import type { Asset, AssetKind } from '../api/types'

const assets = useAssetsStore()
const modules = useModulesStore()
const users = useUsersStore()

const ready = computed(() => modules.statuses['assets']?.status === 'running')
const loading = ref(true)
const loadError = ref('')
const query = ref('')

const KINDS: { value: AssetKind; label: string }[] = [
  { value: 'laptop', label: 'Laptop' },
  { value: 'desktop', label: 'Desktop computer' },
  { value: 'phone', label: 'Phone' },
  { value: 'tablet', label: 'Tablet' },
  { value: 'printer', label: 'Printer / scanner' },
  { value: 'network', label: 'Network (router, switch, Wi-Fi)' },
  { value: 'other', label: 'Other' },
]
const kindLabel = (k: string) => KINDS.find((x) => x.value === k)?.label.split(' (')[0] ?? 'Other'

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    await modules.fetchAll()
    if (!ready.value) return
    await Promise.all([assets.fetchAll(), users.fetchAll().catch(() => undefined)])
  } catch (e) {
    loadError.value = errorText(e, "Couldn't load the equipment list. Try again.")
  } finally {
    loading.value = false
  }
}
onMounted(load)

// Worst warranty first, so what needs attention is at the top; then by name.
const order = { expired: 0, soon: 1, '': 2, ok: 3 } as const
const shown = computed(() =>
  assets.assets
    .filter((a) => matchesAsset(a, query.value))
    .sort((a, b) => order[a.warranty] - order[b.warranty] || a.name.localeCompare(b.name)),
)

const people = computed(() => users.users.filter((u) => !u.disabled).map((u) => u.name || u.username))

const warrantyText = (a: Asset) => a.warranty_ends || '—'

const showForm = ref(false)
const saving = ref(false)
const error = ref('')
const editingId = ref<number | null>(null)
const form = reactive({
  name: '',
  kind: 'laptop' as AssetKind,
  assigned_to: '',
  serial: '',
  purchased: '',
  warranty_ends: '',
  notes: '',
})

function openNew() {
  editingId.value = null
  error.value = ''
  Object.assign(form, { name: '', kind: 'laptop', assigned_to: '', serial: '', purchased: '', warranty_ends: '', notes: '' })
  showForm.value = true
}

function openEdit(a: Asset) {
  editingId.value = a.id
  error.value = ''
  Object.assign(form, {
    name: a.name, kind: a.kind, assigned_to: a.assigned_to, serial: a.serial,
    purchased: a.purchased, warranty_ends: a.warranty_ends, notes: a.notes,
  })
  showForm.value = true
}

async function save() {
  saving.value = true
  error.value = ''
  try {
    if (editingId.value === null) await assets.create({ ...form })
    else await assets.update(editingId.value, { ...form })
    showForm.value = false
    await assets.fetchAll()
  } catch (e) {
    error.value = errorText(e, "Couldn't save. Try again.")
  } finally {
    saving.value = false
  }
}

async function remove() {
  if (editingId.value === null) return
  if (!window.confirm(`Remove ${form.name || 'this item'} from the list? This can't be undone.`)) return
  saving.value = true
  error.value = ''
  try {
    await assets.remove(editingId.value)
    showForm.value = false
    await assets.fetchAll()
  } catch (e) {
    error.value = errorText(e, "Couldn't remove it. Try again.")
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <div>
    <h1>Equipment list</h1>
    <p class="subtitle">Laptops, phones, printers and the network gear: who has what, and when each warranty ends.</p>

    <p v-if="loading" class="hint">Loading…</p>
    <div v-else-if="!ready" class="notice">
      The Equipment list module isn't running. Install or start it in the
      <router-link to="/modules">Module Store</router-link>.
    </div>
    <div v-else-if="loadError" class="notice">{{ loadError }} <button class="secondary" @click="load">Retry</button></div>

    <template v-else>
      <div class="summary">
        <span class="pill" :class="assets.expired ? 'pill-bad' : 'pill-neutral'">{{ assets.expired }} warranty ended</span>
        <span class="pill" :class="assets.soon ? 'pill-warn' : 'pill-neutral'">{{ assets.soon }} ending within 2 months</span>
        <span class="pill pill-neutral">{{ assets.assets.length }} items</span>
      </div>

      <div class="toolbar">
        <input v-model="query" type="search" class="search" placeholder="Search name, person or serial number" aria-label="Search equipment" />
        <button type="button" @click="openNew">+ Add equipment</button>
      </div>

      <div v-if="!shown.length" class="card empty">
        <template v-if="query">Nothing matches “{{ query }}”.</template>
        <template v-else>No equipment yet. Click “Add equipment” to list the first item.</template>
      </div>

      <div v-else class="table-wrap card">
        <table class="assets-table">
          <thead>
            <tr>
              <th>Name</th>
              <th>Type</th>
              <th>Who has it</th>
              <th>Serial number</th>
              <th>Bought</th>
              <th>Warranty ends</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="a in shown" :key="a.id" tabindex="0" @click="openEdit(a)" @keydown.enter="openEdit(a)">
              <td><strong>{{ a.name }}</strong></td>
              <td>{{ kindLabel(a.kind) }}</td>
              <td>{{ a.assigned_to || '—' }}</td>
              <td class="mono">{{ a.serial || '—' }}</td>
              <td>{{ a.purchased || '—' }}</td>
              <td>
                {{ warrantyText(a) }}
                <span v-if="a.warranty === 'expired'" class="pill pill-bad">Ended</span>
                <span v-else-if="a.warranty === 'soon'" class="pill pill-warn">Ending soon</span>
              </td>
            </tr>
          </tbody>
        </table>
      </div>

      <div v-if="showForm" class="modal-backdrop" @click.self="showForm = false">
        <form class="modal card" @submit.prevent="save">
          <h2>{{ editingId === null ? 'Add equipment' : 'Edit equipment' }}</h2>
          <label>
            Name
            <input v-model="form.name" type="text" required autofocus placeholder="e.g. Reception laptop" />
          </label>
          <label>
            Type
            <select v-model="form.kind">
              <option v-for="k in KINDS" :key="k.value" :value="k.value">{{ k.label }}</option>
            </select>
          </label>
          <label>
            Who has it
            <input v-model="form.assigned_to" type="text" list="asset-people" placeholder="A person, or a place like “Front desk”" />
            <datalist id="asset-people">
              <option v-for="p in people" :key="p" :value="p" />
            </datalist>
          </label>
          <label>
            Serial number
            <input v-model="form.serial" type="text" />
          </label>
          <div class="two">
            <label>
              Bought on
              <input v-model="form.purchased" type="date" />
            </label>
            <label>
              Warranty ends
              <input v-model="form.warranty_ends" type="date" />
            </label>
          </div>
          <label>
            Notes
            <textarea v-model="form.notes" rows="3"></textarea>
          </label>
          <p v-if="error" class="error-message">{{ error }}</p>
          <div class="modal-actions">
            <button type="submit" :disabled="saving">{{ saving ? 'Saving…' : 'Save' }}</button>
            <button type="button" class="secondary" @click="showForm = false">Cancel</button>
            <button v-if="editingId !== null" type="button" class="danger" :disabled="saving" @click="remove">Remove</button>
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
.summary {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem;
  margin-bottom: 1rem;
}
.toolbar {
  display: flex;
  flex-wrap: wrap;
  gap: 0.6rem;
  margin-bottom: 1rem;
}
.search {
  flex: 1 1 14rem;
  min-width: 12rem;
}
.empty {
  padding: 1.2rem;
  color: var(--text-dim);
  font-size: 0.92rem;
}
.table-wrap {
  overflow-x: auto;
  padding: 0;
}
.assets-table {
  border-collapse: collapse;
  width: 100%;
}
.assets-table th {
  text-align: left;
  padding: 0.6rem 0.8rem;
  font-family: var(--font-ui);
  font-size: 0.72rem;
  text-transform: uppercase;
  letter-spacing: 0.05em;
  color: var(--text-faint);
  border-bottom: 1px solid var(--border);
  white-space: nowrap;
}
.assets-table td {
  padding: 0.6rem 0.8rem;
  border-bottom: 1px solid var(--border);
  vertical-align: middle;
}
.assets-table tbody tr {
  cursor: pointer;
}
.assets-table tbody tr:last-child td {
  border-bottom: 0;
}
.assets-table .pill {
  margin-left: 0.4rem;
}
.mono {
  font-family: var(--font-mono, monospace);
  font-size: 0.85rem;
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
.two {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 0.75rem;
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

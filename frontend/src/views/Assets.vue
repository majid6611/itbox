<script setup lang="ts">
import { t, formatDay } from '../i18n'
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

const KINDS: AssetKind[] = ['laptop', 'desktop', 'phone', 'tablet', 'printer', 'network', 'other']
// The table shows the short name of "Network (router, switch, Wi-Fi)".
const kindLabel = (k: string) =>
  k === 'network' ? t('assets.networkShort') : t(`assets.kinds.${KINDS.includes(k as AssetKind) ? k : 'other'}`)

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    await modules.fetchAll()
    if (!ready.value) return
    await Promise.all([assets.fetchAll(), users.fetchAll().catch(() => undefined)])
  } catch (e) {
    loadError.value = errorText(e, t('assets.loadFailed'))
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

const warrantyText = (a: Asset) => (a.warranty_ends ? formatDay(a.warranty_ends) : '—')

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
    error.value = errorText(e, t('assets.saveFailed'))
  } finally {
    saving.value = false
  }
}

async function remove() {
  if (editingId.value === null) return
  if (!window.confirm(t('assets.removeConfirm', { name: form.name || t('assets.thisItem') }))) return
  saving.value = true
  error.value = ''
  try {
    await assets.remove(editingId.value)
    showForm.value = false
    await assets.fetchAll()
  } catch (e) {
    error.value = errorText(e, t('assets.removeFailed'))
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <div>
    <h1>{{ t('assets.title') }}</h1>
    <p class="subtitle">{{ t('assets.lead') }}</p>

    <p v-if="loading" class="hint">{{ t('common.loading') }}</p>
    <div v-else-if="!ready" class="notice">
      {{ t('assets.notRunning') }} <router-link to="/modules">{{ t('mesh.store') }}</router-link>.
    </div>
    <div v-else-if="loadError" class="notice">{{ loadError }} <button class="secondary" @click="load">{{ t('common.retry') }}</button></div>

    <template v-else>
      <div class="summary">
        <span class="pill" :class="assets.expired ? 'pill-bad' : 'pill-neutral'">{{ t('assets.expired', { n: assets.expired }) }}</span>
        <span class="pill" :class="assets.soon ? 'pill-warn' : 'pill-neutral'">{{ t('assets.soon', { n: assets.soon }) }}</span>
        <span class="pill pill-neutral">{{ t('assets.items', { n: assets.assets.length }) }}</span>
      </div>

      <div class="toolbar">
        <input v-model="query" type="search" class="search" :placeholder="t('assets.searchPlaceholder')" :aria-label="t('assets.searchLabel')" />
        <button type="button" @click="openNew">{{ t('assets.addButton') }}</button>
      </div>

      <div v-if="!shown.length" class="card empty">
        <template v-if="query">{{ t('assets.noMatch', { q: query }) }}</template>
        <template v-else>{{ t('assets.empty') }}</template>
      </div>

      <div v-else class="table-wrap card">
        <table class="assets-table">
          <thead>
            <tr>
              <th>{{ t('common.name') }}</th>
              <th>{{ t('assets.type') }}</th>
              <th>{{ t('assets.who') }}</th>
              <th>{{ t('assets.serial') }}</th>
              <th>{{ t('assets.bought') }}</th>
              <th>{{ t('assets.warrantyEnds') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="a in shown" :key="a.id" tabindex="0" @click="openEdit(a)" @keydown.enter="openEdit(a)">
              <td><strong dir="auto">{{ a.name }}</strong></td>
              <td>{{ kindLabel(a.kind) }}</td>
              <td><bdi>{{ a.assigned_to || '—' }}</bdi></td>
              <td class="mono"><bdi dir="ltr">{{ a.serial || '—' }}</bdi></td>
              <td>{{ a.purchased ? formatDay(a.purchased) : '—' }}</td>
              <td>
                {{ warrantyText(a) }}
                <span v-if="a.warranty === 'expired'" class="pill pill-bad">{{ t('assets.ended') }}</span>
                <span v-else-if="a.warranty === 'soon'" class="pill pill-warn">{{ t('assets.endingSoon') }}</span>
              </td>
            </tr>
          </tbody>
        </table>
      </div>

      <div v-if="showForm" class="modal-backdrop" @click.self="showForm = false">
        <form class="modal card" @submit.prevent="save">
          <h2>{{ editingId === null ? t('assets.addTitle') : t('assets.editTitle') }}</h2>
          <label>
            {{ t('common.name') }}
            <input v-model="form.name" type="text" required autofocus :placeholder="t('assets.namePlaceholder')" />
          </label>
          <label>
            {{ t('assets.type') }}
            <select v-model="form.kind">
              <option v-for="k in KINDS" :key="k" :value="k">{{ t(`assets.kinds.${k}`) }}</option>
            </select>
          </label>
          <label>
            {{ t('assets.who') }}
            <input v-model="form.assigned_to" type="text" list="asset-people" :placeholder="t('assets.whoPlaceholder')" />
            <datalist id="asset-people">
              <option v-for="p in people" :key="p" :value="p" />
            </datalist>
          </label>
          <label>
            {{ t('assets.serial') }}
            <input v-model="form.serial" type="text" />
          </label>
          <div class="two">
            <label>
              {{ t('assets.boughtOn') }}
              <input v-model="form.purchased" type="date" />
            </label>
            <label>
              {{ t('assets.warrantyEnds') }}
              <input v-model="form.warranty_ends" type="date" />
            </label>
          </div>
          <label>
            {{ t('assets.notes') }}
            <textarea v-model="form.notes" rows="3"></textarea>
          </label>
          <p v-if="error" class="error-message">{{ error }}</p>
          <div class="modal-actions">
            <button type="submit" :disabled="saving">{{ saving ? t('common.saving') : t('common.save') }}</button>
            <button type="button" class="secondary" @click="showForm = false">{{ t('common.cancel') }}</button>
            <button v-if="editingId !== null" type="button" class="danger" :disabled="saving" @click="remove">{{ t('common.remove') }}</button>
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
  text-align: start;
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
  margin-inline-start: 0.4rem;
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
  margin-inline-start: auto;
  color: var(--danger-text);
  border-color: var(--danger-text);
  background: transparent;
}
</style>

<script setup lang="ts">
import { t } from '../i18n'
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { errorText } from '../api/client'
import { ago, deviceTitle, matchesDevice, useDevicesStore } from '../stores/devices'
import { useModulesStore } from '../stores/modules'
import type { NetworkDevice } from '../api/types'

const devices = useDevicesStore()
const modules = useModulesStore()

const ready = computed(() => modules.statuses['network-devices']?.status === 'running')
const loading = ref(true)
const loadError = ref('')
const query = ref('')

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    await modules.fetchAll()
    if (!ready.value) return
    await devices.fetchAll()
  } catch (e) {
    loadError.value = errorText(e, t('devices.loadFailed'))
  } finally {
    loading.value = false
  }
}

// New devices appear on their own while the page is open.
let timer: ReturnType<typeof setInterval> | undefined
onMounted(() => {
  load()
  timer = setInterval(() => { if (ready.value && !editing.value) devices.fetchAll().catch(() => undefined) }, 30000)
})
onBeforeUnmount(() => clearInterval(timer))

// Unapproved devices first, then whatever was seen most recently.
const shown = computed(() =>
  devices.devices
    .filter((d) => matchesDevice(d, query.value))
    .sort((a, b) => Number(a.approved) - Number(b.approved) || b.last_seen.localeCompare(a.last_seen)),
)

const editing = ref<NetworkDevice | null>(null)
const name = ref('')
const saving = ref(false)
const error = ref('')

function open(d: NetworkDevice) {
  editing.value = d
  name.value = d.name
  error.value = ''
}

async function save() {
  if (!editing.value) return
  saving.value = true
  error.value = ''
  try {
    await devices.rename(editing.value.id, name.value, true)
    editing.value = null
    await devices.fetchAll()
  } catch (e) {
    error.value = errorText(e, t('assets.saveFailed'))
  } finally {
    saving.value = false
  }
}

async function forget() {
  if (!editing.value) return
  if (!window.confirm(t('devices.forgetConfirm'))) return
  saving.value = true
  error.value = ''
  try {
    await devices.forget(editing.value.id)
    editing.value = null
    await devices.fetchAll()
  } catch (e) {
    error.value = errorText(e, t('assets.removeFailed'))
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <div>
    <h1>{{ t('devices.title') }}</h1>
    <p class="subtitle">{{ t('devices.lead') }}</p>

    <p v-if="loading" class="hint">{{ t('common.loading') }}</p>
    <div v-else-if="!ready" class="notice">
      {{ t('devices.notRunning') }} <router-link to="/modules">{{ t('mesh.store') }}</router-link>.
    </div>
    <div v-else-if="loadError" class="notice">{{ loadError }} <button class="secondary" @click="load">{{ t('common.retry') }}</button></div>

    <template v-else>
      <div class="summary">
        <span class="pill" :class="devices.fresh ? 'pill-warn' : 'pill-neutral'">{{ t('devices.new', { n: devices.fresh }) }}</span>
        <span class="pill pill-neutral">{{ t('devices.online', { n: devices.online }) }}</span>
        <span class="pill pill-neutral">{{ t('devices.known', { n: devices.devices.length }) }}</span>
      </div>

      <p v-if="!devices.scanner.at" class="notice">
        {{ t('devices.noReport') }}
      </p>
      <p v-else-if="!devices.scanner.ok" class="notice bad">
        {{ t('devices.stale', { when: ago(devices.scanner.at) }) }}
      </p>
      <p v-else class="hint">
        {{ t('devices.scanning', { subnet: devices.scanner.subnet || t('devices.officeNetwork'), when: ago(devices.scanner.at) }) }}
      </p>

      <div class="toolbar">
        <input v-model="query" type="search" class="search" :placeholder="t('devices.searchPlaceholder')" :aria-label="t('devices.searchLabel')" />
      </div>

      <div v-if="!shown.length" class="card empty">
        <template v-if="query">{{ t('devices.noMatch', { q: query }) }}</template>
        <template v-else>{{ t('devices.empty') }}</template>
      </div>

      <div v-else class="table-wrap card">
        <table class="devices-table">
          <thead>
            <tr>
              <th>{{ t('devices.device') }}</th>
              <th>{{ t('devices.status') }}</th>
              <th>{{ t('devices.address') }}</th>
              <th>{{ t('devices.lastSeen') }}</th>
              <th></th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="d in shown" :key="d.id" :class="{ fresh: !d.approved }" tabindex="0" @click="open(d)" @keydown.enter="open(d)">
              <td>
                <strong dir="auto">{{ deviceTitle(d) }}</strong>
                <div v-if="d.name && d.vendor" class="sub">{{ d.vendor }}</div>
              </td>
              <td>
                <span v-if="!d.approved" class="pill pill-warn">{{ t('devices.newPill') }}</span>
                <span class="pill" :class="d.online ? 'pill-good' : 'pill-neutral'">{{ d.online ? t('devices.onlinePill') : t('devices.offlinePill') }}</span>
              </td>
              <td class="mono"><bdi dir="ltr">{{ d.ip || '—' }}</bdi><div class="sub"><bdi dir="ltr">{{ d.mac }}</bdi></div></td>
              <td>{{ d.online ? t('devices.now') : ago(d.last_seen) }}</td>
              <td class="act"><button v-if="!d.approved" type="button" class="small" @click.stop="open(d)">{{ t('devices.approve') }}</button></td>
            </tr>
          </tbody>
        </table>
      </div>

      <div v-if="editing" class="modal-backdrop" @click.self="editing = null">
        <form class="modal card" @submit.prevent="save">
          <h2>{{ editing.approved ? t('devices.editTitle') : t('devices.approveTitle') }}</h2>
          <p class="facts">
            <bdi dir="ltr">{{ editing.ip }} · {{ editing.mac }}</bdi><br />
            {{ editing.vendor || t('devices.makerUnknown') }}<template v-if="editing.private_mac"> {{ t('devices.privateMac') }}</template><br />
            {{ t('devices.firstSeen', { when: ago(editing.first_seen) }) }}
          </p>
          <label>
            {{ t('common.name') }}
            <input v-model="name" type="text" autofocus :placeholder="t('devices.namePlaceholder')" />
          </label>
          <p v-if="error" class="error-message">{{ error }}</p>
          <div class="modal-actions">
            <button type="submit" :disabled="saving">{{ saving ? t('common.saving') : editing.approved ? t('common.save') : t('devices.approve') }}</button>
            <button type="button" class="secondary" @click="editing = null">{{ t('common.cancel') }}</button>
            <button type="button" class="danger" :disabled="saving" @click="forget">{{ t('devices.forget') }}</button>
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
  padding: 0.8rem 1rem;
  max-width: 36rem;
  color: var(--text-dim);
  font-size: 0.9rem;
}
.notice.bad {
  border-color: var(--danger-text);
  color: var(--danger-text);
}
.summary {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem;
  margin-bottom: 1rem;
}
.toolbar {
  display: flex;
  gap: 0.6rem;
  margin: 0.75rem 0 1rem;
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
.devices-table {
  border-collapse: collapse;
  width: 100%;
}
.devices-table th {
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
.devices-table td {
  padding: 0.6rem 0.8rem;
  border-bottom: 1px solid var(--border);
  vertical-align: middle;
}
.devices-table tbody tr {
  cursor: pointer;
}
.devices-table tbody tr:last-child td {
  border-bottom: 0;
}
.devices-table .pill + .pill {
  margin-inline-start: 0.3rem;
}
.sub {
  font-size: 0.78rem;
  color: var(--text-faint);
  font-family: var(--font-mono, monospace);
}
td > .sub:not(.mono) {
  font-family: inherit;
}
.mono {
  font-family: var(--font-mono, monospace);
  font-size: 0.85rem;
}
.act {
  text-align: end;
  white-space: nowrap;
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
  padding: 1.25rem 1.4rem;
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
}
.modal h2 {
  font-size: 1.05rem;
  margin: 0 0 0.25rem;
}
.facts {
  font-size: 0.82rem;
  color: var(--text-dim);
  margin: 0;
  line-height: 1.5;
}
.modal label {
  display: flex;
  flex-direction: column;
  gap: 0.3rem;
  font-size: 0.85rem;
  font-weight: 500;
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

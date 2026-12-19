<script setup lang="ts">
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
    loadError.value = errorText(e, "Couldn't load the device list. Try again.")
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
    error.value = errorText(e, "Couldn't save. Try again.")
  } finally {
    saving.value = false
  }
}

async function forget() {
  if (!editing.value) return
  if (!window.confirm(`Forget this device? If it is still on the network it will show up as new again.`)) return
  saving.value = true
  error.value = ''
  try {
    await devices.forget(editing.value.id)
    editing.value = null
    await devices.fetchAll()
  } catch (e) {
    error.value = errorText(e, "Couldn't remove it. Try again.")
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <div>
    <h1>Network devices</h1>
    <p class="subtitle">Everything that has connected to the office network. Give each device you recognise a name; anything you haven't approved shows as new.</p>

    <p v-if="loading" class="hint">Loading…</p>
    <div v-else-if="!ready" class="notice">
      The Network devices module isn't running. Install or start it in the
      <router-link to="/modules">Module Store</router-link>.
    </div>
    <div v-else-if="loadError" class="notice">{{ loadError }} <button class="secondary" @click="load">Retry</button></div>

    <template v-else>
      <div class="summary">
        <span class="pill" :class="devices.fresh ? 'pill-warn' : 'pill-neutral'">{{ devices.fresh }} new</span>
        <span class="pill pill-neutral">{{ devices.online }} online now</span>
        <span class="pill pill-neutral">{{ devices.devices.length }} known</span>
      </div>

      <p v-if="!devices.scanner.at" class="notice">
        The scanner hasn't reported yet. The first scan takes a minute or two after the module starts.
      </p>
      <p v-else-if="!devices.scanner.ok" class="notice bad">
        The scanner hasn't reported for a while, so this list may be out of date (last scan {{ ago(devices.scanner.at) }}).
      </p>
      <p v-else class="hint">
        Scanning {{ devices.scanner.subnet || 'the office network' }} · last scan {{ ago(devices.scanner.at) }}. A separate guest network isn't covered.
      </p>

      <div class="toolbar">
        <input v-model="query" type="search" class="search" placeholder="Search name, maker, address" aria-label="Search devices" />
      </div>

      <div v-if="!shown.length" class="card empty">
        <template v-if="query">Nothing matches “{{ query }}”.</template>
        <template v-else>No devices yet. They are listed here after the first scan.</template>
      </div>

      <div v-else class="table-wrap card">
        <table class="devices-table">
          <thead>
            <tr>
              <th>Device</th>
              <th>Status</th>
              <th>Address</th>
              <th>Last seen</th>
              <th></th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="d in shown" :key="d.id" :class="{ fresh: !d.approved }" tabindex="0" @click="open(d)" @keydown.enter="open(d)">
              <td>
                <strong>{{ deviceTitle(d) }}</strong>
                <div v-if="d.name && d.vendor" class="sub">{{ d.vendor }}</div>
              </td>
              <td>
                <span v-if="!d.approved" class="pill pill-warn">New</span>
                <span class="pill" :class="d.online ? 'pill-good' : 'pill-neutral'">{{ d.online ? 'Online' : 'Offline' }}</span>
              </td>
              <td class="mono">{{ d.ip || '—' }}<div class="sub">{{ d.mac }}</div></td>
              <td>{{ d.online ? 'now' : ago(d.last_seen) }}</td>
              <td class="act"><button v-if="!d.approved" type="button" class="small" @click.stop="open(d)">Approve</button></td>
            </tr>
          </tbody>
        </table>
      </div>

      <div v-if="editing" class="modal-backdrop" @click.self="editing = null">
        <form class="modal card" @submit.prevent="save">
          <h2>{{ editing.approved ? 'Edit device' : 'Approve this device' }}</h2>
          <p class="facts">
            {{ editing.ip }} · {{ editing.mac }}<br />
            {{ editing.vendor || 'Maker unknown' }}<template v-if="editing.private_mac"> · uses a private address, which is typical of a phone and changes between networks</template><br />
            First seen {{ ago(editing.first_seen) }}
          </p>
          <label>
            Name
            <input v-model="name" type="text" autofocus placeholder="e.g. Sara's laptop, Front desk printer" />
          </label>
          <p v-if="error" class="error-message">{{ error }}</p>
          <div class="modal-actions">
            <button type="submit" :disabled="saving">{{ saving ? 'Saving…' : editing.approved ? 'Save' : 'Approve' }}</button>
            <button type="button" class="secondary" @click="editing = null">Cancel</button>
            <button type="button" class="danger" :disabled="saving" @click="forget">Forget</button>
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
  margin-left: 0.3rem;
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
  text-align: right;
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
  margin-left: auto;
  color: var(--danger-text);
  border-color: var(--danger-text);
  background: transparent;
}
</style>

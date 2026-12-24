<script setup lang="ts">
import { t, tn, formatDateTime } from '../i18n'
import { onMounted, reactive, ref } from 'vue'
import { api } from '../api/client'
import { useModulesStore } from '../stores/modules'
import { moduleName } from '../i18n/modules'

interface AuditEntry {
  id: number
  at: string
  actor: string
  actor_kind: string
  action: string
  target: string
  ip: string
  status: number
  detail: string
}

const PAGE = 100
const tab = ref<'activity' | 'system' | 'output'>('activity')

interface SystemEvent {
  id: number
  at: string
  level: string
  source: string
  message: string
}
const events = ref<SystemEvent[]>([])
const sysTotal = ref(0)
const sysOffset = ref(0)
const sysSources = ref<string[]>([])
const sysLoading = ref(false)
const sysError = ref('')
const sysFilter = reactive({ level: '', source: '', search: '', from: '', to: '' })
const entries = ref<AuditEntry[]>([])
const total = ref(0)
const offset = ref(0)
const loading = ref(false)
const error = ref('')
const filter = reactive({ actor: '', action: '', from: '', to: '' })
const verifyResult = ref<{ ok: boolean; checked: number; broke_at?: number; missing?: boolean } | null>(null)
const verifying = ref(false)

function query(extra: Record<string, string | number> = {}) {
  const p = new URLSearchParams()
  for (const [k, v] of Object.entries<string | number>({ ...filter, ...extra })) if (v !== '' && v !== 0) p.set(k, String(v))
  const s = p.toString()
  return s ? `?${s}` : ''
}

async function load() {
  loading.value = true
  error.value = ''
  try {
    const res = await api.get<{ entries: AuditEntry[]; total: number }>(`/audit${query({ limit: PAGE, offset: offset.value })}`)
    entries.value = res.entries ?? []
    total.value = res.total
  } catch {
    error.value = t('logs.activityFailed')
  } finally {
    loading.value = false
  }
}

function search() {
  offset.value = 0
  load()
}

function page(delta: number) {
  offset.value = Math.max(0, offset.value + delta * PAGE)
  load()
}

async function verify() {
  verifying.value = true
  try {
    verifyResult.value = await api.get('/audit/verify')
  } catch {
    error.value = t('logs.checkFailed')
  } finally {
    verifying.value = false
  }
}

// A plain navigation: the browser sends the session cookie and saves the file.
function download() {
  window.location.href = `/api/audit/export${query()}`
}

function when(iso: string) {
  return formatDateTime(iso)
}

function ok(status: number) {
  return status === 0 || status < 400
}

function sysQuery(extra: Record<string, string | number> = {}) {
  const p = new URLSearchParams()
  for (const [k, v] of Object.entries<string | number>({ ...sysFilter, ...extra })) if (v !== '' && v !== 0) p.set(k, String(v))
  const q = p.toString()
  return q ? `?${q}` : ''
}

async function loadSystem() {
  sysLoading.value = true
  sysError.value = ''
  try {
    const res = await api.get<{ entries: SystemEvent[]; total: number; sources: string[] }>(
      `/system-log${sysQuery({ limit: PAGE, offset: sysOffset.value })}`,
    )
    events.value = res.entries ?? []
    sysTotal.value = res.total
    sysSources.value = res.sources ?? []
  } catch {
    sysError.value = t('logs.systemFailed')
  } finally {
    sysLoading.value = false
  }
}

function searchSystem() {
  sysOffset.value = 0
  loadSystem()
}

function pageSystem(delta: number) {
  sysOffset.value = Math.max(0, sysOffset.value + delta * PAGE)
  loadSystem()
}

function downloadSystem() {
  window.location.href = `/api/system-log/export${sysQuery()}`
}

const modules = useModulesStore()
const outputFor = ref('platform')
const outputLines = ref(300)
const outputText = ref('')
const outputLoading = ref(false)
const outputError = ref('')

// Modules that have containers to read: anything installed.
function installedModules() {
  return modules.catalog.filter((m) => {
    const st = modules.statuses[m.id]?.status
    return st && st !== 'not_installed'
  })
}

async function loadOutput() {
  outputLoading.value = true
  outputError.value = ''
  try {
    const res = await fetch(`/api/modules/${encodeURIComponent(outputFor.value)}/logs?lines=${outputLines.value}`, {
      credentials: 'include',
    })
    if (!res.ok) throw new Error(String(res.status))
    outputText.value = await res.text()
  } catch {
    outputText.value = ''
    outputError.value = t('logs.outputFailed')
  } finally {
    outputLoading.value = false
  }
}

function downloadOutput() {
  window.location.href = `/api/modules/${encodeURIComponent(outputFor.value)}/logs?lines=5000&download=true`
}

async function showOutput() {
  tab.value = 'output'
  if (modules.catalog.length === 0) await modules.fetchAll()
  loadOutput()
}

function showSystem() {
  tab.value = 'system'
  loadSystem()
}

onMounted(load)
</script>

<template>
  <div>
    <h1>{{ t('nav.logs') }}</h1>
    <div class="tabs">
      <button :class="tab === 'activity' ? 'tab on' : 'tab'" @click="tab = 'activity'">{{ t('logs.activity') }}</button>
      <button :class="tab === 'system' ? 'tab on' : 'tab'" @click="showSystem">{{ t('logs.system') }}</button>
      <button :class="tab === 'output' ? 'tab on' : 'tab'" @click="showOutput">{{ t('logs.output') }}</button>
    </div>

    <template v-if="tab === 'activity'">
    <p class="subtitle">
      {{ t('logs.activityHint') }}
    </p>

    <form class="filters" @submit.prevent="search">
      <label>{{ t('logs.who') }} <input v-model="filter.actor" type="text" :placeholder="t('logs.nameOrEmail')" /></label>
      <label>{{ t('logs.action') }} <input v-model="filter.action" type="text" :placeholder="t('logs.actionExample')" /></label>
      <label>{{ t('logs.fromDate') }} <input v-model="filter.from" type="date" /></label>
      <label>{{ t('logs.toDate') }} <input v-model="filter.to" type="date" /></label>
      <button type="submit">{{ t('common.search') }}</button>
      <button type="button" class="secondary" @click="download">{{ t('logs.csv') }}</button>
      <button type="button" class="secondary" :disabled="verifying" @click="verify">
        {{ verifying ? t('store.checking') : t('logs.verify') }}
      </button>
    </form>

    <p v-if="verifyResult && verifyResult.ok" class="result good">
      {{ tn('logs.intact', verifyResult.checked) }}
    </p>
    <p v-else-if="verifyResult" class="result bad">
      <template v-if="verifyResult.missing">{{ t('logs.removed', { id: String(verifyResult.broke_at) }) }}</template>
      <template v-else>{{ t('logs.changed', { id: String(verifyResult.broke_at) }) }}</template>
      {{ t('logs.tampered') }}
    </p>
    <p v-if="error" class="result bad">{{ error }}</p>

    <p v-if="!loading && entries.length === 0 && !error" class="hint">{{ t('logs.nothing') }}</p>
    <table v-else class="logs-table">
      <thead>
        <tr>
          <th>{{ t('logs.when') }}</th>
          <th>{{ t('logs.who') }}</th>
          <th>{{ t('logs.action') }}</th>
          <th>{{ t('logs.target') }}</th>
          <th>{{ t('logs.from') }}</th>
          <th>{{ t('logs.result') }}</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="e in entries" :key="e.id">
          <td class="nowrap">{{ when(e.at) }}</td>
          <td>
            {{ e.actor || '—' }}
            <span v-if="e.actor_kind" class="hint">{{ e.actor_kind }}</span>
          </td>
          <td>{{ e.action }}</td>
          <td>{{ e.target || '' }}</td>
          <td>{{ e.ip }}</td>
          <td><span class="pill" :class="ok(e.status) ? 'pill-good' : 'pill-bad'">{{ e.status || 'ok' }}</span></td>
        </tr>
      </tbody>
    </table>

    <div v-if="total > PAGE" class="pager">
      <button class="secondary" :disabled="offset === 0" @click="page(-1)">{{ t('logs.newer') }}</button>
      <span class="hint">{{ t('logs.range', { from: offset + 1, to: Math.min(offset + PAGE, total), total }) }}</span>
      <button class="secondary" :disabled="offset + PAGE >= total" @click="page(1)">{{ t('logs.older') }}</button>
    </div>
    </template>

    <template v-else-if="tab === 'output'">
      <p class="subtitle">
        {{ t('logs.outputHint') }}
      </p>
      <form class="filters" @submit.prevent="loadOutput">
        <label>
          {{ t('logs.module') }}
          <select v-model="outputFor" @change="loadOutput">
            <option value="platform">{{ t('logs.platform') }}</option>
            <option v-for="m in installedModules()" :key="m.id" :value="m.id">{{ moduleName(m) }}</option>
          </select>
        </label>
        <label>
          {{ t('logs.lines') }}
          <select v-model.number="outputLines" @change="loadOutput">
            <option :value="100">100</option>
            <option :value="300">300</option>
            <option :value="1000">1000</option>
          </select>
        </label>
        <button type="submit" :disabled="outputLoading">{{ outputLoading ? t('common.loading') : t('logs.refresh') }}</button>
        <button type="button" class="secondary" @click="downloadOutput">{{ t('common.download') }}</button>
      </form>
      <p v-if="outputError" class="result bad">{{ outputError }}</p>
      <pre class="output" dir="ltr">{{ outputText }}</pre>
    </template>

    <template v-else>
      <p class="subtitle">
        {{ t('logs.systemHint') }}
      </p>
      <form class="filters" @submit.prevent="searchSystem">
        <label>
          {{ t('contacts.show') }}
          <select v-model="sysFilter.level">
            <option value="">{{ t('logs.everything') }}</option>
            <option value="warn">{{ t('logs.warnings') }}</option>
            <option value="error">{{ t('logs.errors') }}</option>
          </select>
        </label>
        <label>
          {{ t('logs.source') }}
          <select v-model="sysFilter.source">
            <option value="">{{ t('logs.everywhere') }}</option>
            <option v-for="src in sysSources" :key="src" :value="src">{{ src }}</option>
          </select>
        </label>
        <label>{{ t('logs.contains') }} <input v-model="sysFilter.search" type="text" /></label>
        <label>{{ t('logs.fromDate') }} <input v-model="sysFilter.from" type="date" /></label>
        <label>{{ t('logs.toDate') }} <input v-model="sysFilter.to" type="date" /></label>
        <button type="submit">{{ t('common.search') }}</button>
        <button type="button" class="secondary" @click="downloadSystem">{{ t('logs.csv') }}</button>
      </form>
      <p v-if="sysError" class="result bad">{{ sysError }}</p>
      <p v-if="!sysLoading && events.length === 0 && !sysError" class="hint">{{ t('logs.nothing') }}</p>
      <table v-else class="logs-table">
        <thead>
          <tr>
            <th>{{ t('logs.when') }}</th>
            <th>{{ t('logs.level') }}</th>
            <th>{{ t('logs.source') }}</th>
            <th>{{ t('logs.happened') }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="e in events" :key="e.id">
            <td class="nowrap">{{ when(e.at) }}</td>
            <td>
              <span class="pill" :class="e.level === 'error' ? 'pill-bad' : e.level === 'warn' ? 'pill-warn' : 'pill-neutral'">{{ e.level }}</span>
            </td>
            <td>{{ e.source }}</td>
            <td class="message" dir="auto">{{ e.message }}</td>
          </tr>
        </tbody>
      </table>
      <div v-if="sysTotal > PAGE" class="pager">
        <button class="secondary" :disabled="sysOffset === 0" @click="pageSystem(-1)">{{ t('logs.newer') }}</button>
        <span class="hint">{{ t('logs.range', { from: sysOffset + 1, to: Math.min(sysOffset + PAGE, sysTotal), total: sysTotal }) }}</span>
        <button class="secondary" :disabled="sysOffset + PAGE >= sysTotal" @click="pageSystem(1)">{{ t('logs.older') }}</button>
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
  margin: 0 0 1.5rem;
}
.filters {
  display: flex;
  gap: 0.75rem;
  align-items: flex-end;
  flex-wrap: wrap;
  margin-bottom: 1rem;
}
.filters label {
  display: flex;
  flex-direction: column;
  gap: 0.25rem;
  font-size: 0.8rem;
  color: var(--text-dim);
}
.result {
  padding: 0.6rem 0.9rem;
  border-radius: 10px;
  font-size: 0.9rem;
  margin: 0 0 1rem;
}
.result.good {
  color: var(--success-text);
  background: var(--success-bg);
}
.result.bad {
  color: var(--danger-text, #b42318);
  border: 1px solid currentColor;
}
.logs-table {
  width: 100%;
  border-collapse: collapse;
  margin-bottom: 1rem;
}
.logs-table th {
  text-align: start;
  padding: 0.6rem 0.7rem;
  font-family: var(--font-ui);
  font-size: 0.72rem;
  text-transform: uppercase;
  letter-spacing: 0.05em;
  color: var(--text-faint);
  border-bottom: 1px solid var(--border);
}
.logs-table td {
  padding: 0.5rem 0.7rem;
  border-bottom: 1px solid var(--border);
  font-size: 0.9rem;
}
.nowrap {
  white-space: nowrap;
}
.hint {
  font-size: 0.78rem;
  color: var(--text-faint);
}
.tabs {
  display: flex;
  gap: 0.25rem;
  margin: 0.5rem 0 1rem;
  border-bottom: 1px solid var(--border);
}
.tab {
  background: none;
  border: none;
  border-bottom: 2px solid transparent;
  border-radius: 0;
  padding: 0.5rem 1rem;
  color: var(--text-dim);
}
.tab.on {
  color: var(--text);
  border-bottom-color: var(--text);
}
.output {
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: 10px;
  padding: 0.75rem 1rem;
  font-size: 0.78rem;
  line-height: 1.45;
  max-height: 32rem;
  overflow: auto;
  white-space: pre-wrap;
  word-break: break-all;
}
.message {
  word-break: break-word;
}
.pager {
  display: flex;
  gap: 1rem;
  align-items: center;
}
.filters {
  padding: 1rem;
  border: 1px solid var(--border);
  border-radius: 12px;
  background: var(--surface);
}
.filters label, .filters input, .filters select { min-width: 0; max-width: 100%; }
.tabs { overflow-x: auto; }
.tab { white-space: nowrap; }
.tab:hover:not(:disabled) {
  color: var(--accent);
  background: var(--accent-soft);
}
.tab.on { color: var(--accent); border-bottom-color: var(--accent); }
.logs-table {
  background: var(--surface);
  border: 1px solid var(--border);
}
.logs-table th { background: var(--surface-hover); color: var(--text-dim); }
@media (max-width: 900px) {
  .logs-table { display: block; overflow-x: auto; }
  .logs-table td.message { min-width: 12rem; }
}
</style>

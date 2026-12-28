<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { t } from '../i18n'
import { moduleName } from '../i18n/modules'
import { api, errorText } from '../api/client'
import { useModulesStore } from '../stores/modules'
import type { JoinCommand, SecondServer } from '../api/types'

const modules = useModulesStore()
const servers = ref<SecondServer[]>([])
const loading = ref(true)
const loadError = ref('')
const name = ref('')
const busy = ref(false)
const error = ref('')
const join = ref<JoinCommand | null>(null)

async function refresh() {
  try {
    servers.value = (await api.get<{ servers: SecondServer[] }>('/servers')).servers
    loadError.value = ''
    // The command has done its job once that server has connected.
    if (join.value && servers.value.find((s) => s.id === join.value?.id)?.status === 'online') join.value = null
  } catch (e) {
    loadError.value = errorText(e, t('servers.loadFailed'))
  } finally {
    loading.value = false
  }
}

let timer: ReturnType<typeof setInterval> | undefined
onMounted(() => {
  refresh()
  modules.refreshStatus()
  timer = setInterval(refresh, 5000)
})
onBeforeUnmount(() => clearInterval(timer))

async function act(action: () => Promise<void>) {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    await action()
    await refresh()
  } catch (e) {
    error.value = errorText(e, t('servers.failed'))
  } finally {
    busy.value = false
  }
}

// The new server calls back to the address this page is open on.
const panel_url = window.location.origin

const add = () => act(async () => {
  join.value = await api.post<JoinCommand>('/servers', { name: name.value, panel_url })
  name.value = ''
})

const reconnect = (s: SecondServer) => act(async () => {
  join.value = await api.post<JoinCommand>(`/servers/${s.id}/command`, { panel_url })
})

const remove = (s: SecondServer) => act(async () => {
  if (!confirm(t('servers.confirmRemove', { name: s.name }))) return
  await api.delete(`/servers/${s.id}`)
  if (join.value?.id === s.id) join.value = null
})

const joinName = computed(() => servers.value.find((s) => s.id === join.value?.id)?.name ?? '')

function placed(s: SecondServer) {
  return s.modules.map((id) => {
    const m = modules.catalog.find((c) => c.id === id)
    return m ? moduleName(m) : id
  }).join(', ')
}
</script>

<template>
  <div>
    <h1>{{ t('servers.title') }}</h1>
    <p class="subtitle">{{ t('servers.lead') }}</p>

    <form class="add" @submit.prevent="add">
      <input v-model.trim="name" type="text" maxlength="40" required :placeholder="t('servers.namePlaceholder')" :aria-label="t('servers.name')" />
      <button type="submit" :disabled="busy || !name">{{ t('servers.add') }}</button>
    </form>
    <p v-if="error" role="alert" class="error-message">{{ error }}</p>

    <div v-if="join" class="card command">
      <h2>{{ t('servers.connectTitle', { name: joinName }) }}</h2>
      <p>{{ t('servers.connectSteps', { minutes: join.minutes }) }}</p>
      <code dir="ltr">{{ join.command }}</code>
      <p class="hint">{{ t('servers.connectNeeds') }}</p>
    </div>

    <p v-if="loading" class="hint">{{ t('common.loading') }}</p>
    <p v-else-if="loadError" class="error-message">{{ loadError }} <button class="secondary" @click="refresh">{{ t('common.retry') }}</button></p>
    <div v-else-if="!servers.length" class="card empty">{{ t('servers.empty') }}</div>

    <div v-else class="table-wrap card">
      <table>
        <thead>
          <tr>
            <th>{{ t('servers.name') }}</th>
            <th>{{ t('servers.status') }}</th>
            <th>{{ t('servers.address') }}</th>
            <th>{{ t('servers.modules') }}</th>
            <th>{{ t('servers.freeDisk') }}</th>
            <th></th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="s in servers" :key="s.id">
            <td><strong dir="auto">{{ s.name }}</strong></td>
            <td>
              <span class="pill" :class="s.status === 'online' ? 'pill-good' : s.status === 'offline' ? 'pill-bad' : 'pill-neutral'">{{ t(`servers.${s.status}`) }}</span>
            </td>
            <td><bdi dir="ltr">{{ s.address || '—' }}</bdi></td>
            <td>{{ placed(s) || '—' }}</td>
            <td><bdi dir="ltr">{{ s.free_disk_gb ? `${s.free_disk_gb} GB` : '—' }}</bdi></td>
            <td class="act">
              <button type="button" class="secondary" :disabled="busy" @click="reconnect(s)">{{ t('servers.reconnect') }}</button>
              <button type="button" class="secondary" :disabled="busy || s.modules.length > 0" :title="s.modules.length ? t('servers.removeFirst') : ''" @click="remove(s)">{{ t('servers.remove') }}</button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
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
  max-width: 40rem;
}
.hint {
  font-size: 0.85rem;
  color: var(--text-dim);
}
.add {
  display: flex;
  flex-wrap: wrap;
  gap: 0.6rem;
  margin-bottom: 1rem;
}
.add input {
  min-width: 14rem;
}
.command {
  padding: 1.1rem 1.2rem;
  margin-bottom: 1rem;
}
.command h2 {
  font-size: 1.05rem;
  margin: 0 0 0.35rem;
}
.command code {
  display: block;
  user-select: all;
  /* Spaces must survive copying: the checksum line needs two. */
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  font-size: 0.82rem;
  border: 1px solid var(--border);
  border-radius: 8px;
  padding: 0.7rem 0.8rem;
}
.empty {
  padding: 1.2rem;
  color: var(--text-dim);
}
.table-wrap {
  overflow-x: auto;
  padding: 0;
}
table {
  border-collapse: collapse;
  width: 100%;
}
th,
td {
  text-align: start;
  padding: 0.6rem 0.8rem;
  border-bottom: 1px solid var(--border);
}
th {
  font-size: 0.72rem;
  text-transform: uppercase;
  letter-spacing: 0.05em;
  color: var(--text-faint);
}
tbody tr:last-child td {
  border-bottom: 0;
}
.act {
  text-align: end;
  white-space: nowrap;
}
.act button + button {
  margin-inline-start: 0.4rem;
}
.error-message {
  color: var(--danger-text);
  font-size: 0.85rem;
}
</style>

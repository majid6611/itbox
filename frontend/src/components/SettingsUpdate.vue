<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { t } from '../i18n'
import { api, errorText } from '../api/client'

type Update = { current: string; latest: string; available: boolean; state: string; message: string }

const state = ref<Update | null>(null)
const busy = ref(false)
const confirming = ref(false)
const message = ref('')
let timer: ReturnType<typeof setTimeout> | undefined
let gone = false
// The release this page saw start installing: once it runs, the page reloads.
let wanted = ''

const running = computed(() => state.value?.state === 'running')

async function load() {
  try {
    const next = await api.get<Update>('/platform/update')
    if (wanted && next.current === wanted && next.state !== 'running') {
      window.location.reload()
      return
    }
    state.value = next
    if (next.state === 'running') wanted = next.latest
  } catch {
    // The panel restarts during an update, so keep what is shown and ask again.
  }
  clearTimeout(timer)
  if (!gone && state.value?.state === 'running') timer = setTimeout(() => void load(), 5000)
}

async function start() {
  confirming.value = false
  busy.value = true
  message.value = ''
  try {
    state.value = await api.post<Update>('/platform/update')
    wanted = state.value.latest
    timer = setTimeout(() => void load(), 5000)
  } catch (e) {
    message.value = errorText(e, t('update.failed'))
  } finally {
    busy.value = false
  }
}

onMounted(() => void load())
onUnmounted(() => {
  gone = true
  clearTimeout(timer)
})
</script>

<template>
  <section v-if="state" class="card" aria-labelledby="update-title">
    <h2 id="update-title">{{ t('update.title') }}</h2>
    <p class="hint">{{ t('update.current', { version: state.current }) }}</p>
    <p v-if="running" class="on" role="status">{{ t('update.running') }}</p>
    <template v-else-if="state.available">
      <p class="on">{{ t('update.available', { version: state.latest }) }}</p>
      <template v-if="confirming">
        <p class="hint">{{ t('update.warning') }}</p>
        <div class="actions">
          <button type="button" data-testid="update-confirm" :disabled="busy" @click="start">{{ t('update.confirm') }}</button>
          <button type="button" class="ghost" @click="confirming = false">{{ t('update.cancel') }}</button>
        </div>
      </template>
      <div v-else class="actions">
        <button type="button" data-testid="update-start" :disabled="busy" @click="confirming = true">{{ t('update.button') }}</button>
      </div>
    </template>
    <p v-else class="hint">{{ t('update.newest') }}</p>
    <p v-if="state.state === 'failed' && !confirming" class="status" role="alert">{{ state.message }}</p>
    <p v-if="message" class="status" role="alert">{{ message }}</p>
  </section>
</template>

<style scoped>
.card {
  padding: clamp(1rem, 3vw, 1.5rem);
  border: 1px solid var(--border);
  border-radius: 14px;
  background: var(--surface);
  box-shadow: var(--shadow-card);
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
}
h2 {
  margin: 0;
  font-size: 1rem;
}
.hint,
.on {
  margin: 0;
  font-size: 0.85rem;
  color: var(--text-dim);
  line-height: 1.55;
}
.on {
  color: var(--text);
}
.actions {
  display: flex;
  flex-wrap: wrap;
  gap: 0.75rem;
}
.status {
  margin: 0;
  font-size: 0.85rem;
  color: var(--danger-text);
}
</style>

<script setup lang="ts">
import { t, formatTime } from '../i18n'
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { api, errorText } from '../api/client'

type Access = { available: boolean; active: boolean; expires_at: string; code: string; claimed: boolean; technician?: string }

const state = ref<Access | null>(null)
const busy = ref(false)
const message = ref('')
const checkFailed = ref(false)
let timer: ReturnType<typeof setInterval> | undefined

const until = computed(() => {
  const d = state.value?.expires_at ? new Date(state.value.expires_at) : null
  return d && !isNaN(d.getTime()) ? formatTime(d, { hour: '2-digit', minute: '2-digit' }) : ''
})

async function load() {
  try {
    state.value = await api.get<Access>('/support/access')
    checkFailed.value = false
  } catch {
    // Keep what is shown (the next poll tries again), but say so rather than
    // leave a button that looks dead.
    if (!state.value) checkFailed.value = true
  }
}

async function act(run: () => Promise<Access>, failure: string) {
  if (busy.value) return
  busy.value = true
  message.value = ''
  try {
    state.value = await run()
  } catch (e) {
    message.value = errorText(e, failure)
  } finally {
    busy.value = false
  }
}

const allow = () => act(() => api.post<Access>('/support/access'), t('access.allowFailed'))
const stop = () => act(() => api.delete<Access>('/support/access'), t('access.stopFailed'))

onMounted(() => {
  void load()
  // Cheap while idle; while on it shows when support has used the code or the time is up.
  timer = setInterval(() => void load(), 10000)
})
onUnmounted(() => clearInterval(timer))
</script>

<template>
  <section class="card" aria-labelledby="access-title">
    <h2 id="access-title">{{ t('access.title') }}</h2>
    <template v-if="state && !state.available">
      <p class="hint">{{ t('access.needKey') }}</p>
    </template>
    <template v-else-if="state?.active">
      <p class="on" role="status">
        <strong>{{ t('access.on') }}</strong><span v-if="until"> {{ t('access.until', { time: until }) }}</span>
      </p>
      <div v-if="state.code" class="code-box">
        <span class="hint">{{ t('access.tellCode') }}</span>
        <span class="code" dir="ltr" data-testid="access-code">{{ state.code }}</span>
      </div>
      <p v-else-if="state.claimed" class="hint">{{ state.technician ? t('access.claimedBy', { name: state.technician }) : t('access.claimed') }}</p>
      <p class="hint">{{ t('access.onHint') }}</p>
      <div class="actions"><button type="button" class="stop" :disabled="busy" @click="stop">{{ busy ? t('access.stopping') : t('access.stop') }}</button></div>
    </template>
    <template v-else>
      <p class="hint">{{ t('access.offHint') }}</p>
      <div class="actions"><button type="button" :disabled="busy" @click="allow">{{ busy ? t('access.starting') : t('access.allow') }}</button></div>
    </template>
    <p v-if="checkFailed && !state" class="hint">{{ t('access.checkFailed') }}</p>
    <p v-if="message" class="status failed" role="alert">{{ message }}</p>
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
.code-box {
  display: flex;
  flex-direction: column;
  gap: 0.25rem;
}
.code {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 1.8rem;
  font-weight: 700;
  letter-spacing: 0.12em;
}
.actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 1rem;
}
.status {
  margin: 0;
  font-size: 0.85rem;
}
.status.failed {
  color: var(--danger-text);
}
</style>

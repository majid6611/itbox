<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { api, errorText } from '../api/client'

type Access = { available: boolean; active: boolean; expires_at: string; code: string; claimed: boolean }

const state = ref<Access | null>(null)
const busy = ref(false)
const message = ref('')
const checkFailed = ref(false)
let timer: ReturnType<typeof setInterval> | undefined

const until = computed(() => {
  const d = state.value?.expires_at ? new Date(state.value.expires_at) : null
  return d && !isNaN(d.getTime()) ? d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }) : ''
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

const allow = () => act(() => api.post<Access>('/support/access'), 'Could not allow support access. Try again.')
const stop = () => act(() => api.delete<Access>('/support/access'), 'Could not stop support access. Try again.')

onMounted(() => {
  void load()
  // Cheap while idle; while on it shows when support has used the code or the time is up.
  timer = setInterval(() => void load(), 10000)
})
onUnmounted(() => clearInterval(timer))
</script>

<template>
  <section class="card" aria-labelledby="access-title">
    <h2 id="access-title">Let support connect</h2>
    <template v-if="state && !state.available">
      <p class="hint">Support access needs a licence key. Enter it in About first.</p>
    </template>
    <template v-else-if="state?.active">
      <p class="on" role="status">
        <strong>Support access is on</strong><span v-if="until"> until {{ until }}</span>
      </p>
      <div v-if="state.code" class="code-box">
        <span class="hint">Tell support this code:</span>
        <span class="code" data-testid="access-code">{{ state.code }}</span>
      </div>
      <p v-else-if="state.claimed" class="hint">Support has used the code and can connect.</p>
      <p class="hint">Support can see this server's logs and manage its services while this is on. Every use is recorded.</p>
      <div class="actions"><button type="button" class="stop" :disabled="busy" @click="stop">{{ busy ? 'Stopping…' : 'Stop support access' }}</button></div>
    </template>
    <template v-else>
      <p class="hint">
        If support needs to look at this server, you can let them connect for 2 hours. Nothing needs to be opened on your
        network, only you can turn it on, and you can stop it at any time. You will get a code to read to support.
      </p>
      <div class="actions"><button type="button" :disabled="busy" @click="allow">{{ busy ? 'Starting…' : 'Allow support access' }}</button></div>
    </template>
    <p v-if="checkFailed && !state" class="hint">Could not check the current support access status. You can still try to allow it.</p>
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

<script setup lang="ts">
import { ref } from 'vue'
import { api, errorText } from '../api/client'

const busy = ref(false)
const message = ref('')
const failed = ref(false)

async function send() {
  if (busy.value) return
  busy.value = true
  message.value = ''
  failed.value = false
  try {
    await api.post('/support/send')
    message.value = 'Sent. Support can now read it.'
  } catch (e) {
    failed.value = true
    message.value = errorText(e, 'Could not send the file. Try again, or download it and email it.')
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <section class="card">
    <h2>Support</h2>
    <p class="hint">
      If something is wrong and you need help, download this file and send it to support. It lists versions, what is
      running, recent problems and the end of each service's log. Passwords, keys and email addresses are masked — look
      through it before you send it.
    </p>
    <div class="actions">
      <button type="button" :disabled="busy" @click="send">{{ busy ? 'Sending…' : 'Send to support' }}</button>
      <a class="download" href="/api/diagnostics" download>Download the support file</a>
    </div>
    <p class="hint">Sending needs a licence key (see About). Support only sees the same file you can download here.</p>
    <p v-if="message" class="status" :class="{ failed }" :role="failed ? 'alert' : 'status'">{{ message }}</p>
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
.hint {
  margin: 0;
  font-size: 0.85rem;
  color: var(--text-dim);
  line-height: 1.55;
}
.actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 1rem;
}
.download {
  font-weight: 600;
}
.status {
  margin: 0;
  font-size: 0.85rem;
}
.status.failed {
  color: var(--danger-text);
}
</style>

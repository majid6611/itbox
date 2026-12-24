<script setup lang="ts">
import { t } from '../i18n'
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
    message.value = t('support.sent')
  } catch (e) {
    failed.value = true
    message.value = errorText(e, t('support.sendFailed'))
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <section class="card">
    <h2>{{ t('support.title') }}</h2>
    <p class="hint">{{ t('support.hint') }}</p>
    <div class="actions">
      <button type="button" :disabled="busy" @click="send">{{ busy ? t('support.sending') : t('support.send') }}</button>
      <a class="download" href="/api/diagnostics" download>{{ t('support.download') }}</a>
    </div>
    <p class="hint">{{ t('support.needKey') }}</p>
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

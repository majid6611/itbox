<script setup lang="ts">
import { t } from '../i18n'
import { ref, watch } from 'vue'
import Rich from './Rich.vue'
import { useSettingsStore } from '../stores/settings'
import { api, errorText } from '../api/client'

const settings = useSettingsStore()
const url = ref('')
const busy = ref(false)
const message = ref('')
const failed = ref(false)

watch(() => settings.alertWebhook, (v) => (url.value = v), { immediate: true })

async function run(fn: () => Promise<void>, ok: string, fallback: string) {
  busy.value = true
  message.value = ''
  failed.value = false
  try {
    await fn()
    message.value = ok
  } catch (e) {
    failed.value = true
    message.value = errorText(e, fallback)
  } finally {
    busy.value = false
  }
}

const save = () => run(() => settings.saveAlertWebhook(url.value.trim()), url.value.trim() ? t('common.saved') : t('alerts.off'), t('alerts.saveFailed'))
const test = () =>
  run(async () => {
    await api.post('/settings/test-alert')
  }, t('alerts.sent'), t('alerts.sendFailed'))
</script>

<template>
  <section class="card">
    <h2>{{ t('alerts.title') }}</h2>
    <p class="hint"><Rich k="alerts.hint" /></p>
    <input v-model="url" dir="ltr" type="text" placeholder="https://hooks.slack.com/services/…" autocomplete="off" />
    <div class="actions">
      <button :disabled="busy" @click="save">{{ t('common.save') }}</button>
      <button class="secondary" :disabled="busy || !settings.alertWebhook" @click="test">{{ t('alerts.test') }}</button>
      <span v-if="message" :class="failed ? 'bad' : 'ok'">{{ message }}</span>
    </div>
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
input {
  width: 100%;
  font-family: var(--font-mono);
}
.actions {
  display: flex;
  align-items: center;
  gap: 0.75rem;
  flex-wrap: wrap;
}
.ok {
  color: var(--success-text);
  font-size: 0.85rem;
  font-weight: 600;
}
.bad {
  color: var(--danger-text);
  font-size: 0.85rem;
  font-weight: 600;
}
</style>

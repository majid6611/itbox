<script setup lang="ts">
import { ref, watch } from 'vue'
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

const save = () => run(() => settings.saveAlertWebhook(url.value.trim()), url.value.trim() ? 'Saved.' : 'Alerts turned off.', 'Could not save.')
const test = () =>
  run(async () => {
    await api.post('/settings/test-alert')
  }, 'Sent — check your chat channel.', 'Could not send.')
</script>

<template>
  <section class="card">
    <h2>Alerts</h2>
    <p class="hint">
      Get a message in Slack, Teams, Mattermost or Discord when something stops working — and when it's fixed. Paste
      the channel's <strong>incoming webhook</strong> address here. Leave it empty to turn alerts off (problems still
      show on the Overview page).
    </p>
    <input v-model="url" type="text" placeholder="https://hooks.slack.com/services/…" autocomplete="off" />
    <div class="actions">
      <button :disabled="busy" @click="save">Save</button>
      <button class="secondary" :disabled="busy || !settings.alertWebhook" @click="test">Send a test message</button>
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

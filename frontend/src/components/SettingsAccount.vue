<script setup lang="ts">
import { t } from '../i18n'
import { ref } from 'vue'
import { api, errorText } from '../api/client'
import { useAuthStore } from '../stores/auth'
import LanguagePicker from './LanguagePicker.vue'

const auth = useAuthStore()
const current = ref('')
const next = ref('')
const again = ref('')
const busy = ref(false)
const done = ref(false)
const error = ref('')

async function submit() {
  error.value = ''
  done.value = false
  if (next.value !== again.value) {
    error.value = t('password.mismatch')
    return
  }
  busy.value = true
  try {
    await api.post('/auth/password', { current_password: current.value, new_password: next.value })
    done.value = true
    current.value = next.value = again.value = ''
  } catch (e) {
    error.value = errorText(e, t('password.failed'))
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <LanguagePicker :current="auth.language" :save="auth.setLanguage" />
  <section class="card">
    <h2>{{ t('password.adminTitle') }}</h2>
    <p class="hint">
      {{ t('password.adminHint') }}
    </p>
    <form @submit.prevent="submit">
      <label>{{ t('password.current') }}<input v-model="current" type="password" autocomplete="current-password" required /></label>
      <label>{{ t('password.new') }}<input v-model="next" type="password" autocomplete="new-password" minlength="8" required /></label>
      <label>{{ t('password.again') }}<input v-model="again" type="password" autocomplete="new-password" minlength="8" required /></label>
      <div class="actions">
        <button type="submit" :disabled="busy">{{ busy ? t('password.changing') : t('password.change') }}</button>
        <span v-if="done" class="ok">{{ t('password.changed') }}</span>
        <span v-if="error" class="bad">{{ error }}</span>
      </div>
    </form>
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
}
form {
  display: flex;
  flex-direction: column;
  gap: 0.7rem;
  max-width: 22rem;
}
label {
  display: flex;
  flex-direction: column;
  gap: 0.25rem;
  font-size: 0.85rem;
  font-weight: 600;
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

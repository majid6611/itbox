<script setup lang="ts">
import { t } from '../../i18n'
import { ref } from 'vue'
import { ApiError, api } from '../../api/client'
import { usePortalStore } from '../../stores/portal'
import LanguagePicker from '../../components/LanguagePicker.vue'

const portal = usePortalStore()
const current = ref('')
const next = ref('')
const again = ref('')
const busy = ref(false)
const done = ref(false)
const error = ref('')

// The API's error body is JSON ({"detail": "..."}); show just the sentence.
function detail(e: unknown): string {
  if (e instanceof ApiError) {
    try {
      return JSON.parse(e.message).detail || t('password.failed')
    } catch {
      /* fall through */
    }
  }
  return t('password.failed')
}

async function submit() {
  error.value = ''
  done.value = false
  if (next.value !== again.value) {
    error.value = t('password.mismatch')
    return
  }
  busy.value = true
  try {
    await api.post('/portal/me/password', { current_password: current.value, new_password: next.value })
    done.value = true
    current.value = next.value = again.value = ''
  } catch (e) {
    error.value = detail(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div>
    <h1>{{ t('password.yourAccount') }}</h1>
    <p class="subtitle">
      {{ t('password.signedInAs') }} <strong>{{ portal.username }}</strong
      ><span v-if="portal.groups.length"> · {{ portal.groups.join(', ') }}</span>
    </p>

    <div class="cols">
    <LanguagePicker class="change" :current="portal.language" :save="portal.setLanguage" />

    <form class="card change" @submit.prevent="submit">
      <h2>{{ t('password.yourTitle') }}</h2>
      <p class="hint">
        {{ t('password.yourHint') }}
      </p>
      <label>
        {{ t('password.current') }}
        <input v-model="current" type="password" autocomplete="current-password" required />
      </label>
      <label>
        {{ t('password.new') }}
        <input v-model="next" type="password" autocomplete="new-password" minlength="8" required />
      </label>
      <label>
        {{ t('password.again') }}
        <input v-model="again" type="password" autocomplete="new-password" minlength="8" required />
      </label>
      <p v-if="error" class="error-message">{{ error }}</p>
      <p v-if="done" class="ok">{{ t('password.changedUseNew') }}</p>
      <div>
        <button type="submit" :disabled="busy">{{ busy ? t('common.saving') : t('password.change') }}</button>
      </div>
    </form>
    </div>
  </div>
</template>

<style scoped>
h1 {
  margin-bottom: 0.35rem;
}
.subtitle {
  color: var(--text-dim);
  margin-bottom: 1.5rem;
}
.language {
  margin-bottom: 1rem;
}
.change {
  padding: 1.25rem 1.5rem;
  display: flex;
  flex-direction: column;
  gap: 0.8rem;
}
.change h2 {
  margin: 0;
  font-size: 1.05rem;
}
.change label {
  display: flex;
  flex-direction: column;
  gap: 0.25rem;
  font-size: 0.9rem;
}
.ok {
  color: var(--success-text);
  font-size: 0.9rem;
  margin: 0;
}
</style>

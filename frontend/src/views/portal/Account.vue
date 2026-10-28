<script setup lang="ts">
import { ref } from 'vue'
import { ApiError, api } from '../../api/client'
import { usePortalStore } from '../../stores/portal'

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
      return JSON.parse(e.message).detail || 'Could not change the password.'
    } catch {
      /* fall through */
    }
  }
  return 'Could not change the password.'
}

async function submit() {
  error.value = ''
  done.value = false
  if (next.value !== again.value) {
    error.value = "The two new passwords don't match."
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
    <h1>Your account</h1>
    <p class="subtitle">
      Signed in as <strong>{{ portal.username }}</strong
      ><span v-if="portal.group"> · {{ portal.group }}</span>
    </p>

    <form class="card change" @submit.prevent="submit">
      <h2>Change your password</h2>
      <p class="hint">
        This is the password you sign in with here, and for your files and calendar app. You'll stay signed in on this
        device; anywhere else you're signed in will be signed out.
      </p>
      <label>
        Current password
        <input v-model="current" type="password" autocomplete="current-password" required />
      </label>
      <label>
        New password
        <input v-model="next" type="password" autocomplete="new-password" minlength="8" required />
      </label>
      <label>
        New password again
        <input v-model="again" type="password" autocomplete="new-password" minlength="8" required />
      </label>
      <p v-if="error" class="error-message">{{ error }}</p>
      <p v-if="done" class="ok">Password changed. Use the new one next time you sign in.</p>
      <div>
        <button type="submit" :disabled="busy">{{ busy ? 'Saving…' : 'Change password' }}</button>
      </div>
    </form>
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
.change {
  max-width: 26rem;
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

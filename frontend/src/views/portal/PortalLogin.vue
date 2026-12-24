<script setup lang="ts">
import { t } from '../../i18n'
import { reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { usePortalStore } from '../../stores/portal'
import { loginError } from '../../api/client'
import Icon from '../../components/Icon.vue'

const portal = usePortalStore()
const router = useRouter()
const form = reactive({ username: '', password: '' })
const busy = ref(false)
const error = ref('')

async function submit() {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    await portal.login(form.username, form.password)
    await router.replace({ name: 'portal-home' })
  } catch (e) {
    error.value = loginError(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div class="login-wrap">
    <form class="login-box card" @submit.prevent="submit">
      <div class="mark"><Icon name="mark" :size="22" /></div>
      <h1>{{ t('login.portalTitle') }}</h1>
      <p class="hint">{{ t('login.portalHint') }}</p>
      <label>
        {{ t('common.username') }}
        <input v-model="form.username" type="text" autocomplete="username" required />
      </label>
      <label>
        {{ t('common.password') }}
        <input v-model="form.password" type="password" autocomplete="current-password" required />
      </label>
      <p v-if="error" role="alert" class="error-message">{{ error }}</p>
      <button type="submit" :disabled="busy">{{ busy ? t('login.loggingIn') : t('login.logIn') }}</button>
      <p class="other-login">{{ t('login.isAdmin') }} <router-link to="/login">{{ t('login.adminSignIn') }}</router-link></p>
    </form>
  </div>
</template>

<style scoped>
.other-login {
  margin: 1rem 0 0;
  font-size: 0.85rem;
  color: var(--text-dim);
  text-align: center;
}
.login-wrap {
  display: flex;
  justify-content: center;
  align-items: center;
  min-height: calc(100dvh - 6rem);
  border-radius: 20px;
  background:
    radial-gradient(circle at 15% 0%, var(--accent-soft), transparent 45%),
    radial-gradient(circle at 100% 30%, var(--accent-soft), transparent 40%);
}
.login-box {
  display: flex;
  flex-direction: column;
  gap: 1.1rem;
  width: min(100%, 400px);
  height: fit-content;
  padding: 2.5rem;
  border-radius: 16px;
  border-top: 3px solid var(--accent);
  box-shadow: 0 18px 48px -24px var(--admin-nav-bg);
}
.mark {
  width: 2.75rem;
  height: 2.75rem;
  border-radius: 10px;
  background: var(--accent-soft);
  color: var(--accent);
  display: flex;
  align-items: center;
  justify-content: center;
  margin-bottom: 0.4rem;
}
.login-box h1 {
  font-size: 1.7rem;
  letter-spacing: -.04em;
  margin: 0;
}
.hint {
  font-size: 0.85rem;
  color: var(--text-dim);
  margin: 0 0 0.25rem;
}
label {
  display: flex;
  flex-direction: column;
  gap: 0.3rem;
  font-size: 0.85rem;
  font-weight: 500;
}
.error-message {
  color: var(--danger-text);
  font-size: 0.85rem;
  margin: 0;
}
input, button[type='submit'] { min-height: 44px; }
@media (max-width: 480px) {
  .login-wrap { min-height: calc(100dvh - 3rem); }
  .login-box { padding: 1.75rem 1.25rem; }
}
</style>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useSettingsStore } from '../stores/settings'
import { useUnsavedChanges } from '../utils/useUnsavedChanges'
import { ApiError, errorText } from '../api/client'
import type { ThemeName } from '../api/types'
import SettingsConnection from '../components/SettingsConnection.vue'
import SettingsAlerts from '../components/SettingsAlerts.vue'
import SettingsAccount from '../components/SettingsAccount.vue'
import SettingsSupport from '../components/SettingsSupport.vue'
import SettingsTickets from '../components/SettingsTickets.vue'
import SettingsSupportAccess from '../components/SettingsSupportAccess.vue'
import SettingsBilling from '../components/SettingsBilling.vue'

const settings = useSettingsStore()
const domain = ref('')
const theme = ref<ThemeName>('slate')
const brand = ref('')
const busy = ref(false)
const saved = ref(false)
const error = ref('')

const THEMES: { id: ThemeName; name: string; blurb: string; swatches: string[] }[] = [
  { id: 'slate', name: 'Slate & Signal', blurb: 'Cool, precise, status-first.', swatches: ['#0E7C86', '#12202B', '#F5F7F9'] },
  { id: 'stone', name: 'Warm Stone & Plum', blurb: 'Warm, calm, human.', swatches: ['#6B3F5E', '#EFEDE7', '#2A2521'] },
]

const ready = ref(false)
const dirty = computed(() => ready.value && (domain.value !== settings.baseDomain || theme.value !== settings.theme || brand.value.trim() !== settings.brandName))
useUnsavedChanges(dirty, busy)
watch([domain, theme, brand], () => {
  saved.value = false
  error.value = ''
}, { flush: 'sync' })

async function load() {
  error.value = ''
  try {
    await settings.fetch()
    domain.value = settings.baseDomain
    theme.value = settings.theme
    brand.value = settings.brandName
    ready.value = true
  } catch {
    error.value = 'Couldn’t load settings. Check your connection and try again.'
  }
}
onMounted(load)

async function save() {
  if (!ready.value || busy.value || !dirty.value) return
  busy.value = true
  saved.value = false
  error.value = ''
  try {
    await settings.save(domain.value, theme.value, brand.value)
    domain.value = settings.baseDomain
    theme.value = settings.theme
    brand.value = settings.brandName
    saved.value = true
  } catch (e) {
    error.value = e instanceof ApiError && e.status === 400
      ? errorText(e, 'Check the domain name and theme, then try again.')
      : 'Couldn’t confirm the save. Your edits are still here. Try again.'
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div class="settings-page">
    <h1>Settings</h1>

    <p v-if="!ready && settings.loading" role="status">Loading settings…</p>
    <div v-else-if="!ready" role="alert" class="notice">
      {{ error }}
      <button @click="load">Retry</button>
    </div>
    <template v-else>
      <form @submit.prevent="save" class="settings-form">
        <section class="field-group">
          <label class="field-label" for="domain">Domain name</label>
          <input id="domain" :disabled="busy" v-model="domain" type="text" placeholder="company.example.com" required />
          <p class="hint">
            This is the web address people use to reach the services you install (fileshare,
            VPN, etc.) — each one gets its own address under it, like
            <code>fileshare.{{ domain || 'company.example.com' }}</code>. Leave it as
            <code>localhost</code> if you're only using this on one computer. To let people
            connect from outside, point a real domain name at this server first, then set it
            here.
          </p>
          <p class="hint warning">
            Changing this only affects services you install <strong>after</strong> saving —
            anything already installed keeps using the old address until it's reinstalled.
          </p>
        </section>

        <section class="field-group">
          <label class="field-label" for="brand">Name</label>
          <input id="brand" :disabled="busy" v-model="brand" type="text" maxlength="60" placeholder="IT Platform" />
          <p class="hint">Your company or product name. It appears in the header, on the sign-in pages and in the browser tab. Leave it empty to use “IT Platform”.</p>
        </section>

        <section class="field-group">
          <span class="field-label">Theme</span>
          <p class="hint">Applies to both the admin and employee portals, for everyone.</p>
          <div class="theme-picker">
            <label v-for="t in THEMES" :key="t.id" class="theme-option" :class="{ active: theme === t.id }">
              <span class="theme-option-top">
                <input v-model="theme" :disabled="busy" type="radio" name="theme" :value="t.id" />
                <span class="swatches">
                  <span v-for="c in t.swatches" :key="c" class="swatch" :style="{ background: c }"></span>
                </span>
              </span>
              <span class="theme-name">{{ t.name }}</span>
              <span class="theme-blurb">{{ t.blurb }}</span>
            </label>
          </div>
        </section>

        <div class="actions">
          <button type="submit" :disabled="busy || !dirty">{{ busy ? 'Saving…' : 'Save' }}</button>
          <span v-if="saved" role="status" class="saved">Saved.</span>
          <span v-if="error" role="alert" class="error">{{ error }}</span>
        </div>
      </form>

      <div class="more">
        <SettingsConnection />
        <SettingsAlerts />
        <SettingsAccount />
        <SettingsSupport />
        <SettingsTickets />
        <SettingsBilling />
        <SettingsSupportAccess />
      </div>

      <p v-if="settings.platformVersion" class="version-line">IT Platform v{{ settings.platformVersion }}</p>
    </template>
  </div>
</template>

<style scoped>
.settings-page h1 {
  margin-bottom: 1.25rem;
}
.settings-form {
  display: flex;
  flex-direction: column;
  gap: 1.75rem;
  max-width: 34rem;
}
.field-group {
  display: flex;
  flex-direction: column;
  gap: 0.4rem;
}
.field-label {
  font-family: var(--font-ui);
  font-weight: 600;
  font-size: 0.9rem;
}
.field-group input[type='text'] {
  font-family: var(--font-mono);
  max-width: 22rem;
}
.hint {
  font-size: 0.85rem;
  color: var(--text-dim);
  margin: 0;
  line-height: 1.55;
}
.hint.warning {
  color: var(--warning-text);
}

.theme-picker {
  display: flex;
  gap: 0.75rem;
  flex-wrap: wrap;
}
.theme-option {
  display: flex;
  flex-direction: column;
  gap: 0.4rem;
  width: 12.5rem;
  padding: 0.8rem;
  border: 1.5px solid var(--border);
  border-radius: 10px;
  cursor: pointer;
  background: var(--surface);
}
.theme-option:hover {
  border-color: var(--border-strong);
}
.theme-option.active {
  border-color: var(--accent);
  box-shadow: 0 0 0 1px var(--accent);
}
.theme-option-top {
  display: flex;
  align-items: center;
  gap: 0.5rem;
}
.theme-option input {
  accent-color: var(--accent);
  margin: 0;
}
.swatches {
  display: flex;
  gap: 0.3rem;
}
.swatch {
  width: 20px;
  height: 20px;
  border-radius: 6px;
  border: 1px solid rgba(0, 0, 0, 0.12);
}
.theme-name {
  font-family: var(--font-ui);
  font-weight: 700;
  font-size: 0.88rem;
}
.theme-blurb {
  font-size: 0.78rem;
  color: var(--text-dim);
}

.actions {
  display: flex;
  align-items: center;
  gap: 0.75rem;
}
.saved {
  color: var(--success-text);
  font-size: 0.85rem;
  font-weight: 600;
}
.error {
  color: var(--danger-text);
  font-size: 0.85rem;
  font-weight: 600;
}
.version-line {
  margin-top: 2rem;
  font-size: 0.78rem;
  color: var(--text-faint);
}
.settings-form { max-width: 48rem; gap: 1rem; }
.field-group {
  padding: clamp(1rem, 3vw, 1.5rem);
  border: 1px solid var(--border);
  border-radius: 14px;
  background: var(--surface);
  box-shadow: var(--shadow-card);
}
.field-label { font-size: 1rem; }
.field-group input[type='text'] { width: 100%; margin-block: .35rem; }
.theme-picker { margin-top: .55rem; }
.theme-option { flex: 1 1 12rem; }
.theme-option.active { background: var(--accent-soft); box-shadow: none; }
.actions { flex-wrap: wrap; }
.more {
  display: flex;
  flex-direction: column;
  gap: 1rem;
  max-width: 48rem;
  margin-top: 1rem;
}
</style>

<script setup lang="ts">
import { LANGUAGES, t } from '../i18n'
import { computed, onMounted, ref, watch } from 'vue'
import { useSettingsStore } from '../stores/settings'
import { useUnsavedChanges } from '../utils/useUnsavedChanges'
import { ApiError, errorText } from '../api/client'
import type { ThemeName } from '../api/types'
import Rich from '../components/Rich.vue'
import SettingsConnection from '../components/SettingsConnection.vue'
import SettingsAlerts from '../components/SettingsAlerts.vue'
import SettingsAccount from '../components/SettingsAccount.vue'
import SettingsSupport from '../components/SettingsSupport.vue'
import SettingsUpdate from '../components/SettingsUpdate.vue'
import SettingsTickets from '../components/SettingsTickets.vue'
import SettingsSupportAccess from '../components/SettingsSupportAccess.vue'
import SettingsBilling from '../components/SettingsBilling.vue'

const settings = useSettingsStore()
const domain = ref('')
const theme = ref<ThemeName>('slate')
const brand = ref('')
const lang = ref('en')
const timeZone = ref('')
// The browser's own list; a zone saved earlier stays selectable even if this
// browser doesn't list it.
const zones = computed(() => [...new Set(['UTC', ...Intl.supportedValuesOf('timeZone'), ...(timeZone.value ? [timeZone.value] : [])])])
const busy = ref(false)
const saved = ref(false)
const error = ref('')

const THEMES: { id: ThemeName; name: string; blurb: string; swatches: string[] }[] = [
  { id: 'slate', name: 'Slate & Signal', blurb: 'settings.slateBlurb', swatches: ['#0E7C86', '#12202B', '#F5F7F9'] },
  { id: 'stone', name: 'Warm Stone & Plum', blurb: 'settings.stoneBlurb', swatches: ['#6B3F5E', '#EFEDE7', '#2A2521'] },
]

const ready = ref(false)
const dirty = computed(() => ready.value && (domain.value !== settings.baseDomain || theme.value !== settings.theme || brand.value.trim() !== settings.brandName || lang.value !== settings.language || timeZone.value !== settings.timeZone))
useUnsavedChanges(dirty, busy)
watch([domain, theme, brand, lang, timeZone], () => {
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
    lang.value = settings.language
    timeZone.value = settings.timeZone
    ready.value = true
  } catch {
    error.value = t('settings.loadFailed')
  }
}
onMounted(load)

async function save() {
  if (!ready.value || busy.value || !dirty.value) return
  if (timeZone.value !== settings.timeZone && !confirm(t('settings.timeZoneConfirm'))) return
  busy.value = true
  saved.value = false
  error.value = ''
  try {
    await settings.save(domain.value, theme.value, brand.value, lang.value, timeZone.value)
    domain.value = settings.baseDomain
    theme.value = settings.theme
    brand.value = settings.brandName
    lang.value = settings.language
    timeZone.value = settings.timeZone
    saved.value = true
  } catch (e) {
    error.value = e instanceof ApiError && e.status === 400
      ? errorText(e, t('settings.invalid'))
      : t('settings.saveFailed')
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div class="settings-page">
    <h1>{{ t('settings.title') }}</h1>

    <p v-if="!ready && settings.loading" role="status">{{ t('settings.loading') }}</p>
    <div v-else-if="!ready" role="alert" class="notice">
      {{ error }}
      <button @click="load">{{ t('common.retry') }}</button>
    </div>
    <template v-else>
      <div class="cols">
      <form @submit.prevent="save" class="settings-form">
        <section class="field-group">
          <label class="field-label" for="domain">{{ t('settings.domain') }}</label>
          <input id="domain" :disabled="busy" v-model="domain" dir="ltr" type="text" placeholder="company.example.com" required />
          <p class="hint">
            {{ t('settings.domainHint1') }}
            <code dir="ltr">fileshare.{{ domain || 'company.example.com' }}</code>.
            <Rich k="settings.domainHint2" />
          </p>
          <p class="hint warning">
            <Rich k="settings.domainWarning" />
          </p>
        </section>

        <section class="field-group">
          <label class="field-label" for="brand">{{ t('common.name') }}</label>
          <input id="brand" :disabled="busy" v-model="brand" type="text" maxlength="60" placeholder="ITBOX" />
          <p class="hint">{{ t('settings.brandHint') }}</p>
        </section>

        <section class="field-group">
          <label class="field-label" for="company-language">{{ t('settings.language') }}</label>
          <select id="company-language" v-model="lang" :disabled="busy">
            <option v-for="l in LANGUAGES" :key="l.code" :value="l.code" :lang="l.code">{{ l.name }}</option>
          </select>
          <p class="hint">{{ t('settings.languageHint') }}</p>
        </section>

        <section class="field-group">
          <label class="field-label" for="time-zone">{{ t('settings.timeZone') }}</label>
          <select id="time-zone" v-model="timeZone" dir="ltr" :disabled="busy">
            <option value="">{{ t('settings.timeZoneServer', { time: settings.serverTime }) }}</option>
            <option v-for="z in zones" :key="z" :value="z">{{ z }}</option>
          </select>
          <p class="hint">{{ t('settings.timeZoneHint') }}</p>
        </section>

        <section class="field-group">
          <span class="field-label">{{ t('settings.theme') }}</span>
          <p class="hint">{{ t('settings.themeHint') }}</p>
          <div class="theme-picker">
            <label v-for="th in THEMES" :key="th.id" class="theme-option" :class="{ active: theme === th.id }">
              <span class="theme-option-top">
                <input v-model="theme" :disabled="busy" type="radio" name="theme" :value="th.id" />
                <span class="swatches">
                  <span v-for="c in th.swatches" :key="c" class="swatch" :style="{ background: c }"></span>
                </span>
              </span>
              <span class="theme-name"><bdi>{{ th.name }}</bdi></span>
              <span class="theme-blurb">{{ t(th.blurb) }}</span>
            </label>
          </div>
        </section>

        <div class="actions">
          <button type="submit" :disabled="busy || !dirty">{{ busy ? t('common.saving') : t('common.save') }}</button>
          <span v-if="saved" role="status" class="saved">{{ t('common.saved') }}</span>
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
        <SettingsUpdate />
      </div>
      </div>

      <p v-if="settings.platformVersion" class="version-line">ITBOX v{{ settings.platformVersion }}</p>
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
.settings-form { gap: 1rem; }
.field-group {
  padding: clamp(1rem, 3vw, 1.5rem);
  border: 1px solid var(--border);
  border-radius: 14px;
  background: var(--surface);
  box-shadow: var(--shadow-card);
}
.field-label { font-size: 1rem; }
.field-group input[type='text'] { width: 100%; margin-block: .35rem; }
.field-group select { max-width: 22rem; margin-block: .35rem; }
.theme-picker { margin-top: .55rem; }
.theme-option { flex: 1 1 12rem; }
.theme-option.active { background: var(--accent-soft); box-shadow: none; }
.actions { flex-wrap: wrap; }
.more {
  display: flex;
  flex-direction: column;
  gap: 1rem;
}
</style>

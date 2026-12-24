<script setup lang="ts">
import { t } from '../i18n'
import { computed, ref, watch } from 'vue'
import Rich from './Rich.vue'
import { useSettingsStore } from '../stores/settings'
import { errorText } from '../api/client'
import type { CertMode } from '../api/types'

const settings = useSettingsStore()
const choice = ref<'http' | 'https'>('http')
const busy = ref(false)
const error = ref('')
const saved = ref(false)

watch(() => settings.https, (on) => (choice.value = on ? 'https' : 'http'), { immediate: true })

const changed = computed(() => (choice.value === 'https') !== settings.https)
// Certificate source (HTTPS only)
const source = ref<CertMode>('local')
const email = ref('')
const provider = ref('')
const creds = ref<Record<string, string>>({})
const certPem = ref('')
const keyPem = ref('')
const certBusy = ref(false)
const certError = ref('')
const certSaved = ref(false)

watch(
  () => [settings.certMode, settings.letsEncrypt] as const,
  ([mode, le]) => {
    source.value = mode
    email.value = le?.email ?? ''
    provider.value = le?.dns_provider ?? ''
    creds.value = {}
  },
  { immediate: true },
)
const fields = computed(() => settings.dnsProviders.find((p) => p.id === provider.value)?.fields ?? [])
const expires = computed(() => {
  if (!settings.cert) return ''
  const days = Math.floor((new Date(settings.cert.not_after).getTime() - Date.now()) / 86400000)
  return t('connection.expiresIn', { n: days })
})

async function readFile(e: Event, which: 'cert' | 'key') {
  const f = (e.target as HTMLInputElement).files?.[0]
  if (!f) return
  const text = await f.text()
  if (which === 'cert') certPem.value = text
  else keyPem.value = text
}

async function applyCert() {
  certBusy.value = true
  certError.value = ''
  certSaved.value = false
  try {
    const body: Record<string, unknown> = { mode: source.value }
    if (source.value === 'upload') Object.assign(body, { cert_pem: certPem.value, key_pem: keyPem.value })
    if (source.value === 'acme-dns') Object.assign(body, { email: email.value, dns_provider: provider.value, dns_credentials: creds.value })
    if (source.value === 'acme-http') body.email = email.value
    await settings.saveCertificate(body)
    certPem.value = ''
    keyPem.value = ''
    certSaved.value = true
  } catch (e) {
    certError.value = errorText(e, t('connection.certFailed'))
  } finally {
    certBusy.value = false
  }
}

const certAddress = computed(() => `${window.location.origin}/api/ca.crt`)

async function apply() {
  if (
    !window.confirm(
      choice.value === 'https'
        ? t('connection.toHttps')
        : t('connection.toHttp'),
    )
  ) {
    choice.value = settings.https ? 'https' : 'http'
    return
  }
  busy.value = true
  error.value = ''
  saved.value = false
  try {
    await settings.saveHttps(choice.value === 'https')
    saved.value = true
  } catch (e) {
    error.value = errorText(e, t('connection.switchFailed'))
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <section class="card">
    <h2>{{ t('connection.title') }}</h2>
    <p class="hint">{{ t('connection.hint') }}</p>
    <div class="choices">
      <label :class="{ active: choice === 'http' }">
        <input v-model="choice" type="radio" value="http" />
        <span><strong>HTTP</strong><small>{{ t('connection.httpNote') }}</small></span>
      </label>
      <label :class="{ active: choice === 'https' }">
        <input v-model="choice" type="radio" value="https" />
        <span><strong>HTTPS</strong><small>{{ t('connection.httpsNote') }}</small></span>
      </label>
    </div>
    <div class="actions">
      <button :disabled="busy || !changed" @click="apply">{{ busy ? t('connection.applying') : t('connection.apply') }}</button>
      <span v-if="saved" class="ok">{{ t('connection.done') }}</span>
      <span v-if="error" class="bad">{{ error }}</span>
    </div>

    <div v-if="settings.https" class="cert">
      <h3>{{ t('connection.source') }}</h3>
      <div class="sources">
        <label><input v-model="source" type="radio" value="local" /> <span><strong>{{ t('connection.local') }}</strong><small>{{ t('connection.localNote') }}</small></span></label>
        <label><input v-model="source" type="radio" value="acme-dns" /> <span><strong>{{ t('connection.acmeDns') }}</strong><small>{{ t('connection.acmeDnsNote') }}</small></span></label>
        <label><input v-model="source" type="radio" value="acme-http" /> <span><strong>{{ t('connection.acmeHttp') }}</strong><small>{{ t('connection.acmeHttpNote') }}</small></span></label>
        <label><input v-model="source" type="radio" value="upload" /> <span><strong>{{ t('connection.upload') }}</strong><small>{{ t('connection.uploadNote') }}</small></span></label>
      </div>
      <template v-if="source === 'acme-dns' || source === 'acme-http'">
        <label class="field">{{ t('connection.email') }}<input v-model="email" dir="ltr" type="email" placeholder="you@company.com" /></label>
        <template v-if="source === 'acme-dns'">
          <label class="field">{{ t('connection.dns') }}
            <select v-model="provider">
              <option value="" disabled>{{ t('connection.choose') }}</option>
              <option v-for="p in settings.dnsProviders" :key="p.id" :value="p.id">{{ p.label }}</option>
            </select>
          </label>
          <label v-for="f in fields" :key="f.key" class="field">{{ f.label }}<span v-if="f.optional"> {{ t('connection.optional') }}</span>
            <input v-model="creds[f.key]" type="password" autocomplete="off"
              :placeholder="settings.letsEncrypt?.saved_fields.includes(f.key) && settings.letsEncrypt?.dns_provider === provider ? t('connection.savedSecret') : ''" />
          </label>
        </template>
        <p class="hint">{{ t('connection.wait') }}</p>
      </template>
      <template v-if="source === 'upload'">
        <label class="field">{{ t('connection.certPem') }}<textarea v-model="certPem" dir="ltr" rows="4" placeholder="-----BEGIN CERTIFICATE-----"></textarea>
          <input type="file" @change="readFile($event, 'cert')" /></label>
        <label class="field">{{ t('connection.keyPem') }}<textarea v-model="keyPem" dir="ltr" rows="4" placeholder="-----BEGIN PRIVATE KEY-----"></textarea>
          <input type="file" @change="readFile($event, 'key')" /></label>
      </template>
      <div class="actions">
        <button :disabled="certBusy || (source === 'local' && settings.certMode === 'local')" @click="applyCert">
          {{ certBusy ? t('connection.working') : source === settings.certMode && source !== 'local' ? t('connection.renew') : t('connection.use') }}
        </button>
        <span v-if="certSaved" class="ok">{{ t('connection.certDone') }}</span>
        <span v-if="certError" class="bad">{{ certError }}</span>
      </div>
      <p v-if="settings.cert" class="hint">
        {{ t('connection.current', { names: settings.cert.names.join(', '), issuer: settings.cert.issuer, expires }) }}
      </p>
      <p v-if="settings.letsEncrypt?.last_error && settings.certMode.startsWith('acme')" class="bad">
        {{ t('connection.lastFailed', { error: settings.letsEncrypt.last_error }) }}
      </p>
    </div>

    <div v-if="settings.https && settings.certMode === 'local'" class="cert">
      <h3>{{ t('connection.installTitle') }}</h3>
      <p class="hint">
        {{ t('connection.installHint') }}
        <a :href="certAddress" dir="ltr">{{ certAddress }}</a> {{ t('connection.installThen') }}
      </p>
      <ul>
        <li><Rich k="connection.windows" /></li>
        <li><Rich k="connection.mac" /></li>
        <li><Rich k="connection.iphone" /></li>
        <li><Rich k="connection.android" /></li>
        <li><Rich k="connection.firefox" /></li>
      </ul>
      <a class="download" :href="'/api/ca.crt'" download>{{ t('connection.download') }}</a>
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
h2,
h3 {
  margin: 0;
}
h2 {
  font-size: 1rem;
}
h3 {
  font-size: 0.95rem;
}
.hint {
  margin: 0;
  font-size: 0.85rem;
  color: var(--text-dim);
  line-height: 1.55;
}
.choices {
  display: flex;
  gap: 0.75rem;
  flex-wrap: wrap;
}
.choices label {
  flex: 1 1 14rem;
  display: flex;
  gap: 0.6rem;
  align-items: flex-start;
  padding: 0.8rem;
  border: 1.5px solid var(--border);
  border-radius: 10px;
  cursor: pointer;
}
.choices label.active {
  border-color: var(--accent);
  background: var(--accent-soft);
}
.choices span {
  display: flex;
  flex-direction: column;
  gap: 0.2rem;
}
.choices small {
  color: var(--text-dim);
  font-size: 0.8rem;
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
.cert {
  border-top: 1px solid var(--border);
  padding-top: 0.9rem;
  display: flex;
  flex-direction: column;
  gap: 0.6rem;
}
.cert ul {
  margin: 0;
  padding-inline-start: 1.1rem;
  font-size: 0.85rem;
  line-height: 1.6;
}
.sources {
  display: flex;
  flex-direction: column;
  gap: 0.4rem;
}
.sources label {
  display: flex;
  gap: 0.6rem;
  align-items: flex-start;
  cursor: pointer;
}
.sources span {
  display: flex;
  flex-direction: column;
}
.sources small {
  color: var(--text-dim);
  font-size: 0.8rem;
}
.field {
  display: flex;
  flex-direction: column;
  gap: 0.25rem;
  font-size: 0.85rem;
}
.field textarea {
  font-family: monospace;
  font-size: 0.75rem;
}
.download {
  align-self: flex-start;
  font-weight: 600;
}
</style>

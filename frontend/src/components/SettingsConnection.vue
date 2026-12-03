<script setup lang="ts">
import { computed, ref, watch } from 'vue'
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
  return `expires in ${days} days`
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
    certError.value = errorText(e, 'Could not change the certificate.')
  } finally {
    certBusy.value = false
  }
}

const certAddress = computed(() => `${window.location.origin}/api/ca.crt`)

async function apply() {
  if (
    !window.confirm(
      choice.value === 'https'
        ? 'Switch to HTTPS? Every address changes from http:// to https:// — bookmarks and links people saved stop working, and devices show a warning until the company certificate is installed.'
        : 'Switch back to plain HTTP? Every address changes from https:// to http:// — saved bookmarks and links stop working.',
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
    error.value = errorText(e, 'Could not switch.')
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <section class="card">
    <h2>Connection</h2>
    <p class="hint">
      Plain HTTP is fine on a network you trust. HTTPS encrypts everything between people's devices and this server
      (logins included) and is needed for camera and microphone in video calls from other computers.
    </p>
    <div class="choices">
      <label :class="{ active: choice === 'http' }">
        <input v-model="choice" type="radio" value="http" />
        <span><strong>HTTP</strong><small>No setup. Passwords cross the network unencrypted.</small></span>
      </label>
      <label :class="{ active: choice === 'https' }">
        <input v-model="choice" type="radio" value="https" />
        <span><strong>HTTPS</strong><small>Encrypted. Each device installs the company certificate once.</small></span>
      </label>
    </div>
    <div class="actions">
      <button :disabled="busy || !changed" @click="apply">{{ busy ? 'Applying…' : 'Apply' }}</button>
      <span v-if="saved" class="ok">Done — reload this page from the new address if it doesn't open.</span>
      <span v-if="error" class="bad">{{ error }}</span>
    </div>

    <div v-if="settings.https" class="cert">
      <h3>Where the certificate comes from</h3>
      <div class="sources">
        <label><input v-model="source" type="radio" value="local" /> <span><strong>Company authority</strong><small>Built in. Each device installs one certificate, once.</small></span></label>
        <label><input v-model="source" type="radio" value="acme-dns" /> <span><strong>Let's Encrypt — through DNS</strong><small>No open ports. Needs a real domain and an API key from its DNS provider. Covers every module.</small></span></label>
        <label><input v-model="source" type="radio" value="acme-http" /> <span><strong>Let's Encrypt — through an open port</strong><small>Needs a real domain pointing here and port 80 reachable from the internet.</small></span></label>
        <label><input v-model="source" type="radio" value="upload" /> <span><strong>My own certificate</strong><small>Paste one you bought or got from your IT team.</small></span></label>
      </div>
      <template v-if="source === 'acme-dns' || source === 'acme-http'">
        <label class="field">Email for Let's Encrypt's warnings<input v-model="email" type="email" placeholder="you@company.com" /></label>
        <template v-if="source === 'acme-dns'">
          <label class="field">DNS provider
            <select v-model="provider">
              <option value="" disabled>Choose…</option>
              <option v-for="p in settings.dnsProviders" :key="p.id" :value="p.id">{{ p.label }}</option>
            </select>
          </label>
          <label v-for="f in fields" :key="f.key" class="field">{{ f.label }}<span v-if="f.optional"> (optional)</span>
            <input v-model="creds[f.key]" type="password" autocomplete="off"
              :placeholder="settings.letsEncrypt?.saved_fields.includes(f.key) && settings.letsEncrypt?.dns_provider === provider ? 'Saved — leave blank to keep' : ''" />
          </label>
        </template>
        <p class="hint">Getting the certificate can take a minute or two. Renewal after that is automatic.</p>
      </template>
      <template v-if="source === 'upload'">
        <label class="field">Certificate (PEM, with its chain)<textarea v-model="certPem" rows="4" placeholder="-----BEGIN CERTIFICATE-----"></textarea>
          <input type="file" @change="readFile($event, 'cert')" /></label>
        <label class="field">Private key (PEM)<textarea v-model="keyPem" rows="4" placeholder="-----BEGIN PRIVATE KEY-----"></textarea>
          <input type="file" @change="readFile($event, 'key')" /></label>
      </template>
      <div class="actions">
        <button :disabled="certBusy || (source === 'local' && settings.certMode === 'local')" @click="applyCert">
          {{ certBusy ? 'Working…' : source === settings.certMode && source !== 'local' ? 'Save and renew now' : 'Use this' }}
        </button>
        <span v-if="certSaved" class="ok">Done.</span>
        <span v-if="certError" class="bad">{{ certError }}</span>
      </div>
      <p v-if="settings.cert" class="hint">
        Current: {{ settings.cert.names.join(', ') }} — issued by {{ settings.cert.issuer }}, {{ expires }}.
      </p>
      <p v-if="settings.letsEncrypt?.last_error && settings.certMode.startsWith('acme')" class="bad">
        Last Let's Encrypt attempt failed: {{ settings.letsEncrypt.last_error }}
      </p>
    </div>

    <div v-if="settings.https && settings.certMode === 'local'" class="cert">
      <h3>Install the company certificate on each device</h3>
      <p class="hint">
        Until a device trusts it, browsers show a warning. The certificate is public — download it from
        <a :href="certAddress">{{ certAddress }}</a> on the device itself (it works over plain HTTP too), then:
      </p>
      <ul>
        <li><strong>Windows:</strong> open the file → Install Certificate → Local Machine → put it in “Trusted Root Certification Authorities”.</li>
        <li><strong>Mac:</strong> open the file (Keychain Access) → double-click “IT Platform local CA” → Trust → “Always Trust”.</li>
        <li><strong>iPhone / iPad:</strong> open the link in Safari → Allow → Settings → Profile Downloaded → Install; then Settings → General → About → Certificate Trust Settings → switch it on.</li>
        <li><strong>Android:</strong> Settings → Security → Encryption &amp; credentials → Install a certificate → CA certificate.</li>
        <li><strong>Firefox</strong> keeps its own list: Settings → Privacy &amp; Security → View Certificates → Authorities → Import.</li>
      </ul>
      <a class="download" :href="'/api/ca.crt'" download>Download certificate</a>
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
  padding-left: 1.1rem;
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

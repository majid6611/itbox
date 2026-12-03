<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useSettingsStore } from '../stores/settings'
import { errorText } from '../api/client'

const settings = useSettingsStore()
const choice = ref<'http' | 'https'>('http')
const busy = ref(false)
const error = ref('')
const saved = ref(false)

watch(() => settings.https, (on) => (choice.value = on ? 'https' : 'http'), { immediate: true })

const changed = computed(() => (choice.value === 'https') !== settings.https)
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
.download {
  align-self: flex-start;
  font-weight: 600;
}
</style>

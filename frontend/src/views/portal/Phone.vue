<script setup lang="ts">
import PhoneQr from '../../components/PhoneQr.vue'
import { t, tn, formatDateTime } from '../../i18n'
import { computed, onMounted, ref, watch } from 'vue'
import { ApiError } from '../../api/client'
import { usePhoneStore } from '../../stores/phone'

const phone = usePhoneStore()
const search = ref('')
const showPassword = ref(false)

// The server's own LAN IP (see the voip store's serverAddress).
const serverAddress = computed(() => phone.serverAddress || window.location.hostname)

const filtered = computed(() => {
  const q = search.value.trim().toLowerCase()
  if (!q) return phone.directory
  return phone.directory.filter((e) => e.name.toLowerCase().includes(q) || e.number.includes(q))
})

// --- do not disturb / forwarding ---
const dnd = ref(false)
const forwardTo = ref('')
const settingsMsg = ref('')
const settingsErr = ref('')
watch(
  () => phone.mine,
  (m) => {
    if (m) {
      dnd.value = m.dnd
      forwardTo.value = m.forward_to
    }
  },
  { immediate: true },
)
async function saveSettings() {
  settingsMsg.value = ''
  settingsErr.value = ''
  try {
    await phone.saveSettings(dnd.value, forwardTo.value.trim())
    settingsMsg.value = t('common.saved')
  } catch (e) {
    let detail = t('phone.saveFailed')
    if (e instanceof ApiError) {
      try {
        detail = JSON.parse(e.message).detail || detail
      } catch {
        /* keep the generic message */
      }
    }
    settingsErr.value = detail
  }
}

// --- voicemail: playing a message marks it heard ---
function playing(id: string) {
  const m = phone.voicemail.find((x) => x.id === id)
  if (m?.new) phone.markHeard(id).catch(() => {})
}
async function removeVoicemail(id: string) {
  if (!confirm(t('phone.confirmDelete'))) return
  await phone.deleteVoicemail(id)
}
function when(iso: string) {
  return iso ? formatDateTime(iso) : ''
}
function seconds(s: number) {
  return s >= 60 ? t('phone.minSec', { m: Math.floor(s / 60), s: s % 60 }) : t('phone.sec', { s })
}
const RESULTS = ['answered', 'voicemail', 'missed', 'busy', 'failed']
const resultLabel = (result: string) => (RESULTS.includes(result) ? t(`phone.result.${result}`) : result)

onMounted(() => phone.fetchAll())
</script>

<template>
  <div>
    <h1>{{ t('nav.phone') }}</h1>
    <p class="subtitle">{{ t('phone.subtitle') }}</p>

    <div v-if="phone.loaded" class="cols">
      <div>
      <div v-if="phone.mine" class="card mine">
        <h2>{{ t('phone.yourExtension', { number: String(phone.mine.number) }) }}</h2>
        <p class="hint">{{ t('phone.setup') }}</p>
        <div class="setup-grid">
          <span>{{ t('phone.server') }}</span><code dir="ltr">{{ serverAddress }}</code>
          <span>{{ t('common.username') }}</span><code>{{ phone.mine.number }}</code>
          <span>{{ t('common.password') }}</span>
          <span>
            <code v-if="showPassword">{{ phone.mine.password }}</code>
            <button v-else type="button" class="secondary small" @click="showPassword = true">{{ t('phone.showPassword') }}</button>
          </span>
          <span>{{ t('phone.transport') }}</span><code>UDP</code>
        </div>
        <PhoneQr :server="serverAddress" :number="phone.mine.number" :password="phone.mine.password" :name="phone.mine.name" />
        <p class="hint small">
          {{ t('phone.away') }}
          <i18n-t keypath="phone.echoTest" tag="span"><template #code><code dir="ltr">*43</code></template></i18n-t>
        </p>
      </div>
      <div v-else class="notice">{{ t('phone.none') }}</div>

      <template v-if="phone.mine">
        <h2>{{ t('phone.cantPickUp') }}</h2>
        <form class="card away" @submit.prevent="saveSettings">
          <label class="check">
            <input v-model="dnd" type="checkbox" />
            <span><strong>{{ t('phone.dnd') }}</strong> — {{ t('phone.dndHint') }}</span>
          </label>
          <label class="field">
            <span>{{ t('phone.forward') }}</span>
            <input v-model="forwardTo" type="text" :placeholder="t('phone.forwardPlaceholder')" :disabled="dnd" />
          </label>
          <p class="hint small">{{ t('phone.forwardHint') }}</p>
          <div class="actions">
            <button type="submit">{{ t('common.save') }}</button>
            <span v-if="settingsMsg" class="ok">{{ settingsMsg }}</span>
            <span v-if="settingsErr" class="err">{{ settingsErr }}</span>
          </div>
        </form>

        <h2>
          {{ t('phone.voicemail') }}
          <span v-if="phone.newVoicemail" class="badge">{{ tn('phone.newCount', phone.newVoicemail) }}</span>
        </h2>
        <ul v-if="phone.voicemail.length" class="vm-list">
          <li v-for="m in phone.voicemail" :key="m.id" :class="{ fresh: m.new }">
            <div class="vm-head">
              <strong>{{ m.from }}</strong>
              <span class="hint small">{{ when(m.date) }} · {{ seconds(m.seconds) }}</span>
              <button type="button" class="secondary small" @click="removeVoicemail(m.id)">{{ t('common.delete') }}</button>
            </div>
            <audio controls preload="none" :src="`/api/portal/voip/voicemail/${encodeURIComponent(m.id)}/audio`" @play="playing(m.id)"></audio>
          </li>
        </ul>
        <p v-else class="hint">{{ t('phone.noVoicemail') }}</p>

        <h2>{{ t('phone.recentCalls') }}</h2>
        <table v-if="phone.calls.length" class="dir-table calls">
          <tbody>
            <tr v-for="(c, i) in phone.calls" :key="i" :class="{ missed: c.direction === 'in' && c.result === 'missed' }">
              <td>{{ c.direction === 'out' ? t('phone.out') : t('phone.in') }}</td>
              <td><bdi>{{ c.direction === 'out' ? c.to : c.from }}</bdi></td>
              <td>{{ when(c.start) }}</td>
              <td>{{ resultLabel(c.result) }}<span v-if="c.talk_seconds"> · {{ seconds(c.talk_seconds) }}</span></td>
            </tr>
          </tbody>
        </table>
        <p v-else class="hint">{{ t('phone.noCalls') }}</p>
      </template>

      </div>
      <div class="panel-card">
      <h2>{{ t('phone.dialing') }}</h2>
      <ul class="dial-list">
        <li><code>0</code> — {{ t('phone.dial0') }}</li>
        <li><code>9</code> {{ t('phone.dial9') }}</li>
        <li><code dir="ltr">*97</code> — {{ t('phone.dial97') }}</li>
      </ul>

      <h2>{{ t('phone.directory') }}</h2>
      <input v-model="search" type="search" :placeholder="t('phone.searchPlaceholder')" class="search" />
      <table v-if="filtered.length" class="dir-table">
        <tbody>
          <tr v-for="e in filtered" :key="e.number">
            <td>{{ e.name }}</td>
            <td><strong>{{ e.number }}</strong></td>
          </tr>
        </tbody>
      </table>
      <p v-else class="hint">{{ phone.directory.length ? t('phone.noMatch') : t('phone.noExtensions') }}</p>
      </div>
    </div>
  </div>
</template>

<style scoped>
h1 {
  margin-bottom: 0.35rem;
}
h2 {
  margin-top: 2rem;
  font-size: 1.05rem;
}
.subtitle {
  color: var(--text-dim);
  margin-bottom: 1.5rem;
}
.mine {
  padding: 1.25rem 1.5rem;
}
.mine h2 {
  margin-top: 0;
}
.hint {
  font-size: 0.9rem;
  color: var(--text-dim);
  line-height: 1.55;
  margin-bottom: 1rem;
}
.hint.small {
  font-size: 0.82rem;
  margin: 1rem 0 0;
}
.setup-grid {
  display: grid;
  grid-template-columns: auto 1fr;
  gap: 0.45rem 1.25rem;
  align-items: center;
  font-size: 0.9rem;
}
.setup-grid code {
  user-select: all;
}
.away {
  padding: 1rem 1.25rem;
  display: flex;
  flex-direction: column;
  gap: 0.8rem;
}
.check {
  display: flex;
  gap: 0.6rem;
  align-items: flex-start;
  font-size: 0.9rem;
}
.field {
  display: flex;
  flex-direction: column;
  gap: 0.25rem;
  font-size: 0.9rem;
}
.away .actions {
  display: flex;
  align-items: center;
  gap: 0.8rem;
}
.ok {
  color: var(--success-text);
  font-size: 0.85rem;
}
.err {
  color: var(--danger-text);
  font-size: 0.85rem;
}
.badge {
  margin-inline-start: 0.5rem;
  padding: 0.1rem 0.5rem;
  border-radius: 999px;
  background: var(--accent);
  color: #fff;
  font-size: 0.75rem;
  vertical-align: middle;
}
.vm-list {
  list-style: none;
  padding: 0;
}
.vm-list li {
  padding: 0.7rem 0.9rem;
  margin-bottom: 0.6rem;
  border: 1px solid var(--border);
  border-radius: 10px;
}
.vm-list li.fresh {
  border-color: var(--accent);
}
.vm-head {
  display: flex;
  align-items: center;
  gap: 0.7rem;
  margin-bottom: 0.4rem;
}
.vm-head button {
  margin-inline-start: auto;
}
.vm-list audio {
  width: 100%;
}
.calls {
}
.calls tr.missed td {
  color: var(--danger-text);
}
button.small {
  font-size: 0.8rem;
  padding: 0.2rem 0.6rem;
}
.notice {
  border: 1px solid var(--border);
  background: var(--surface);
  border-radius: 10px;
  padding: 1rem;
  color: var(--text-dim);
  font-size: 0.9rem;
}
.dial-list {
  padding-inline-start: 1.2rem;
  font-size: 0.9rem;
  line-height: 1.8;
}
.search {
  max-width: 20rem;
  width: 100%;
  margin-bottom: 0.75rem;
}
.dir-table {
  border-collapse: collapse;
  width: 100%;
}
.dir-table td {
  padding: 0.5rem 0.7rem;
  border-bottom: 1px solid var(--border);
}
.dir-table td:last-child {
  text-align: end;
}
</style>

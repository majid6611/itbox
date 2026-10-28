<script setup lang="ts">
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
    settingsMsg.value = 'Saved.'
  } catch (e) {
    let detail = 'Could not save.'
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
  if (!confirm('Delete this voicemail?')) return
  await phone.deleteVoicemail(id)
}
function when(iso: string) {
  return iso ? new Date(iso).toLocaleString() : ''
}
function seconds(s: number) {
  return s >= 60 ? `${Math.floor(s / 60)}m ${s % 60}s` : `${s}s`
}
const resultLabel: Record<string, string> = {
  answered: 'Answered',
  voicemail: 'Went to voicemail',
  missed: 'Missed',
  busy: 'Busy',
  failed: 'Failed',
}

onMounted(() => phone.fetchAll())
</script>

<template>
  <div>
    <h1>Phone</h1>
    <p class="subtitle">Your office phone, and everyone's extension number.</p>

    <template v-if="phone.loaded">
      <div v-if="phone.mine" class="card mine">
        <h2>Your extension: {{ phone.mine.number }}</h2>
        <p class="hint">
          On a desk phone, or a free softphone app on your computer or mobile
          (<strong>Linphone</strong> or <strong>Zoiper</strong>), add a SIP account with these details:
        </p>
        <div class="setup-grid">
          <span>Server</span><code>{{ serverAddress }}</code>
          <span>Username</span><code>{{ phone.mine.number }}</code>
          <span>Password</span>
          <span>
            <code v-if="showPassword">{{ phone.mine.password }}</code>
            <button v-else type="button" class="secondary small" @click="showPassword = true">Show password</button>
          </span>
          <span>Transport</span><code>UDP</code>
        </div>
        <p class="hint small">
          Away from the office? Connect to the company VPN first, then the phone works the same way.
          Dial <code>*43</code> to hear yourself and check everything works.
        </p>
      </div>
      <div v-else class="notice">You don't have a phone extension yet — ask your admin for one.</div>

      <template v-if="phone.mine">
        <h2>When you can't pick up</h2>
        <form class="card away" @submit.prevent="saveSettings">
          <label class="check">
            <input v-model="dnd" type="checkbox" />
            <span><strong>Do not disturb</strong> — callers go straight to your voicemail and your phone doesn't ring.</span>
          </label>
          <label class="field">
            <span>Forward my calls to</span>
            <input v-model="forwardTo" type="text" placeholder="an extension, or a phone number — leave empty for none" :disabled="dnd" />
          </label>
          <p class="hint small">If nobody answers the forwarded call, the caller reaches your voicemail. Do not disturb takes priority.</p>
          <div class="actions">
            <button type="submit">Save</button>
            <span v-if="settingsMsg" class="ok">{{ settingsMsg }}</span>
            <span v-if="settingsErr" class="err">{{ settingsErr }}</span>
          </div>
        </form>

        <h2>
          Voicemail
          <span v-if="phone.newVoicemail" class="badge">{{ phone.newVoicemail }} new</span>
        </h2>
        <ul v-if="phone.voicemail.length" class="vm-list">
          <li v-for="m in phone.voicemail" :key="m.id" :class="{ fresh: m.new }">
            <div class="vm-head">
              <strong>{{ m.from }}</strong>
              <span class="hint small">{{ when(m.date) }} · {{ seconds(m.seconds) }}</span>
              <button type="button" class="secondary small" @click="removeVoicemail(m.id)">Delete</button>
            </div>
            <audio controls preload="none" :src="`/api/portal/voip/voicemail/${encodeURIComponent(m.id)}/audio`" @play="playing(m.id)"></audio>
          </li>
        </ul>
        <p v-else class="hint">No voicemail.</p>

        <h2>Your recent calls</h2>
        <table v-if="phone.calls.length" class="dir-table calls">
          <tbody>
            <tr v-for="(c, i) in phone.calls" :key="i" :class="{ missed: c.direction === 'in' && c.result === 'missed' }">
              <td>{{ c.direction === 'out' ? '→ Out' : '← In' }}</td>
              <td>{{ c.direction === 'out' ? c.to : c.from }}</td>
              <td>{{ when(c.start) }}</td>
              <td>{{ resultLabel[c.result] ?? c.result }}<span v-if="c.talk_seconds"> · {{ seconds(c.talk_seconds) }}</span></td>
            </tr>
          </tbody>
        </table>
        <p v-else class="hint">No calls yet.</p>
      </template>

      <h2>Dialing</h2>
      <ul class="dial-list">
        <li><code>0</code> — the main number</li>
        <li><code>9</code> + number — an outside call</li>
        <li><code>*97</code> — your voicemail (or listen to it here)</li>
      </ul>

      <h2>Directory</h2>
      <input v-model="search" type="search" placeholder="Search by name or number" class="search" />
      <table v-if="filtered.length" class="dir-table">
        <tbody>
          <tr v-for="e in filtered" :key="e.number">
            <td>{{ e.name }}</td>
            <td><strong>{{ e.number }}</strong></td>
          </tr>
        </tbody>
      </table>
      <p v-else class="hint">{{ phone.directory.length ? 'Nobody matches that.' : 'No extensions yet.' }}</p>
    </template>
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
  max-width: 36rem;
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
  max-width: 36rem;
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
  margin-left: 0.5rem;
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
  max-width: 36rem;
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
  margin-left: auto;
}
.vm-list audio {
  width: 100%;
}
.calls {
  max-width: 40rem;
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
  max-width: 32rem;
  color: var(--text-dim);
  font-size: 0.9rem;
}
.dial-list {
  padding-left: 1.2rem;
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
  max-width: 28rem;
}
.dir-table td {
  padding: 0.5rem 0.7rem;
  border-bottom: 1px solid var(--border);
}
.dir-table td:last-child {
  text-align: right;
}
</style>

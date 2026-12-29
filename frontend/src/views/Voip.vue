<script setup lang="ts">
import PhoneQr from '../components/PhoneQr.vue'
import { t, formatDateTime } from '../i18n'
import { computed, onMounted, onUnmounted, reactive, ref } from 'vue'
import { useVoipStore } from '../stores/voip'
import { useUsersStore } from '../stores/users'
import { ApiError } from '../api/client'
import type { PhoneExtension } from '../api/types'
import PhoneMenu from '../components/PhoneMenu.vue'

const voip = useVoipStore()
const users = useUsersStore()

// The server's own LAN IP, as Asterisk detected it. Falls back to
// whatever address this panel was opened with only if the PBX isn't
// answering — "localhost" there would be useless on a phone.
const serverAddress = computed(() => voip.serverAddress || window.location.hostname)

const newExt = reactive({ number: '', name: '', username: '' })
const adding = ref(false)
const addError = ref('')
const setupFor = ref<PhoneExtension | null>(null)
const busy = reactive<Record<string, boolean>>({})

const trunk = reactive({
  trunk_enabled: false,
  trunk_host: '',
  trunk_username: '',
  trunk_password: '',
  trunk_caller_id: '',
  allow_international: false,
})
const savingTrunk = ref(false)
const trunkError = ref('')
const trunkSaved = ref(false)

// Employees who don't have an extension yet — one phone per person.
const unassignedUsers = computed(() =>
  users.users.filter((u) => !u.disabled && !voip.extensions.some((e) => e.username === u.username)),
)

function errText(e: unknown, fallback: string) {
  if (e instanceof ApiError) {
    try {
      return JSON.parse(e.message).detail ?? fallback
    } catch {
      return e.message || fallback
    }
  }
  return fallback
}

function loadTrunkForm() {
  const s = voip.settings
  if (!s) return
  trunk.trunk_enabled = s.trunk_enabled
  trunk.trunk_host = s.trunk_host
  trunk.trunk_username = s.trunk_username
  trunk.trunk_password = ''
  trunk.trunk_caller_id = s.trunk_caller_id
  trunk.allow_international = s.allow_international
}

// Live status dots without a manual refresh — cheap, it's one small
// request every few seconds while this page is open.
let timer: number | undefined
onMounted(async () => {
  await Promise.all([voip.fetchAll(), users.fetchAll().catch(() => {})])
  loadTrunkForm()
  timer = window.setInterval(() => {
    voip.fetchExtensions().catch(() => {})
  }, 5000)
})
onUnmounted(() => window.clearInterval(timer))

function pickUser() {
  const u = users.users.find((x) => x.username === newExt.username)
  if (u && !newExt.name) newExt.name = u.name || u.username
}

async function addExtension() {
  adding.value = true
  addError.value = ''
  try {
    const ext = await voip.create({ ...newExt })
    setupFor.value = ext
    newExt.number = ''
    newExt.name = ''
    newExt.username = ''
  } catch (e) {
    addError.value = errText(e, t('voip.addFailed'))
  } finally {
    adding.value = false
  }
}

async function toggleMain(ext: PhoneExtension) {
  busy[ext.number] = true
  try {
    await voip.update(ext, { in_main_group: !ext.in_main_group })
  } finally {
    busy[ext.number] = false
  }
}

async function resetPassword(ext: PhoneExtension) {
  if (!confirm(t('voip.confirmPassword', { number: String(ext.number) }))) return
  busy[ext.number] = true
  try {
    await voip.resetPassword(ext.number)
    setupFor.value = voip.extensions.find((e) => e.number === ext.number) ?? null
  } finally {
    busy[ext.number] = false
  }
}

async function removeExtension(ext: PhoneExtension) {
  if (!confirm(t('voip.confirmRemove', { number: String(ext.number), name: ext.name }))) return
  busy[ext.number] = true
  try {
    await voip.remove(ext.number)
    if (setupFor.value?.number === ext.number) setupFor.value = null
  } finally {
    busy[ext.number] = false
  }
}

async function saveTrunk() {
  savingTrunk.value = true
  trunkError.value = ''
  trunkSaved.value = false
  try {
    await voip.saveSettings({ ...trunk })
    loadTrunkForm()
    trunkSaved.value = true
  } catch (e) {
    trunkError.value = errText(e, t('voip.lineFailed'))
  } finally {
    savingTrunk.value = false
  }
}

function personName(username: string | null) {
  if (!username) return ''
  const u = users.users.find((x) => x.username === username)
  return u?.name || username
}

const stateClass: Record<string, string> = {
  online: 'pill-good',
  in_call: 'pill-warn',
  offline: 'pill-neutral',
  unknown: 'pill-neutral',
}
const resultLabel = (r: string) => (['answered', 'voicemail', 'missed', 'busy', 'failed'].includes(r) ? t(`voip.result.${r}`) : r)

function duration(s: number) {
  if (!s) return '—'
  const m = Math.floor(s / 60)
  return m ? t('phone.minSec', { m, s: s % 60 }) : t('phone.sec', { s })
}
</script>

<template>
  <div>
    <h1>
      {{ t('nav.phoneSystem') }}
      <span v-if="!voip.loading" class="pill" :class="voip.pbxOnline ? 'pill-good' : 'pill-bad'">
        {{ voip.pbxOnline ? t('status.running') : t('voip.notResponding') }}
      </span>
    </h1>
    <p class="hint">
      {{ t('voip.intro') }}
    </p>

    <div v-if="setupFor" class="revealed">
      <div>
      <div class="setup-grid">
        <strong class="setup-title">{{ t('voip.setupFor', { number: String(setupFor.number), name: setupFor.name }) }}</strong>
        <span>{{ t('phone.server') }}</span><code dir="ltr">{{ serverAddress }}</code>
        <span>{{ t('common.username') }}</span><code>{{ setupFor.number }}</code>
        <span>{{ t('common.password') }}</span><code dir="ltr">{{ setupFor.password }}</code>
        <span>{{ t('phone.transport') }}</span><code dir="ltr">UDP, port 5060</code>
      </div>
      <PhoneQr :server="serverAddress" :number="setupFor.number" :password="setupFor.password" :name="setupFor.name" />
      </div>
      <button type="button" class="secondary" @click="setupFor = null">{{ t('common.close') }}</button>
    </div>

    <div class="cols">
    <section class="panel-card">
    <h2>{{ t('voip.extensions') }}</h2>
    <table v-if="voip.extensions.length" class="users-table">
      <thead>
        <tr>
          <th>{{ t('voip.number') }}</th>
          <th>{{ t('common.name') }}</th>
          <th>{{ t('dashboard.person') }}</th>
          <th>{{ t('users.status') }}</th>
          <th :title="t('voip.mainHint')">{{ t('voip.main') }}</th>
          <th></th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="e in voip.extensions" :key="e.number">
          <td><strong>{{ e.number }}</strong></td>
          <td>
            {{ e.name }}
            <span v-if="e.dnd" class="hint-inline"> · {{ t('phone.dnd') }}</span>
            <span v-else-if="e.forward_to" class="hint-inline"> · {{ t('voip.forwardedTo', { to: e.forward_to }) }}</span>
          </td>
          <td>{{ personName(e.username) }}<span v-if="!e.username" class="hint-inline">{{ t('voip.shared') }}</span></td>
          <td><span class="pill" :class="stateClass[e.state]">{{ t(`voip.state.${e.state}`) }}</span></td>
          <td>
            <input type="checkbox" :checked="e.in_main_group" :disabled="busy[e.number]" @change="toggleMain(e)" />
          </td>
          <td class="row-actions">
            <button class="secondary" @click="setupFor = e">{{ t('voip.setup') }}</button>
            <button class="secondary" :disabled="busy[e.number]" @click="resetPassword(e)">{{ t('password.new') }}</button>
            <button class="secondary" :disabled="busy[e.number]" @click="removeExtension(e)">{{ t('common.remove') }}</button>
          </td>
        </tr>
      </tbody>
    </table>
    <p v-else-if="!voip.loading" class="hint">{{ t('voip.noExtensions') }}</p>

    <form class="add-row" @submit.prevent="addExtension">
      <input v-model.trim="newExt.number" type="text" :placeholder="t('voip.numberExample')" inputmode="numeric" required class="num" />
      <select v-if="users.available" v-model="newExt.username" @change="pickUser">
        <option value="">{{ t('voip.sharedOption') }}</option>
        <option v-for="u in unassignedUsers" :key="u.username" :value="u.username">
          {{ u.name || u.username }}
        </option>
      </select>
      <input v-model.trim="newExt.name" type="text" :placeholder="t('voip.callerName')" required />
      <button :disabled="adding">{{ adding ? t('voip.adding') : t('voip.add') }}</button>
    </form>
    <p v-if="addError" class="error">{{ addError }}</p>
    <p class="hint small">{{ t('voip.numberRules') }}</p>

    </section>
    <section class="panel-card">
    <h2>
      {{ t('voip.outside') }}
      <span v-if="voip.settings" class="pill" :class="{
        'pill-good': voip.settings.trunk_status === 'connected',
        'pill-bad': voip.settings.trunk_status === 'not_connected',
        'pill-neutral': voip.settings.trunk_status === 'off',
      }">
        {{ voip.settings.trunk_status === 'connected' ? t('vpn.connected') : voip.settings.trunk_status === 'off' ? t('vpn.off') : t('voip.notConnected') }}
      </span>
    </h2>
    <p class="hint">
      {{ t('voip.outsideHint') }}
    </p>
    <form class="trunk-form" @submit.prevent="saveTrunk">
      <label class="check"><input v-model="trunk.trunk_enabled" type="checkbox" /> {{ t('voip.useLine') }}</label>
      <label>{{ t('voip.provider') }} <input v-model.trim="trunk.trunk_host" dir="ltr" type="text" placeholder="sip.provider.com" /></label>
      <label>{{ t('common.username') }} <input v-model.trim="trunk.trunk_username" dir="ltr" type="text" autocomplete="off" /></label>
      <label>
        {{ t('common.password') }}
        <input
          v-model="trunk.trunk_password"
          type="password"
          autocomplete="new-password"
          :placeholder="voip.settings?.trunk_password_set ? t('voip.savedKeep') : ''"
        />
      </label>
      <label>{{ t('voip.companyNumber') }} <input v-model.trim="trunk.trunk_caller_id" type="text" :placeholder="t('voip.companyNumberHint')" /></label>
      <label class="check">
        <input v-model="trunk.allow_international" type="checkbox" /> {{ t('voip.international') }}
      </label>
      <p class="hint small">
        {{ t('voip.internationalHint') }}
      </p>
      <div class="save-row">
        <button :disabled="savingTrunk">{{ savingTrunk ? t('common.saving') : t('common.save') }}</button>
        <span v-if="trunkSaved" class="saved">{{ t('common.saved') }}</span>
        <span v-if="trunkError" class="error">{{ trunkError }}</span>
      </div>
    </form>
    </section>
    </div>

    <div class="cols more-phone">
    <section class="panel-card">
    <h2>{{ t('voip.menu') }}</h2>
    <PhoneMenu />

    </section>
    <section class="panel-card">
    <h2>{{ t('voip.whatToDial') }}</h2>
    <table class="users-table dial-table">
      <tbody>
        <tr><td><code>101</code>, <code>102</code>, …</td><td>{{ t('voip.dialColleague') }}</td></tr>
        <tr><td><code>0</code></td><td>{{ t('voip.dial0') }}</td></tr>
        <tr><td><code>9</code> + {{ t('voip.number') }}</td><td>{{ t('voip.dial9') }} <code dir="ltr">95551234</code></td></tr>
        <tr><td><code>*97</code></td><td>{{ t('voip.dial97') }}</td></tr>
        <tr><td><code>*98</code></td><td>{{ t('voip.dial98') }}</td></tr>
        <tr><td><code>*50</code></td><td>{{ t('voip.dial50') }}</td></tr>
        <tr><td><code>*99</code></td><td>{{ t('voip.dial99') }}</td></tr>
        <tr><td><code>*43</code></td><td>{{ t('voip.dial43') }}</td></tr>
      </tbody>
    </table>

    <h2>
      {{ t('voip.recent') }}
      <button type="button" class="secondary refresh" @click="voip.fetchCalls()">{{ t('logs.refresh') }}</button>
    </h2>
    <table v-if="voip.calls.length" class="users-table">
      <thead>
        <tr>
          <th>{{ t('logs.when') }}</th>
          <th>{{ t('logs.from') }}</th>
          <th>{{ t('voip.to') }}</th>
          <th>{{ t('voip.talk') }}</th>
          <th>{{ t('logs.result') }}</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="(c, i) in voip.calls" :key="i">
          <td>{{ c.start ? formatDateTime(c.start) : '' }}</td>
          <td><bdi>{{ c.from }}</bdi></td>
          <td><bdi>{{ c.to }}</bdi></td>
          <td>{{ duration(c.talk_seconds) }}</td>
          <td>
            <span class="pill" :class="c.result === 'answered' ? 'pill-good' : c.result === 'voicemail' ? 'pill-neutral' : 'pill-warn'">
              {{ resultLabel(c.result) }}
            </span>
          </td>
        </tr>
      </tbody>
    </table>
    <p v-else-if="!voip.loading" class="hint">{{ t('phone.noCalls') }}</p>
    </section>
    </div>
  </div>
</template>

<style scoped>
h1 {
  margin-bottom: 0.75rem;
  display: flex;
  align-items: center;
  gap: 0.75rem;
}
h2 {
  margin-top: 2.5rem;
  display: flex;
  align-items: center;
  gap: 0.75rem;
}
.hint {
  font-size: 0.9rem;
  color: var(--text-dim);
  max-width: 40rem;
  margin-bottom: 1.25rem;
  line-height: 1.55;
}
.hint.small {
  font-size: 0.82rem;
  margin-top: 0.5rem;
}
.hint-inline {
  color: var(--text-faint);
  font-size: 0.85rem;
}
.revealed {
  border: 1px solid var(--success-text);
  background: var(--success-bg);
  border-radius: 10px;
  padding: 0.9rem 1rem;
  margin-bottom: 1rem;
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 1rem;
  color: var(--success-text);
  font-size: 0.9rem;
  max-width: 40rem;
}
.setup-grid {
  display: grid;
  grid-template-columns: auto 1fr;
  gap: 0.35rem 1rem;
}
.setup-title {
  grid-column: 1 / -1;
  margin-bottom: 0.25rem;
}
.setup-grid code {
  color: var(--text);
  user-select: all;
}
.users-table {
  border-collapse: collapse;
  width: 100%;
}
.users-table th {
  text-align: start;
  padding: 0.6rem 0.7rem;
  font-family: var(--font-ui);
  font-size: 0.72rem;
  text-transform: uppercase;
  letter-spacing: 0.05em;
  color: var(--text-faint);
  border-bottom: 1px solid var(--border);
}
.users-table td {
  text-align: start;
  padding: 0.6rem 0.7rem;
  border-bottom: 1px solid var(--border);
}
.users-table code {
  font-family: var(--font-mono);
}
.dial-table {
  max-width: 40rem;
}
.dial-table td:first-child {
  width: 10rem;
  white-space: nowrap;
}
.row-actions {
  display: flex;
  gap: 0.4rem;
  align-items: center;
}
.add-row {
  display: flex;
  gap: 0.5rem;
  margin-top: 1rem;
  flex-wrap: wrap;
}
.add-row .num {
  width: 9rem;
}
.trunk-form {
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
}
.trunk-form label {
  display: flex;
  flex-direction: column;
  gap: 0.3rem;
  font-size: 0.88rem;
  font-weight: 600;
}
.trunk-form label.check {
  flex-direction: row;
  align-items: center;
  gap: 0.5rem;
}
.save-row {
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
}
.refresh {
  font-size: 0.8rem;
  padding: 0.25rem 0.6rem;
}
#main-content .more-phone { margin-top: 1.25rem; }
</style>

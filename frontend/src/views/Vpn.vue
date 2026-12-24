<script setup lang="ts">
import { t, tn, formatDateTime } from '../i18n'
import { computed, onMounted, reactive, ref } from 'vue'
import { useVpnStore } from '../stores/vpn'
import { ApiError } from '../api/client'
import type { VpnDevice, VpnUser } from '../api/types'

const vpn = useVpnStore()
const busy = reactive<Record<string, boolean>>({})
const revealed = ref<{ username: string; setupKey: string; email: string; password: string } | null>(null)
const twoFactorError = ref('')

const officeEnabled = ref(false)
const officeNetwork = ref('')
// What people on the VPN may use on the office network. Empty list of
// choices means "everything"; otherwise the ticked services plus anything
// typed under "Other" are sent to the server as one list like
// "tcp/445,tcp/3389,icmp".
const officePresets = [
  { key: 'files', items: ['tcp/445'] },
  { key: 'rdp', items: ['tcp/3389'] },
  { key: 'ssh', items: ['tcp/22'] },
  { key: 'web', items: ['tcp/80', 'tcp/443'] },
  { key: 'print', items: ['tcp/9100', 'tcp/631', 'tcp/515'] },
  { key: 'phones', items: ['udp/5060', 'udp/20000-20999'] },
  { key: 'ping', items: ['icmp'] },
]
const officeEverything = ref(true)
const officeChecked = ref<string[]>([])
const officeOther = ref('')
const officeSaving = ref(false)
const officeSaved = ref(false)
const officeError = ref('')

onMounted(async () => {
  vpn.fetchAll()
  vpn.fetchTwoFactor().catch(() => {})
  await vpn.fetchOfficeNetwork().catch(() => {})
  await vpn.fetchInternet().catch(() => {})
  officeEnabled.value = vpn.office.enabled
  officeNetwork.value = vpn.office.network || vpn.office.detected
  loadOfficePorts(vpn.office.ports)
})

function loadOfficePorts(saved: string) {
  const items = saved.split(',').map((x) => x.trim()).filter(Boolean)
  officeEverything.value = items.length === 0
  officeChecked.value = officePresets.filter((p) => p.items.every((i) => items.includes(i))).map((p) => p.key)
  const known = officePresets.filter((p) => officeChecked.value.includes(p.key)).flatMap((p) => p.items)
  officeOther.value = items.filter((i) => !known.includes(i)).join(', ')
}

function officePortList() {
  if (officeEverything.value) return ''
  const items = officePresets.filter((p) => officeChecked.value.includes(p.key)).flatMap((p) => p.items)
  const other = officeOther.value.split(',').map((x) => x.trim()).filter(Boolean)
  return [...items, ...other].join(',')
}

const internetBusy = ref(false)
const internetError = ref('')
async function toggleInternet(e: Event) {
  const box = e.target as HTMLInputElement
  internetBusy.value = true
  internetError.value = ''
  try {
    await vpn.saveInternet(box.checked)
  } catch (err) {
    box.checked = vpn.internet.enabled
    internetError.value = err instanceof Error ? err.message : t('phone.saveFailed')
  } finally {
    internetBusy.value = false
  }
}

async function saveOffice() {
  officeSaving.value = true
  officeSaved.value = false
  officeError.value = ''
  try {
    if (officeEnabled.value && !officeEverything.value && !officePortList()) {
      officeError.value = t('vpn.pickOne')
      officeSaving.value = false
      return
    }
    await vpn.saveOfficeNetwork(officeEnabled.value, officeNetwork.value, officePortList())
    officeSaved.value = true
  } catch (e) {
    let msg = t('phone.saveFailed')
    if (e instanceof ApiError) {
      try {
        msg = JSON.parse(e.message).detail ?? msg
      } catch {
        msg = e.message || msg
      }
    }
    officeError.value = msg
  } finally {
    officeSaving.value = false
  }
}

async function enable(username: string) {
  busy[username] = true
  try {
    const res = await vpn.enable(username)
    revealed.value = { username, setupKey: res.setup_key, email: res.login_email, password: res.login_password }
  } finally {
    busy[username] = false
  }
}

const STALE_DAYS = 30

const pendingDevices = computed(() => vpn.devices.filter((d) => !d.groups?.some((g) => g.name === 'vpn-approved')))

function owner(d: VpnDevice) {
  const g = d.groups?.find((g) => g.name.startsWith('user-'))
  return g ? g.name.slice(5) : '—'
}

function isApproved(d: VpnDevice) {
  return !!d.groups?.some((g) => g.name === 'vpn-approved')
}

function isStale(d: VpnDevice) {
  return Date.now() - new Date(d.last_seen).getTime() > STALE_DAYS * 86400000
}

function keyStatus(u: VpnUser) {
  if (!u.key_expires_at) return ''
  return new Date(u.key_expires_at).getTime() > Date.now()
    ? t('vpn.keyUntil', { date: formatDateTime(u.key_expires_at) })
    : t('vpn.keyExpired')
}

async function approveDevice(d: VpnDevice) {
  await vpn.approveDevice(d.id)
}

async function removeDevice(d: VpnDevice) {
  if (!confirm(t('vpn.confirmRemoveDevice', { name: d.name }))) return
  await vpn.removeDevice(d.id)
}

async function toggleTwoFactor(e: Event) {
  const on = (e.target as HTMLInputElement).checked
  twoFactorError.value = ''
  try {
    await vpn.saveTwoFactor(on)
  } catch {
    twoFactorError.value = t('vpn.settingFailed')
    ;(e.target as HTMLInputElement).checked = !on
  }
}

async function disable(username: string) {
  if (!confirm(t('vpn.confirmRemoveAccess', { name: username }))) return
  busy[username] = true
  try {
    await vpn.disable(username)
    if (revealed.value?.username === username) revealed.value = null
  } finally {
    busy[username] = false
  }
}
</script>

<template>
  <div>
    <h1>{{ t('nav.vpn') }}</h1>

    <div v-if="revealed" class="revealed">
      <template v-if="revealed.email">
        {{ t('vpn.loginFor') }} <strong dir="ltr">{{ revealed.username }}</strong>: <code dir="ltr">{{ revealed.email }}</code> /
        <code dir="ltr">{{ revealed.password }}</code> ({{ t('vpn.shownOnce') }})
      </template>
      <template v-else>
        {{ t('vpn.setupKeyFor') }} <strong dir="ltr">{{ revealed.username }}</strong>: <code dir="ltr">{{ revealed.setupKey }}</code>
      </template>
      <a class="button" :href="`/api/vpn/users/${revealed.username}/download`">{{ t('home.vpnDownload') }}</a>
      <button type="button" @click="revealed = null">{{ t('users.dismiss') }}</button>
    </div>

    <div v-if="pendingDevices.length" class="notice warning" role="status">
      <strong>{{ tn('vpn.waiting', pendingDevices.length) }}</strong>
      {{ t('vpn.waitingHint') }}
    </div>
    <div v-if="!vpn.loading && !vpn.available" class="notice">
      {{ t('vpn.needModules') }}
      <router-link to="/modules">{{ t('nav.moduleStore') }}</router-link>
    </div>

    <template v-else>
      <div v-if="!vpn.loading && !vpn.domainConfigured" class="notice warning">
        {{ t('vpn.needDomain') }}
        <router-link to="/settings">{{ t('nav.settings') }}</router-link>
      </div>

      <p class="hint">
        {{ t('vpn.intro') }}
      </p>

      <table class="users-table">
        <thead>
          <tr>
            <th>{{ t('common.username') }}</th>
            <th>{{ t('common.name') }}</th>
            <th>{{ t('vpn.access') }}</th>
            <th></th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="u in vpn.users" :key="u.username">
            <td>{{ u.username }}</td>
            <td>{{ u.name }}</td>
            <td>
              <span class="pill" :class="u.has_access ? 'pill-good' : 'pill-neutral'">{{ u.has_access ? t('vpn.on') : t('vpn.off') }}</span>
              <span v-if="u.has_access && u.login" class="hint-inline"> {{ t('vpn.with2fa') }}</span>
              <span v-else-if="u.has_access" class="hint-inline"> {{ keyStatus(u) }}</span>
            </td>
            <td class="row-actions">
              <a
                v-if="u.has_access && vpn.domainConfigured"
                class="button"
                :href="`/api/vpn/users/${u.username}/download`"
              >{{ t('home.vpnDownload') }}</a>
              <span v-else-if="u.has_access" class="button disabled" :title="t('vpn.domainFirst')">{{ t('home.vpnDownload') }}</span>
              <button v-if="u.has_access" class="secondary" :disabled="busy[u.username] || !vpn.domainConfigured" @click="enable(u.username)">{{ vpn.twoFactor ? t('vpn.resetLogin') : t('vpn.newKey') }}</button>
              <button v-if="u.has_access" class="secondary" :disabled="busy[u.username]" @click="disable(u.username)">{{ t('vpn.removeAccess') }}</button>
              <button v-else :disabled="busy[u.username] || !vpn.domainConfigured" @click="enable(u.username)">{{ t('vpn.give') }}</button>
            </td>
          </tr>
        </tbody>
      </table>

      <h2>{{ t('vpn.twoFactor') }}</h2>
      <p class="hint">
        {{ t('vpn.twoFactorHint') }}
      </p>
      <label class="check">
        <input type="checkbox" :checked="vpn.twoFactor" @change="toggleTwoFactor" />
        {{ t('vpn.require') }}
      </label>
      <p v-if="twoFactorError" class="error">{{ twoFactorError }}</p>

      <h2>{{ t('vpn.office') }}</h2>
      <p class="hint">
        {{ t('vpn.officeHint') }}
      </p>
      <form class="office-form" @submit.prevent="saveOffice">
        <label class="check">
          <input v-model="officeEnabled" type="checkbox" :disabled="!vpn.office.available" />
          {{ t('vpn.reach') }}
        </label>
        <label v-if="officeEnabled">
          {{ t('vpn.office') }}
          <input v-model.trim="officeNetwork" dir="ltr" type="text" placeholder="192.168.1.0/24" />
          <span v-if="vpn.office.detected" class="hint-inline">
            {{ t('vpn.serverOn') }} <code dir="ltr">{{ vpn.office.detected }}</code>
          </span>
        </label>
        <div v-if="officeEnabled" class="ports">
          <label class="check">
            <input v-model="officeEverything" type="radio" :value="true" /> {{ t('vpn.everything') }}
          </label>
          <label class="check">
            <input v-model="officeEverything" type="radio" :value="false" /> {{ t('vpn.onlyThese') }}
          </label>
          <div v-if="!officeEverything" class="port-list">
            <label v-for="p in officePresets" :key="p.key" class="check">
              <input v-model="officeChecked" type="checkbox" :value="p.key" /> {{ t(`vpn.preset.${p.key}`) }}
            </label>
            <label>
              {{ t('contacts.other') }} <span class="hint-inline">({{ t('vpn.forExample') }} <code dir="ltr">tcp/8080, udp/5000-5100</code>)</span>
              <input v-model.trim="officeOther" dir="ltr" type="text" placeholder="tcp/8080" />
            </label>
          </div>
        </div>
        <div class="save-row">
          <button :disabled="officeSaving || !vpn.office.available">{{ officeSaving ? t('common.saving') : t('common.save') }}</button>
          <span v-if="officeSaved" class="saved">{{ t('vpn.officeSaved') }}</span>
          <span v-if="officeError" class="error">{{ officeError }}</span>
        </div>
      </form>

      <h2>{{ t('vpn.internet') }}</h2>
      <p class="hint">
        {{ t('vpn.internetHint') }}
      </p>
      <label class="check">
        <input type="checkbox" :checked="vpn.internet.enabled" :disabled="internetBusy || !vpn.internet.available" @change="toggleInternet" />
        {{ t('vpn.sendAll') }}
      </label>
      <p v-if="internetBusy" class="hint">{{ t('common.saving') }}</p>
      <p v-else-if="vpn.internet.available" class="hint">{{ t('vpn.pickUp') }}</p>
      <p v-if="internetError" class="error">{{ internetError }}</p>

      <h2>{{ t('vpn.devices') }}</h2>
      <p class="hint">
        {{ t('vpn.devicesHint', { days: STALE_DAYS }) }}
      </p>
      <table class="users-table" v-if="vpn.devices.length">
        <thead>
          <tr>
            <th>{{ t('vpn.device') }}</th>
            <th>{{ t('vpn.owner') }}</th>
            <th>IP</th>
            <th>{{ t('users.status') }}</th>
            <th>{{ t('vpn.lastSeen') }}</th>
            <th></th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="d in vpn.devices" :key="d.id">
            <td>{{ d.name }} <span class="hint-inline">({{ d.os }})</span></td>
            <td>{{ owner(d) }}</td>
            <td><code dir="ltr">{{ d.ip }}</code></td>
            <td>
              <span v-if="!isApproved(d)" class="pill pill-warn">{{ t('vpn.awaiting') }}</span>
              <span v-else class="pill" :class="d.connected ? 'pill-good' : 'pill-neutral'">{{ d.connected ? t('vpn.connected') : t('vpn.offline') }}</span>
            </td>
            <td>
              {{ formatDateTime(d.last_seen) }}
              <span v-if="isStale(d)" class="pill pill-warn">{{ t('vpn.unused', { days: STALE_DAYS }) }}</span>
            </td>
            <td class="row-actions">
              <button v-if="!isApproved(d)" @click="approveDevice(d)">{{ t('vpn.approve') }}</button>
              <button class="secondary" @click="removeDevice(d)">{{ t('common.remove') }}</button>
            </td>
          </tr>
        </tbody>
      </table>
      <p v-else class="hint">{{ t('vpn.noDevices') }}</p>
    </template>
  </div>
</template>

<style scoped>
.office-form {
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
  max-width: 28rem;
}
.office-form label {
  display: flex;
  flex-direction: column;
  gap: 0.3rem;
  font-size: 0.88rem;
  font-weight: 600;
}
.office-form label.check {
  flex-direction: row;
  align-items: center;
  gap: 0.5rem;
}
.ports {
  display: flex;
  flex-direction: column;
  gap: 0.4rem;
}
.port-list {
  display: flex;
  flex-direction: column;
  gap: 0.4rem;
  margin-inline-start: 1.5rem;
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
h1 {
  margin-bottom: 1.5rem;
}
h2 {
  margin-top: 2.5rem;
}
.notice {
  border: 1px solid var(--border);
  background: var(--surface);
  border-radius: 10px;
  padding: 1rem;
  max-width: 32rem;
  margin-bottom: 1rem;
  color: var(--text-dim);
  font-size: 0.9rem;
}
.notice.warning {
  border-color: var(--warning-text);
  background: var(--warning-bg);
  color: var(--warning-text);
}
.revealed {
  border: 1px solid var(--success-text);
  background: var(--success-bg);
  border-radius: 10px;
  padding: 0.75rem 1rem;
  margin-bottom: 1rem;
  display: flex;
  align-items: center;
  gap: 0.75rem;
  flex-wrap: wrap;
  color: var(--success-text);
  font-size: 0.9rem;
}
.revealed code {
  color: var(--text);
}
.hint {
  font-size: 0.9rem;
  color: var(--text-dim);
  max-width: 40rem;
  margin-bottom: 1.5rem;
  line-height: 1.55;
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
.row-actions {
  display: flex;
  gap: 0.4rem;
  align-items: center;
}
.button {
  display: inline-block;
  padding: 0.4rem 0.75rem;
  border: 1px solid var(--border-strong);
  border-radius: 7px;
  text-decoration: none;
  color: var(--text);
  font-size: 0.85rem;
  font-weight: 600;
}
.button:hover {
  background: var(--surface-hover);
}
.button.disabled {
  opacity: 0.5;
  cursor: not-allowed;
}
.hint-inline {
  color: var(--text-faint);
  font-size: 0.85rem;
}
.users-table code {
  font-family: var(--font-mono);
}
</style>

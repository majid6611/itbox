<script setup lang="ts">
import { t } from '../i18n'
import { api, errorText } from '../api/client'
import { onMounted, reactive, ref } from 'vue'
import { useModulesStore } from '../stores/modules'
import type { Manifest, SecondServer } from '../api/types'
import { fieldLabel, moduleDescription, moduleName, moduleNote, statusLabel, categoryLabel } from '../i18n/modules'

const modules = useModulesStore()
const openForms = reactive<Record<string, boolean>>({})
const formValues = reactive<Record<string, Record<string, string>>>({})
const busy = reactive<Record<string, boolean>>({})

const actionErrors = reactive<Record<string, string>>({})

// Second servers a module can be installed on; most installs have none.
const servers = ref<SecondServer[]>([])
const runOn = reactive<Record<string, number>>({})

// Only a new install chooses: an installed module stays where it is.
function canChooseServer(m: Manifest) {
  return !!m.remote && servers.value.length > 0 && statusFor(m.id) === 'not_installed'
}

async function loadServers() {
  if (!modules.catalog.some((m) => m.remote)) return
  try {
    const r = await api.get<{ servers: SecondServer[] }>('/servers')
    servers.value = r.servers.filter((s) => s.status !== 'waiting')
  } catch {
    servers.value = []
  }
}

async function load() {
  await modules.refreshStatus()
  // Not awaited: asking every server how it is can take a while.
  void loadServers()
  if (!modules.loadFailed) await modules.checkForUpdates()
}
onMounted(load)

function pending(id: string) {
  return busy[id] || modules.updates[id]?.status === 'updating'
}

async function perform(id: string, action: () => Promise<void>) {
  if (pending(id)) return
  busy[id] = true
  actionErrors[id] = ''
  try {
    await action()
  } catch (e) {
    actionErrors[id] = errorText(e, t('store.changeFailed'))
  } finally {
    busy[id] = false
  }
}

function statusFor(id: string) {
  return modules.statuses[id]?.status ?? 'not_installed'
}

// Nginx's fixed address on the internal VPN gateway's advertised route —
// see backend/internal/proxy/nginx.go's internalGatewayIP. Only means
// anything to someone already connected to the platform's VPN.
// nginx's fixed address on the platform's internal network (see the backend's
// internalGatewayIP) — what VPN devices without DNS connect to.
const INTERNAL_GATEWAY_IP = '10.201.28.2'

function hasPrimaryRoute(m: Manifest) {
  return m.routes?.some((r) => !r.name) ?? false
}

function isPrivate(id: string) {
  return modules.statuses[id]?.visibility === 'private'
}

function toggleVisibility(id: string) {
  return perform(id, () => modules.setVisibility(id, isPrivate(id) ? 'public' : 'private'))
}

function visibleFields(m: Manifest) {
  return m.config_schema.filter((f) => !f.hidden)
}

// The address as the program that connects to it wants it: a Linux file
// browser needs dav:// (davs:// for https) where Windows and Mac take http://.
function cardAddress(m: Manifest, hostname: string) {
  const url = linkUrl(hostname, m.needs_tls)
  const onLinux = /Linux/i.test(navigator.userAgent) && !/Android/i.test(navigator.userAgent)
  if (m.address_kind === 'webdav' && onLinux) return url.replace(/^http/, 'dav') + '/'
  return url
}

// A module that needs https is served on the standard https port, not on
// whatever port this page was opened on.
function linkUrl(hostname: string, tls = false) {
  if (tls) return `https://${hostname}`
  const port = window.location.port ? `:${window.location.port}` : ''
  return `${window.location.protocol}//${hostname}${port}`
}

function openInstallForm(m: Manifest) {
  formValues[m.id] = Object.fromEntries(m.config_schema.map((f) => [f.key, f.default]))
  openForms[m.id] = true
}

function generateSecret(moduleId: string, key: string) {
  const bytes = new Uint8Array(32)
  crypto.getRandomValues(bytes)
  formValues[moduleId][key] = Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('')
}

function submitInstall(id: string) {
  return perform(id, async () => {
    await modules.install(id, formValues[id] ?? {}, runOn[id] ?? 0)
    openForms[id] = false
    delete formValues[id]
  })
}

function run(id: string, action: 'enable' | 'disable' | 'uninstall') {
  if (action === 'uninstall') {
    const found = modules.catalog.find(m => m.id === id)
    const name = found ? moduleName(found) : id
    if (!confirm(t('store.confirmUninstall', { name }))) return
  }
  return perform(id, () => modules[action](id))
}

function severityPillClass(severity: string) {
  if (severity === 'security') return 'pill-bad'
  if (severity === 'recommended') return 'pill-warn'
  return 'pill-neutral'
}

function applyModuleUpdate(id: string) {
  return perform(id, () => modules.applyUpdate(id))
}
</script>

<template>
  <div>
    <div class="header-row">
      <div>
        <h1>{{ t('nav.moduleStore') }}</h1>
        <p class="subtitle">{{ t('store.subtitle') }}</p>
      </div>
      <button class="secondary" :disabled="modules.checkingUpdates" @click="modules.checkForUpdates()">
        {{ modules.checkingUpdates ? t('store.checking') : t('store.checkUpdates') }}
      </button>
    </div>
    <p v-if="modules.updateCheckError" class="subtitle">{{ modules.updateCheckError }}</p>
    <div v-if="modules.loadFailed" role="alert">
      {{ t('store.listFailed') }}
      <button :disabled="modules.loading" @click="load">{{ t('common.retry') }}</button>
    </div>
    <p v-else-if="modules.loading && !modules.catalog.length" role="status">{{ t('store.loading') }}</p>
    <div v-else class="grid">
      <div v-for="m in modules.catalog" :key="m.id" class="card">
        <h2>{{ moduleName(m) }}</h2>
        <p v-if="modules.statuses[m.id]?.server" class="category">{{ t('store.runsOn', { name: modules.statuses[m.id].server! }) }}</p>
        <p v-if="modules.statuses[m.id]?.server_offline" class="error-message">{{ t('store.serverOffline', { name: modules.statuses[m.id].server! }) }}</p>
        <p v-if="actionErrors[m.id]" role="alert" class="error-message">{{ actionErrors[m.id] }}</p>
        <p>{{ moduleDescription(m) }}</p>
        <p class="category"><bdi>{{ categoryLabel(m.category) }} · v{{ m.version }}</bdi></p>

        <div v-if="modules.updates[m.id]" class="update-notice">
          <span class="pill" :class="severityPillClass(modules.updates[m.id].severity)">
            {{ t(`store.severity.${modules.updates[m.id].severity}`) }}
          </span>
          <p class="changelog" dir="auto">{{ modules.updates[m.id].changelog }}</p>
          <button class="secondary" :disabled="pending(m.id)" @click="applyModuleUpdate(m.id)">
            {{ busy[m.id] || modules.updates[m.id].status === 'updating' ? t('store.updating') : t('store.updateTo', { version: modules.updates[m.id].latest_version }) }}
          </button>
          <p v-if="modules.updates[m.id].status === 'failed'" class="update-failed">{{ modules.updates[m.id].message }}</p>
        </div>

        <div v-if="statusFor(m.id) === 'installing'" class="installing">
          <span class="pill pill-neutral">{{ t('status.installing') }}</span>
          <p class="hint">{{ t('store.installingHint') }}</p>
        </div>

        <div v-else-if="statusFor(m.id) === 'not_installed' || statusFor(m.id) === 'error'">
          <p v-if="statusFor(m.id) === 'error'" class="error-message">
            {{ t('store.installFailed', { error: modules.statuses[m.id]?.error_message ?? '' }) }}
          </p>
          <p v-if="modules.fit[m.id]?.level === 'block'" class="error-message">{{ modules.fit[m.id].message }}</p>
          <p v-else-if="modules.fit[m.id]?.level === 'warn'" class="hint">{{ modules.fit[m.id].message }}</p>
          <p v-else-if="m.available && modules.fit[m.id]?.needs_mb" class="hint">{{ t('store.needsMemory', { mb: modules.fit[m.id].needs_mb ?? 0 }) }}</p>
          <button :class="{ secondary: !m.available }" :disabled="!m.available || (modules.fit[m.id]?.level === 'block' && !canChooseServer(m))" @click="openInstallForm(m)">
            {{ !m.available ? t('store.soon') : statusFor(m.id) === 'error' ? t('store.retryInstall') : t('store.install') }}
          </button>
          <!-- A failed install stays on its server: this is the way to move it, or to let a dead server go. -->
          <button v-if="statusFor(m.id) === 'error' && modules.statuses[m.id]?.server" class="secondary" :disabled="pending(m.id)" @click="run(m.id, 'uninstall')">{{ t('store.uninstall') }}</button>

          <form v-if="openForms[m.id]" @submit.prevent="submitInstall(m.id)" class="config-form">
            <label v-for="f in visibleFields(m)" :key="f.key">
              {{ fieldLabel(m.id, f) }}
              <div v-if="f.type === 'secret'" class="secret-field">
                <input
                  v-model="formValues[m.id][f.key]"
                  type="text"
                  :placeholder="t('store.autoGenerate')"
                />
                <button type="button" @click="generateSecret(m.id, f.key)">{{ t('store.generate') }}</button>
              </div>
              <input v-else v-model="formValues[m.id][f.key]" type="text" />
            </label>
            <label v-if="canChooseServer(m)">
              {{ t('store.runOn') }}
              <select v-model.number="runOn[m.id]">
                <option :value="undefined">{{ t('store.mainServer') }}</option>
                <option v-for="s in servers" :key="s.id" :value="s.id" :disabled="s.status !== 'online'">{{ s.name }}{{ s.status === 'online' ? '' : ` (${t('servers.offline')})` }}</option>
              </select>
            </label>
            <button type="submit" :disabled="pending(m.id)">{{ busy[m.id] ? t('store.starting') : t('store.confirmInstall') }}</button>
          </form>
        </div>

        <div v-else class="actions">
          <span class="pill" :class="statusFor(m.id) === 'running' ? 'pill-good' : 'pill-warn'">{{ statusLabel(statusFor(m.id)) }}</span>
          <button v-if="statusFor(m.id) === 'stopped'" :disabled="pending(m.id)" @click="run(m.id, 'enable')">{{ t('store.enable') }}</button>
          <button v-if="statusFor(m.id) === 'running'" class="secondary" :disabled="pending(m.id)" @click="run(m.id, 'disable')">{{ t('store.disable') }}</button>
          <button class="secondary" :disabled="pending(m.id)" @click="run(m.id, 'uninstall')">{{ t('store.uninstall') }}</button>

          <ul v-if="statusFor(m.id) === 'running' && (modules.links[m.id]?.length || m.internal_panel)" class="links">
            <li v-if="m.internal_panel">
              <router-link :to="m.internal_panel">{{ t('store.manage') }}</router-link>
            </li>
            <li v-for="l in modules.links[m.id]" v-show="m.address_kind !== 'webdav'" :key="l.name">
              <a :href="linkUrl(l.hostname, m.needs_tls)" target="_blank" rel="noopener">{{ l.name || t('store.open') }}</a>
            </li>
          </ul>
          <div v-if="statusFor(m.id) === 'running' && modules.links[m.id]?.length" class="address-box">
            <span class="address-label">{{ t('store.address') }}</span>
            <code dir="ltr">{{ cardAddress(m, modules.links[m.id][0].hostname) }}</code>
            <p v-if="m.connect_note" class="hint">{{ moduleNote(m) }}</p>
          </div>

          <div v-if="statusFor(m.id) === 'running' && hasPrimaryRoute(m)" class="visibility">
            <span class="pill" :class="isPrivate(m.id) ? 'pill-neutral' : 'pill-warn'">
              {{ isPrivate(m.id) ? t('store.private') : t('store.public') }}
            </span>
            <button class="secondary" :disabled="pending(m.id)" @click="toggleVisibility(m.id)">
              {{ isPrivate(m.id) ? t('store.makePublic') : t('store.makePrivate') }}
            </button>
            <p v-if="isPrivate(m.id) && modules.statuses[m.id]?.private_port" class="hint">
              {{ t('store.overVpn') }}
              <code dir="ltr">{{ INTERNAL_GATEWAY_IP }}:{{ modules.statuses[m.id]?.private_port }}</code>
            </p>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
h1 {
  margin-bottom: 0.35rem;
}
.subtitle {
  color: var(--text-dim);
  font-size: 0.92rem;
  margin: 0 0 1.75rem;
}
.header-row {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 1rem;
}
.address-box {
  flex-basis: 100%;
  margin-top: 0.4rem;
}
.address-label {
  font-size: 0.72rem;
  font-weight: 700;
  text-transform: uppercase;
  letter-spacing: 0.05em;
  color: var(--text-faint);
  margin-inline-end: 0.5rem;
}
.address-box code {
  user-select: all;
  font-size: 0.85rem;
}
.private-address {
  font-size: 0.85rem;
  color: var(--text-dim);
}
.update-failed {
  color: var(--danger-text);
  font-size: 0.85rem;
  margin: 0.5rem 0 0;
}
.update-notice {
  border: 1px solid var(--border);
  border-radius: 8px;
  padding: 0.65rem 0.75rem;
  margin-bottom: 0.75rem;
}
.update-notice .changelog {
  font-size: 0.85rem;
  margin: 0.4rem 0 0.6rem;
}
.grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(270px, 1fr));
  gap: 1rem;
}
.card {
  padding: 1.1rem 1.2rem;
}
.card h2 {
  font-size: 1.05rem;
  margin-bottom: 0.35rem;
}
.card p {
  color: var(--text-dim);
  font-size: 0.88rem;
  line-height: 1.55;
  margin: 0 0 0.5rem;
}
.category {
  text-transform: uppercase;
  letter-spacing: 0.04em;
  font-family: var(--font-ui);
  font-weight: 700;
  font-size: 0.68rem;
  color: var(--text-faint);
  margin-bottom: 0.75rem;
}
.config-form {
  display: flex;
  flex-direction: column;
  gap: 0.5rem;
  margin-top: 0.75rem;
}
.config-form label {
  display: flex;
  flex-direction: column;
  gap: 0.25rem;
  font-size: 0.85rem;
  font-weight: 500;
}
.actions {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  flex-wrap: wrap;
}
.installing .hint {
  font-size: 0.85rem;
  color: var(--text-dim);
  margin-top: 0.5rem;
}
.error-message {
  color: var(--danger-text);
  font-size: 0.85rem;
  margin-bottom: 0.6rem;
}
.secret-field {
  display: flex;
  gap: 0.4rem;
}
.secret-field input {
  flex: 1;
  font-family: var(--font-mono);
}
.links {
  list-style: none;
  display: flex;
  gap: 0.75rem;
  margin: 0;
  padding: 0;
  width: 100%;
  font-size: 0.85rem;
  font-weight: 600;
}
.visibility {
  width: 100%;
  display: flex;
  align-items: center;
  gap: 0.5rem;
  flex-wrap: wrap;
  margin-top: 0.5rem;
  padding-top: 0.65rem;
  border-top: 1px solid var(--border);
}
.visibility .hint {
  width: 100%;
  font-size: 0.82rem;
  color: var(--text-dim);
  margin: 0;
}
.header-row { flex-wrap: wrap; }
.grid { grid-template-columns: repeat(auto-fill, minmax(min(100%, 18rem), 1fr)); }
.grid > .card {
  display: flex;
  flex-direction: column;
  align-items: stretch;
  min-width: 0;
  padding: 1.25rem;
  overflow-wrap: anywhere;
}
.grid > .card h2 { font-size: 1.15rem; }
.grid > .card > .category {
  color: var(--text-dim);
  font-size: .72rem;
  margin-block: .25rem 1.1rem;
}
.grid > .card > div:last-child { margin-top: auto; }
.update-notice, .address-box {
  background: var(--surface-hover);
  border-radius: 8px;
  padding: .75rem;
}
.config-form {
  padding: .75rem;
  background: var(--surface-hover);
  border-radius: 8px;
}
.config-form input { min-width: 0; width: 100%; }
.visibility .pill { white-space: normal; }
.links { flex-wrap: wrap; }
.card .error-message, .update-notice .update-failed { color: var(--danger-text); }
@media (max-width: 540px) {
  .header-row { gap: .25rem; margin-bottom: 1rem; }
  .header-row .subtitle { margin-bottom: .65rem; }
  .secret-field { flex-wrap: wrap; }
  .secret-field input { flex-basis: 100%; }
}
</style>

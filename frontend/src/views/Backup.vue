<script setup lang="ts">
import { t, formatDateTime, formatSize } from '../i18n'
import { computed, onMounted, reactive, ref } from 'vue'
import { ApiError } from '../api/client'
import { useBackupStore } from '../stores/backup'
import type { BackupConfig } from '../api/types'

const backup = useBackupStore()
const busy = ref(false)
const saved = ref(false)
const ready = ref(false)
const problem = ref('')

// The API answers errors as {"detail": "..."}; show just the sentence.
function sentence(e: unknown): string {
  if (e instanceof ApiError) {
    try {
      return JSON.parse(e.message).detail || t('backup.wrong')
    } catch {
      /* not JSON */
    }
  }
  return t('backup.wrong')
}
async function attempt(fn: () => Promise<void>) {
  problem.value = ''
  busy.value = true
  try {
    await fn()
  } catch (e) {
    problem.value = sentence(e)
  } finally {
    busy.value = false
  }
}

// --- restore one file or folder ---
const browsePath = ref('')
const entries = ref<{ name: string; is_dir: boolean; size: number; mod_time: string }[]>([])
const browsing = ref(false)
const restored = ref('')
const browseError = ref('')
const retryPath = ref('')
const browsed = ref(false)
const crumbs = computed(() => {
  const parts = browsePath.value.split('/').filter(Boolean)
  return parts.map((name, i) => ({ name, path: parts.slice(0, i + 1).join('/') }))
})
async function openFolder(path: string) {
  if (browsing.value || busy.value) return
  browseError.value = ''
  retryPath.value = path
  browsing.value = true
  restored.value = ''
  versionsOf.value = ''
  try {
    const res = await backup.browse(path)
    browsePath.value = res.path
    entries.value = res.entries
    browsed.value = true
  } catch (e) {
    browseError.value = sentence(e)
  } finally {
    browsing.value = false
  }
}
// The copies the backup holds of one file.
const versionsOf = ref('')
const versions = ref<{ version: string; size: number; mod_time: string }[]>([])
async function toggleVersions(name: string) {
  const path = childPath(name)
  restored.value = ''
  if (versionsOf.value === path) {
    versionsOf.value = ''
    return
  }
  await attempt(async () => {
    versions.value = (await backup.versions(path)).versions
    versionsOf.value = path
  })
}
async function restoreCopy(version: string) {
  const path = versionsOf.value
  restored.value = ''
  await attempt(async () => {
    const res = await backup.restoreVersion(path, version)
    restored.value = t('backup.restoredAs', { name: res.restored_as.split('/').pop()! })
  })
}
function childPath(name: string) {
  return browsePath.value ? `${browsePath.value}/${name}` : name
}
async function restoreOne(name: string) {
  const path = childPath(name)
  if (!confirm(t('backup.confirmRestoreOne', { path }))) return
  restored.value = ''
  await attempt(async () => {
    await backup.restorePath(path)
    restored.value = t('backup.restoredOne', { path })
  })
}
// --- the backup key ---
const oldKey = ref('')
const copied = ref(false)
async function copyKey() {
  await navigator.clipboard.writeText(backup.key!.key!)
  copied.value = true
}
function downloadKey() {
  const link = document.createElement('a')
  link.href = URL.createObjectURL(new Blob([`${t('backup.keyFile')}\n\n${backup.key!.key}\n`], { type: 'text/plain' }))
  link.download = 'itbox-backup-key.txt'
  link.click()
  URL.revokeObjectURL(link.href)
}
async function confirmKey() {
  if (!confirm(t('backup.confirmKeySaved'))) return
  await attempt(() => backup.confirmKeySaved())
}
async function useOldKey() {
  await attempt(async () => {
    await backup.useKey(oldKey.value)
    oldKey.value = ''
    // What was browsed was read with the previous key.
    browsed.value = false
    entries.value = []
    browsePath.value = ''
    browseError.value = ''
  })
}
// The clipboard is only there on HTTPS and localhost.
const canCopy = !!navigator.clipboard

const form = reactive<BackupConfig>({
  destination: 'local',
  aws_access_key_id: '',
  aws_secret_access_key: '',
  aws_bucket: '',
  aws_region: '',
  sftp_host: '',
  sftp_port: 22,
  sftp_user: '',
  sftp_password: '',
  sftp_path: '',
  sftp_fingerprint: '',
  schedule: 'off',
})

async function load() {
  problem.value = ''
  try {
    await backup.fetchAll()
    if (backup.config) Object.assign(form, backup.config)
    ready.value = true
  } catch {
    problem.value = t('backup.loadFailed')
  }
}
onMounted(load)

const lastBackup = computed(() => backup.runs.find((r) => r.kind === 'backup'))

async function save() {
  if (busy.value || browsing.value) return
  busy.value = true
  saved.value = false
  problem.value = ''
  try {
    await backup.saveConfig(form)
    saved.value = true
    browsePath.value = ''
    browseError.value = ''
    restored.value = ''
    entries.value = []
    browsed.value = false
    // The server never echoes the secret back — keep whatever we just
    // sent showing in the field instead of it going blank after reload.
    const sentSecret = form.aws_secret_access_key
    const sentSftpPassword = form.sftp_password
    if (backup.config) Object.assign(form, backup.config)
    if (sentSecret) form.aws_secret_access_key = sentSecret
    if (sentSftpPassword) form.sftp_password = sentSftpPassword
  } catch (e) {
    problem.value = sentence(e)
  } finally {
    busy.value = false
  }
}

async function runNow() {
  await attempt(() => backup.runNow())
}

async function restoreNow() {
  if (!confirm(t('backup.confirmFiles'))) return
  await attempt(() => backup.restoreNow())
}

async function restorePlatformNow() {
  if (!confirm(t('backup.confirmAll'))) return
  await attempt(() => backup.restorePlatformNow())
}

function kindLabel(kind: string) {
  return kind === 'backup' ? t('nav.backup') : kind === 'restore-platform' ? t('backup.restoreAll') : t('backup.restoreFiles')
}

function when(iso: string) {
  return formatDateTime(iso)
}
</script>

<template>
  <div>
    <h1>{{ t('nav.backup') }}</h1>
    <p class="hint">
      {{ t('backup.intro') }}
    </p>

    <p v-if="problem" role="alert" class="error-message">{{ problem }}</p>
    <p v-if="!ready && backup.loading" role="status">{{ t('backup.loading') }}</p>
    <button v-else-if="!ready" @click="load">{{ t('common.retry') }}</button>
    <template v-else>
      <section v-if="!backup.key?.saved" class="card key">
        <h2>{{ t('backup.keyTitle') }}</h2>
        <p class="hint">{{ t('backup.keyHint') }}</p>
        <code class="key-value" dir="ltr">{{ backup.key?.key }}</code>
        <div class="key-actions">
          <button v-if="canCopy" type="button" class="secondary" @click="copyKey">{{ copied ? t('backup.copied') : t('backup.copy') }}</button>
          <button type="button" class="secondary" @click="downloadKey">{{ t('backup.download') }}</button>
          <button type="button" :disabled="busy" @click="confirmKey">{{ t('backup.keySaved') }}</button>
        </div>
      </section>
      <p v-else class="hint">{{ t('backup.encrypted') }}</p>
      <details class="old-key">
        <summary>{{ backup.key?.saved ? t('backup.changeKey') : t('backup.haveKey') }}</summary>
        <p class="hint">{{ backup.key?.saved ? t('backup.changeKeyHint') : t('backup.haveKeyHint') }}</p>
        <form class="key-actions" @submit.prevent="useOldKey">
          <input v-model="oldKey" type="text" dir="ltr" autocomplete="off" spellcheck="false" :aria-label="t('backup.keyLabel')" required />
          <button type="submit" :disabled="busy">{{ t('backup.useKey') }}</button>
        </form>
      </details>

      <div class="status-row">
        <span v-if="!lastBackup" class="pill pill-neutral">{{ t('backup.none') }}</span>
        <span v-else class="pill" :class="lastBackup.status === 'success' ? 'pill-good' : lastBackup.status === 'error' ? 'pill-bad' : 'pill-warn'">
          {{ lastBackup.status === 'running' ? t('backup.running') : lastBackup.status === 'success' ? t('backup.succeeded') : t('backup.failed') }}
        </span>
        <span v-if="lastBackup" class="hint-inline">{{ when(lastBackup.started_at) }}</span>
        <button :disabled="busy || !backup.key?.saved" @click="runNow">{{ busy ? t('users.working') : t('backup.now') }}</button>
        <button class="secondary" :disabled="busy" @click="restoreNow">{{ t('backup.restoreFiles') }}</button>
        <button class="secondary" :disabled="busy" @click="restorePlatformNow">{{ t('backup.restoreAll') }}…</button>
      </div>
      <p v-if="lastBackup?.status === 'error' && lastBackup.error_message" class="error-message">
        {{ lastBackup.error_message }}
      </p>

      <div class="cols">
      <form @submit.prevent="save" class="config-form card">
        <h2>{{ t('backup.destination') }}</h2>
        <label class="radio">
          <input type="radio" v-model="form.destination" value="local" />
          {{ t('backup.local') }}
        </label>
        <label class="radio">
          <input type="radio" v-model="form.destination" value="aws" />
          {{ t('backup.aws') }}
        </label>
        <label class="radio">
          <input type="radio" v-model="form.destination" value="sftp" />
          {{ t('backup.sftp') }}
        </label>

        <template v-if="form.destination === 'aws'">
          <label>
            {{ t('backup.keyId') }}
            <input v-model="form.aws_access_key_id" type="text" required />
          </label>
          <label>
            {{ t('backup.secret') }}
            <input v-model="form.aws_secret_access_key" type="password" :placeholder="t('backup.keepCurrent')" />
          </label>
          <label>
            {{ t('backup.bucket') }}
            <input v-model="form.aws_bucket" type="text" required />
          </label>
          <label>
            {{ t('backup.region') }}
            <input v-model="form.aws_region" type="text" placeholder="us-east-1" dir="ltr" required />
          </label>
        </template>

        <template v-if="form.destination === 'sftp'">
          <label>
            {{ t('backup.host') }}
            <input v-model="form.sftp_host" type="text" placeholder="nas.office.local" dir="ltr" required />
          </label>
          <label>
            {{ t('guide.port') }}
            <input v-model.number="form.sftp_port" type="number" min="1" max="65535" required />
          </label>
          <label>
            {{ t('common.username') }}
            <input v-model="form.sftp_user" type="text" autocomplete="off" required />
          </label>
          <label>
            {{ t('common.password') }}
            <input v-model="form.sftp_password" type="password" autocomplete="new-password" :placeholder="t('backup.keepCurrent')" />
          </label>
          <label>
            {{ t('backup.folder') }}
            <input v-model="form.sftp_path" type="text" placeholder="/backups/itbox" dir="ltr" required />
          </label>
          <p class="hint">
            {{ t('backup.identityHint') }}
            <template v-if="form.sftp_fingerprint"><br />{{ t('backup.identity') }} <code dir="ltr">{{ form.sftp_fingerprint }}</code></template>
          </p>
        </template>

        <h2>{{ t('backup.schedule') }}</h2>
        <label>
          <select v-model="form.schedule">
            <option value="off">{{ t('backup.off') }}</option>
            <option value="daily">{{ t('backup.daily') }}</option>
            <option value="weekly">{{ t('backup.weekly') }}</option>
          </select>
        </label>

        <button type="submit" :disabled="busy || browsing">{{ busy ? t('common.saving') : t('common.save') }}</button>
        <span v-if="saved" class="saved">{{ t('common.saved') }}</span>
      </form>

      <div>
      <h2>{{ t('backup.one') }}</h2>
      <p class="hint">{{ t('backup.oneHint') }}</p>
      <div class="card browse">
        <div v-if="browseError" role="alert">
          {{ browseError }}
          <button :disabled="busy" @click="openFolder(retryPath)">{{ t('common.retry') }}</button>
          <button v-if="browsed" @click="browseError = ''">{{ t('backup.back') }}</button>
        </div>
        <button v-else-if="!browsed && !browsing" :disabled="busy" class="secondary" @click="openFolder('')">{{ t('backup.browse') }}</button>
        <template v-else>
          <nav class="crumbs">
            <button class="link-btn" :disabled="busy || browsing" @click="openFolder('')">{{ t('nav.backup') }}</button>
            <template v-for="c in crumbs" :key="c.path">
              <span>›</span>
              <button class="link-btn" :disabled="busy || browsing" @click="openFolder(c.path)"><bdi>{{ c.name }}</bdi></button>
            </template>
          </nav>
          <p v-if="browsing" class="hint">{{ t('common.loading') }}</p>
          <p v-else-if="!entries.length" class="hint">{{ t('backup.emptyFolder') }}</p>
          <ul v-else class="browse-list">
            <li v-for="e in entries" :key="e.name">
              <button v-if="e.is_dir" class="link-btn" :disabled="busy || browsing" @click="openFolder(childPath(e.name))">📁 <bdi>{{ e.name }}</bdi></button>
              <span v-else>📄 <bdi>{{ e.name }}</bdi> <span class="hint-inline">{{ formatSize(e.size) }}</span></span>
              <span class="row-actions">
                <button v-if="!e.is_dir" class="secondary small" :disabled="busy" :aria-expanded="versionsOf === childPath(e.name)" @click="toggleVersions(e.name)">{{ t('backup.versions') }}</button>
                <button class="secondary small" :disabled="busy" @click="restoreOne(e.name)">{{ t('files.restore') }}</button>
              </span>
              <ul v-if="!e.is_dir && versionsOf === childPath(e.name)" class="versions">
                <li v-for="v in versions" :key="v.version">
                  <span>{{ when(v.mod_time) }} <span class="hint-inline">{{ formatSize(v.size) }}</span> <span v-if="!v.version" class="pill pill-neutral">{{ t('backup.latest') }}</span></span>
                  <button class="secondary small" :disabled="busy" @click="restoreCopy(v.version)">{{ t('backup.restoreCopy') }}</button>
                </li>
              </ul>
            </li>
          </ul>
        </template>
        <p v-if="restored" role="status" class="saved">{{ restored }}</p>
      </div>
      </div>
      </div>

      <h2>{{ t('backup.history') }}</h2>
      <div class="history" v-if="backup.runs.length">
        <table class="users-table">
          <thead>
            <tr>
              <th>{{ t('backup.started') }}</th>
              <th>{{ t('guide.type') }}</th>
              <th>{{ t('users.status') }}</th>
              <th>{{ t('backup.details') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="r in backup.runs" :key="r.started_at + r.kind">
              <td>{{ when(r.started_at) }}</td>
              <td>{{ kindLabel(r.kind) }}</td>
              <td><span class="pill" :class="r.status === 'success' ? 'pill-good' : r.status === 'error' ? 'pill-bad' : 'pill-warn'">{{ t(`backup.state.${r.status}`) }}</span></td>
              <td dir="auto">{{ r.error_message || '—' }}</td>
            </tr>
          </tbody>
        </table>
      </div>
      <p v-else class="hint">{{ t('common.noRuns') }}</p>
    </template>
  </div>
</template>

<style scoped>
h1 {
  margin-bottom: 0.75rem;
}
h2 {
  margin-top: 2rem;
}
.hint {
  font-size: 0.9rem;
  color: var(--text-dim);
  max-width: 40rem;
  margin-bottom: 1rem;
  line-height: 1.55;
}
.hint-inline {
  font-size: 0.85rem;
  color: var(--text-faint);
}
/* On a phone the history scrolls inside itself, not the whole page. */
.history {
  overflow-x: auto;
}
.browse {
  padding: 1rem 1.25rem;
}
.crumbs {
  display: flex;
  gap: 0.4rem;
  align-items: center;
  margin-bottom: 0.6rem;
  font-size: 0.9rem;
}
.browse-list {
  list-style: none;
  margin: 0;
  padding: 0;
}
.browse-list li {
  display: flex;
  flex-wrap: wrap;
  justify-content: space-between;
  align-items: center;
  gap: 0.5rem 1rem;
  padding: 0.4rem 0;
  border-bottom: 1px solid var(--border);
}
.row-actions {
  display: flex;
  gap: 0.5rem;
  margin-inline-start: auto;
}
.versions {
  flex-basis: 100%;
  list-style: none;
  margin: 0;
  padding-inline-start: 1.5rem;
}
.browse-list .versions li:last-child {
  border-bottom: 0;
}
.key {
  padding: 1.1rem;
  margin-bottom: 0.75rem;
  max-width: 40rem;
}
.key h2 {
  font-size: 0.95rem;
  margin: 0 0 0.5rem;
}
.key-value {
  display: block;
  overflow-wrap: anywhere;
  font-size: 1.1rem;
  margin-bottom: 0.75rem;
  user-select: all;
}
.key-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem;
}
.key-actions input {
  flex: 1 1 18rem;
  max-width: 26rem;
}
.old-key {
  font-size: 0.9rem;
  margin-bottom: 1.25rem;
}
.old-key summary {
  cursor: pointer;
  margin-bottom: 0.5rem;
}
.status-row {
  display: flex;
  align-items: center;
  gap: 0.75rem;
  margin-bottom: 1rem;
  flex-wrap: wrap;
}
.error-message {
  color: var(--danger-text);
  font-size: 0.9rem;
  max-width: 40rem;
}
.config-form {
  display: flex;
  flex-direction: column;
  gap: 0.5rem;
  padding: 1.1rem;
  margin-bottom: 1.5rem;
}
.config-form h2 {
  font-size: 0.95rem;
  margin: 0.5rem 0 0;
}
.config-form label {
  display: flex;
  flex-direction: column;
  gap: 0.3rem;
  font-size: 0.85rem;
  font-weight: 500;
}
.config-form label.radio {
  flex-direction: row;
  align-items: center;
  gap: 0.5rem;
  font-weight: 400;
}
.config-form button {
  align-self: flex-start;
  margin-top: 0.25rem;
}
.saved {
  color: var(--success-text);
  font-size: 0.85rem;
  font-weight: 600;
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
</style>

<script setup lang="ts">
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
      return JSON.parse(e.message).detail || 'Something went wrong.'
    } catch {
      /* not JSON */
    }
  }
  return 'Something went wrong.'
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
function childPath(name: string) {
  return browsePath.value ? `${browsePath.value}/${name}` : name
}
async function restoreOne(name: string) {
  const path = childPath(name)
  if (!confirm(`Restore "${path}" from the backup? Files you changed since the backup are left as they are.`)) return
  restored.value = ''
  await attempt(async () => {
    await backup.restorePath(path)
    restored.value = `Restore complete for "${path}". Newer files were kept.`
  })
}
function size(n: number) {
  return n >= 1048576 ? `${(n / 1048576).toFixed(1)} MB` : n >= 1024 ? `${Math.ceil(n / 1024)} KB` : `${n} B`
}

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
    problem.value = 'Couldn’t load backup settings and history. Check your connection and try again.'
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
  if (!confirm('Restore files from the backup into WebDAV? Missing files will be restored and older copies updated. Newer files will be kept.')) return
  await attempt(() => backup.restoreNow())
}

async function restorePlatformNow() {
  if (!confirm('Restore the WHOLE platform from the backup? This REPLACES the current users, settings, wiki, chat and module data with the backup, and reinstalls every module. Only do this on a fresh install after a failure.')) return
  await attempt(() => backup.restorePlatformNow())
}

function kindLabel(kind: string) {
  return kind === 'backup' ? 'Backup' : kind === 'restore-platform' ? 'Restore everything' : 'Restore files'
}

function formatTime(iso: string) {
  return new Date(iso).toLocaleString()
}
</script>

<template>
  <div>
    <h1>Backup</h1>
    <p class="hint">
      Backs up everyone's files plus the platform itself — users, settings,
      wiki, chat and each module's data — to one of: the backup storage
      built into this platform (no setup needed), your own AWS S3 bucket, or
      an SFTP server. The built-in storage lives on this same server, so
      it protects against deleted files but not a dead disk — use AWS or
      SFTP on another machine for that. "Restore files" recovers missing files and keeps newer copies. "Restore everything" is
      for rebuilding a fresh install after a failure.
    </p>

    <p v-if="problem" role="alert" class="error-message">{{ problem }}</p>
    <p v-if="!ready && backup.loading" role="status">Loading backup settings…</p>
    <button v-else-if="!ready" @click="load">Retry</button>
    <template v-else>
      <div class="status-row">
        <span v-if="!lastBackup" class="pill pill-neutral">No backups yet</span>
        <span v-else class="pill" :class="lastBackup.status === 'success' ? 'pill-good' : lastBackup.status === 'error' ? 'pill-bad' : 'pill-warn'">
          {{ lastBackup.status === 'running' ? 'Backing up…' : lastBackup.status === 'success' ? 'Last backup succeeded' : 'Last backup failed' }}
        </span>
        <span v-if="lastBackup" class="hint-inline">{{ formatTime(lastBackup.started_at) }}</span>
        <button :disabled="busy" @click="runNow">{{ busy ? 'Working…' : 'Back up now' }}</button>
        <button class="secondary" :disabled="busy" @click="restoreNow">Restore files</button>
        <button class="secondary" :disabled="busy" @click="restorePlatformNow">Restore everything…</button>
      </div>
      <p v-if="lastBackup?.status === 'error' && lastBackup.error_message" class="error-message">
        {{ lastBackup.error_message }}
      </p>

      <form @submit.prevent="save" class="config-form card">
        <h2>Destination</h2>
        <label class="radio">
          <input type="radio" v-model="form.destination" value="local" />
          This platform's own backup storage (default — install the Backup Storage module first)
        </label>
        <label class="radio">
          <input type="radio" v-model="form.destination" value="aws" />
          My own AWS S3 bucket
        </label>
        <label class="radio">
          <input type="radio" v-model="form.destination" value="sftp" />
          An SFTP server (a NAS, or another machine)
        </label>

        <template v-if="form.destination === 'aws'">
          <label>
            AWS access key ID
            <input v-model="form.aws_access_key_id" type="text" required />
          </label>
          <label>
            AWS secret access key
            <input v-model="form.aws_secret_access_key" type="password" placeholder="Leave blank to keep the current one" />
          </label>
          <label>
            Bucket name
            <input v-model="form.aws_bucket" type="text" required />
          </label>
          <label>
            Region
            <input v-model="form.aws_region" type="text" placeholder="e.g. us-east-1" required />
          </label>
        </template>

        <template v-if="form.destination === 'sftp'">
          <label>
            Server address
            <input v-model="form.sftp_host" type="text" placeholder="e.g. nas.office.local" required />
          </label>
          <label>
            Port
            <input v-model.number="form.sftp_port" type="number" min="1" max="65535" required />
          </label>
          <label>
            User name
            <input v-model="form.sftp_user" type="text" autocomplete="off" required />
          </label>
          <label>
            Password
            <input v-model="form.sftp_password" type="password" autocomplete="new-password" placeholder="Leave blank to keep the current one" />
          </label>
          <label>
            Folder for the backups
            <input v-model="form.sftp_path" type="text" placeholder="e.g. /backups/itbox" required />
          </label>
          <p class="hint">
            Saving connects to the server and remembers its identity; later
            backups are refused if a different machine answers. Press Save
            again if you replace that server.
            <template v-if="form.sftp_fingerprint"><br />Server identity: <code>{{ form.sftp_fingerprint }}</code></template>
          </p>
        </template>

        <h2>Schedule</h2>
        <label>
          <select v-model="form.schedule">
            <option value="off">Off (only when I click "Back up now")</option>
            <option value="daily">Daily</option>
            <option value="weekly">Weekly</option>
          </select>
        </label>

        <button type="submit" :disabled="busy || browsing">{{ busy ? 'Saving…' : 'Save' }}</button>
        <span v-if="saved" class="saved">Saved.</span>
      </form>

      <h2>Restore a file or folder</h2>
      <p class="hint">Lost one file? Find it in the last backup and put just that back. Anything you changed since the backup is left alone.</p>
      <div class="card browse">
        <div v-if="browseError" role="alert">
          {{ browseError }}
          <button :disabled="busy" @click="openFolder(retryPath)">Retry</button>
          <button v-if="browsed" @click="browseError = ''">Back</button>
        </div>
        <button v-else-if="!browsed && !browsing" :disabled="busy" class="secondary" @click="openFolder('')">Browse the backup</button>
        <template v-else>
          <nav class="crumbs">
            <button class="link-btn" :disabled="busy || browsing" @click="openFolder('')">Backup</button>
            <template v-for="c in crumbs" :key="c.path">
              <span>›</span>
              <button class="link-btn" :disabled="busy || browsing" @click="openFolder(c.path)">{{ c.name }}</button>
            </template>
          </nav>
          <p v-if="browsing" class="hint">Loading…</p>
          <p v-else-if="!entries.length" class="hint">No backed-up files in this folder.</p>
          <ul v-else class="browse-list">
            <li v-for="e in entries" :key="e.name">
              <button v-if="e.is_dir" class="link-btn" :disabled="busy || browsing" @click="openFolder(childPath(e.name))">📁 {{ e.name }}</button>
              <span v-else>📄 {{ e.name }} <span class="hint-inline">{{ size(e.size) }}</span></span>
              <button class="secondary small" :disabled="busy" @click="restoreOne(e.name)">Restore</button>
            </li>
          </ul>
        </template>
        <p v-if="restored" role="status" class="saved">{{ restored }}</p>
      </div>

      <h2>History</h2>
      <table class="users-table" v-if="backup.runs.length">
        <thead>
          <tr>
            <th>Started</th>
            <th>Type</th>
            <th>Status</th>
            <th>Details</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="r in backup.runs" :key="r.started_at + r.kind">
            <td>{{ formatTime(r.started_at) }}</td>
            <td>{{ kindLabel(r.kind) }}</td>
            <td><span class="pill" :class="r.status === 'success' ? 'pill-good' : r.status === 'error' ? 'pill-bad' : 'pill-warn'">{{ r.status }}</span></td>
            <td>{{ r.error_message || '—' }}</td>
          </tr>
        </tbody>
      </table>
      <p v-else class="hint">No backups have run yet.</p>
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
.browse {
  max-width: 40rem;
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
  justify-content: space-between;
  align-items: center;
  gap: 1rem;
  padding: 0.4rem 0;
  border-bottom: 1px solid var(--border);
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
  max-width: 28rem;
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
  text-align: left;
  padding: 0.6rem 0.7rem;
  font-family: var(--font-ui);
  font-size: 0.72rem;
  text-transform: uppercase;
  letter-spacing: 0.05em;
  color: var(--text-faint);
  border-bottom: 1px solid var(--border);
}
.users-table td {
  text-align: left;
  padding: 0.6rem 0.7rem;
  border-bottom: 1px solid var(--border);
}
</style>

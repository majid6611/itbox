<script setup lang="ts">
// The admin chooses the mail provider and, where it has an API, manages
// mailboxes. Nobody's mail is shown here.
import { computed, onMounted, reactive, ref } from 'vue'
import { api, errorText } from '../api/client'
import { formatDateTime, formatSize, t } from '../i18n'
import type { MailAccount } from '../mail'

interface Server { host: string; port: number; security: string }
interface Provider { id: string; name: string; imap: Server; smtp: Server; api_url?: string; api_user?: boolean }
interface Page {
  settings: { provider: string; imap: Server; smtp: Server; api_url: string; api_user: string }
  has_key: boolean; providers: Provider[]; accounts: MailAccount[] | null; people: string[] | null
}
interface Domain { name: string; status: string }
interface Mailbox { address: string; name: string; active: boolean; used_mb: number; quota_mb: number }
interface Alias { address: string; to: string[] | null }

const page = ref<Page | null>(null)
const form = reactive({ provider: '', imap: { host: '', port: 993, security: 'tls' }, smtp: { host: '', port: 465, security: 'tls' }, api_url: '', api_user: '', api_key: '' })
const chosen = computed(() => page.value?.providers.find((p) => p.id === form.provider))
const saved = computed(() => page.value?.providers.find((p) => p.id === page.value?.settings.provider))
const managing = computed(() => !!saved.value?.api_url && !!page.value?.has_key)

const problem = ref('')
const notice = ref('')
const busy = ref(false)
const domains = ref<Domain[]>([])
const domain = ref('')
const mailboxes = ref<Mailbox[]>([])
const aliases = ref<Alias[]>([])
const box = reactive({ local: '', name: '', password: '', person: '' })
const alias = reactive({ local: '', to: '' })
const giving = ref('')
const changing = ref('')
const give = reactive({ person: '', password: '' })
const newPassword = ref('')

function fill() {
  const s = page.value!.settings
  if (!s.provider) return
  Object.assign(form, { provider: s.provider, imap: { ...s.imap }, smtp: { ...s.smtp }, api_url: s.api_url, api_user: s.api_user, api_key: '' })
}
function choose() {
  const p = chosen.value!
  Object.assign(form, { imap: { ...p.imap }, smtp: { ...p.smtp }, api_url: p.api_url ?? '', api_user: '', api_key: '' })
}

async function load() {
  page.value = await api.get<Page>('/email/settings')
}
async function loadDomain() {
  mailboxes.value = []
  aliases.value = []
  const name = domain.value
  if (!name) return
  const [m, a] = await Promise.all([
    api.get<Mailbox[]>(`/email/mailboxes?domain=${encodeURIComponent(name)}`),
    api.get<Alias[]>(`/email/aliases?domain=${encodeURIComponent(name)}`),
  ])
  if (name !== domain.value) return
  mailboxes.value = m
  aliases.value = a
}
async function loadManaged() {
  if (!managing.value) return
  domains.value = await api.get<Domain[]>('/email/domains')
  if (!domains.value.some((d) => d.name === domain.value)) domain.value = domains.value[0]?.name ?? ''
  await loadDomain()
}

// Runs a change, says what happened, then shows the new state.
async function run(change: () => Promise<unknown>, done = '') {
  if (busy.value) return false
  busy.value = true
  problem.value = notice.value = ''
  let ok = true
  try {
    await change()
    notice.value = done
  } catch (e) {
    problem.value = errorText(e, t('mailAdmin.failed'))
    ok = false
  }
  try {
    await load()
    await loadManaged()
  } catch (e) {
    problem.value ||= errorText(e, t('mailAdmin.failed'))
  }
  busy.value = false
  return ok
}

onMounted(async () => {
  try {
    await load()
    fill()
    await loadManaged()
  } catch (e) {
    problem.value = errorText(e, t('mailAdmin.failed'))
  }
})

const save = () => run(async () => { await api.put('/email/settings', form); form.api_key = '' }, t('mailAdmin.saved'))
const pickDomain = () => run(async () => {})
async function createBox() {
  let warning = ''
  const ok = await run(async () => {
    warning = (await api.post<{ warning?: string }>('/email/mailboxes', { domain: domain.value, ...box })).warning ?? ''
  }, t('mailAdmin.created'))
  if (ok) Object.assign(box, { local: '', name: '', password: '', person: '' })
  if (warning) problem.value = t('mailAdmin.notConnected')
}
const toggle = (m: Mailbox) => {
  if (m.active && !confirm(t('mailAdmin.confirmOff', { address: m.address }))) return
  void run(() => api.patch('/email/mailboxes', { address: m.address, active: !m.active }))
}
async function setPassword() {
  if (await run(() => api.patch('/email/mailboxes', { address: changing.value, password: newPassword.value }), t('mailAdmin.passwordChanged'))) {
    changing.value = newPassword.value = ''
  }
}
async function connect() {
  if (await run(() => api.post('/email/assign', { person: give.person, address: giving.value, name: '', password: give.password }), t('mailAdmin.connected'))) {
    giving.value = give.password = ''
  }
}
function destroy(m: Mailbox) {
  if (prompt(t('mailAdmin.confirmDelete', { address: m.address })) !== m.address) return
  void run(() => api.delete(`/email/mailboxes?address=${encodeURIComponent(m.address)}`))
}
async function addAlias() {
  if (await run(() => api.post('/email/aliases', { domain: domain.value, ...alias }))) Object.assign(alias, { local: '', to: '' })
}
function removeAlias(a: Alias) {
  if (confirm(t('mailAdmin.confirmAlias', { address: a.address }))) void run(() => api.delete(`/email/aliases?address=${encodeURIComponent(a.address)}`))
}
function unlink(a: MailAccount) {
  if (confirm(t('mailAdmin.confirmUnlink', { address: a.address, name: a.username ?? '' }))) void run(() => api.delete(`/email/accounts/${a.id}`))
}
</script>

<template>
  <div>
    <h1>{{ t('mailAdmin.title') }}</h1>
    <p class="dim">{{ t('mailAdmin.intro') }}</p>
    <p v-if="problem" role="alert" class="error-message">{{ problem }}</p>
    <p v-if="notice" role="status">{{ notice }}</p>
    <p v-if="!page && !problem" role="status">{{ t('common.loading') }}</p>

    <template v-if="page">
      <form class="card pad" @submit.prevent="save">
        <h2>{{ t('mailAdmin.provider') }}</h2>
        <label>{{ t('mailAdmin.provider') }}
          <select v-model="form.provider" required @change="choose">
            <option value="" disabled>{{ t('mailAdmin.choose') }}</option>
            <option v-for="p in page.providers" :key="p.id" :value="p.id">{{ p.name }}</option>
          </select>
        </label>
        <template v-if="chosen">
          <p class="hint">{{ t(`mailAdmin.about.${chosen.id}`) }}</p>
          <details :open="chosen.id === 'other'">
            <summary>{{ t('mailAdmin.servers') }}</summary>
            <div v-for="key in ['imap', 'smtp'] as const" :key="key" class="server">
              <label>{{ t(`mailAdmin.${key}`) }}<input v-model="form[key].host" type="text" required dir="ltr" /></label>
              <label>{{ t('mailAdmin.port') }}<input v-model.number="form[key].port" type="number" min="1" max="65535" required /></label>
              <label>{{ t('mailAdmin.security') }}
                <select v-model="form[key].security"><option value="tls">TLS</option><option value="starttls">STARTTLS</option></select>
              </label>
            </div>
          </details>
          <fieldset v-if="chosen.api_url">
            <legend>{{ t('mailAdmin.manage') }}</legend>
            <p class="hint">{{ t('mailAdmin.keyHint') }}</p>
            <label v-if="chosen.api_user">{{ t('mailAdmin.apiUser') }}<input v-model="form.api_user" type="email" autocomplete="off" dir="ltr" /></label>
            <label>{{ t('mailAdmin.apiKey') }}
              <input v-model="form.api_key" type="password" autocomplete="off" dir="ltr" :placeholder="page.has_key && form.provider === page.settings.provider ? t('mailAdmin.keySaved') : ''" />
            </label>
            <details><summary>{{ t('mailAdmin.apiAddress') }}</summary><input v-model="form.api_url" type="url" dir="ltr" :aria-label="t('mailAdmin.apiAddress')" /></details>
          </fieldset>
        </template>
        <p><button type="submit" :disabled="busy || !form.provider">{{ t('common.save') }}</button></p>
      </form>

      <template v-if="managing">
        <section class="card pad">
          <h2>{{ t('mailAdmin.mailboxes') }}</h2>
          <p v-if="!domains.length" class="dim">{{ t('mailAdmin.noDomains') }}</p>
          <template v-else>
            <label>{{ t('mailAdmin.domain') }}
              <select v-model="domain" @change="pickDomain">
                <option v-for="d in domains" :key="d.name" :value="d.name">{{ d.name }}{{ d.status ? ` (${d.status})` : '' }}</option>
              </select>
            </label>
            <div class="table-wrap">
              <table>
                <tbody>
                  <tr v-for="m in mailboxes" :key="m.address">
                    <td><bdi>{{ m.address }}</bdi><br /><span class="dim">{{ m.name }}</span></td>
                    <td>{{ formatSize(m.used_mb * 1048576) }}<span v-if="m.quota_mb" class="dim"> / {{ formatSize(m.quota_mb * 1048576) }}</span></td>
                    <td><span class="pill" :class="m.active ? 'pill-good' : 'pill-neutral'">{{ m.active ? t('mailAdmin.on') : t('mailAdmin.off') }}</span></td>
                    <td class="actions">
                      <button type="button" class="secondary" :disabled="busy" @click="giving = m.address; changing = ''">{{ t('mailAdmin.connect') }}</button>
                      <button type="button" class="secondary" :disabled="busy" @click="changing = m.address; giving = ''">{{ t('mailAdmin.password') }}</button>
                      <button type="button" class="secondary" :disabled="busy" @click="toggle(m)">{{ m.active ? t('mailAdmin.switchOff') : t('mailAdmin.switchOn') }}</button>
                      <button type="button" class="secondary" :disabled="busy" @click="destroy(m)">{{ t('mailAdmin.delete') }}</button>
                    </td>
                  </tr>
                </tbody>
              </table>
            </div>
            <form v-if="giving" class="inline" @submit.prevent="connect">
              <strong><bdi>{{ giving }}</bdi></strong>
              <label>{{ t('mailAdmin.person') }}
                <select v-model="give.person" required><option v-for="p in page.people" :key="p" :value="p">{{ p }}</option></select>
              </label>
              <label>{{ saved?.id === 'atriomail' ? t('mailAdmin.passwordOptional') : t('mailAdmin.mailboxPassword') }}<input v-model="give.password" type="password" autocomplete="off" :required="saved?.id !== 'atriomail'" dir="ltr" /></label>
              <button type="submit" :disabled="busy">{{ t('mailAdmin.connect') }}</button>
              <button type="button" class="secondary" @click="giving = ''">{{ t('common.cancel') }}</button>
            </form>
            <form v-if="changing" class="inline" @submit.prevent="setPassword">
              <strong><bdi>{{ changing }}</bdi></strong>
              <label>{{ t('mailAdmin.newPassword') }}<input v-model="newPassword" type="password" autocomplete="new-password" minlength="10" required dir="ltr" /></label>
              <button type="submit" :disabled="busy">{{ t('common.save') }}</button>
              <button type="button" class="secondary" @click="changing = ''">{{ t('common.cancel') }}</button>
            </form>

            <h3>{{ t('mailAdmin.newMailbox') }}</h3>
            <p class="hint">{{ t('mailAdmin.costs') }}</p>
            <form class="inline" @submit.prevent="createBox">
              <label>{{ t('mailAdmin.before') }}<span class="at" dir="ltr"><input v-model="box.local" type="text" required /> @{{ domain }}</span></label>
              <label>{{ t('mailAdmin.fullName') }}<input v-model="box.name" type="text" required maxlength="200" dir="auto" /></label>
              <label>{{ t('mailAdmin.newPassword') }}<input v-model="box.password" type="password" autocomplete="new-password" minlength="10" required dir="ltr" /></label>
              <label>{{ t('mailAdmin.person') }}
                <select v-model="box.person"><option value="">{{ t('mailAdmin.nobody') }}</option><option v-for="p in page.people" :key="p" :value="p">{{ p }}</option></select>
              </label>
              <button type="submit" :disabled="busy">{{ t('mailAdmin.create') }}</button>
            </form>

            <h3>{{ t('mailAdmin.aliases') }}</h3>
            <ul>
              <li v-for="a in aliases" :key="a.address"><bdi>{{ a.address }}</bdi> → <bdi>{{ (a.to ?? []).join(', ') }}</bdi> <button type="button" class="secondary" :disabled="busy" @click="removeAlias(a)">{{ t('mailAdmin.delete') }}</button></li>
            </ul>
            <form class="inline" @submit.prevent="addAlias">
              <label>{{ t('mailAdmin.before') }}<span class="at" dir="ltr"><input v-model="alias.local" type="text" required /> @{{ domain }}</span></label>
              <label>{{ t('mailAdmin.deliverTo') }}<input v-model="alias.to" type="text" required dir="ltr" /></label>
              <button type="submit" :disabled="busy">{{ t('mailAdmin.addAlias') }}</button>
            </form>
          </template>
        </section>
      </template>

      <section class="card pad">
        <h2>{{ t('mailAdmin.accounts') }}</h2>
        <p v-if="!page.accounts?.length" class="dim">{{ t('mailAdmin.noAccounts') }}</p>
        <div v-else class="table-wrap">
          <table>
            <tbody>
              <tr v-for="a in page.accounts" :key="a.id">
                <td>{{ a.username }}</td>
                <td><bdi>{{ a.address }}</bdi></td>
                <td><span v-if="a.problem" class="pill pill-bad">{{ t('mailAdmin.needsPassword') }}</span><span v-else class="dim">{{ a.synced_at ? formatDateTime(a.synced_at) : t('mailAdmin.copying') }}</span></td>
                <td><button type="button" class="secondary" :disabled="busy" @click="unlink(a)">{{ t('mailAdmin.unlink') }}</button></td>
              </tr>
            </tbody>
          </table>
        </div>
      </section>
    </template>
  </div>
</template>

<style scoped>
.pad { padding: 1rem; margin-bottom: 1rem; }
.pad > label, fieldset label { display: flex; flex-direction: column; gap: 0.25rem; margin-bottom: 0.6rem; max-width: 26rem; }
.server, .inline { display: flex; flex-wrap: wrap; gap: 0.6rem; align-items: flex-end; margin: 0.6rem 0; }
.server label, .inline label { display: flex; flex-direction: column; gap: 0.25rem; }
fieldset { border: 1px solid var(--border); border-radius: 8px; }
.actions { display: flex; flex-wrap: wrap; gap: 0.35rem; }
.dim { color: var(--text-dim); }
</style>

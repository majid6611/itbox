<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { onBeforeRouteLeave } from 'vue-router'
import { api, errorText } from '../../api/client'
import { formatDate, t } from '../../i18n'
import { usePortalModulesStore } from '../../stores/portalModules'
import Compose from '../../components/mail/Compose.vue'
import MessageView from '../../components/mail/MessageView.vue'
import type { Draft, MailAccount, MailFolder, MailMessage, MailSummary } from '../../mail'

interface Setup { configured: boolean; provider?: { id: string; name: string }; accounts: MailAccount[] | null }

const modules = usePortalModulesStore()
const setup = ref<Setup | null>(null)
const accounts = computed(() => setup.value?.accounts ?? [])
const accountID = ref(0)
const account = computed(() => accounts.value.find((a) => a.id === accountID.value))
const folders = ref<MailFolder[]>([])
const folderID = ref(0)
const messages = ref<MailSummary[]>([])
const more = ref(false)
const search = ref('')
const searched = ref('')
const askAI = ref(false)
const aiReady = ref(false)
const open = ref<MailMessage | null>(null)
const draft = ref<Draft | null>(null)
const writing = ref<InstanceType<typeof Compose> | null>(null)
// Asked before anything that would close a half-written message.
const mayLeave = () => writing.value?.mayLeave() ?? true
onBeforeRouteLeave(mayLeave)
const problem = ref('')
const notice = ref('')
const adding = ref(false)
const busy = ref(false)
const form = reactive({ address: '', password: '', name: '' })
let timer: ReturnType<typeof setInterval> | undefined
// Only the latest request may change what is shown.
let listing = 0
let opening = 0

async function loadSetup() {
  setup.value = await api.get<Setup>('/portal/email/setup')
  if (!account.value) accountID.value = accounts.value[0]?.id ?? 0
}

async function loadFolders() {
  const id = accountID.value
  if (!id) return
  const list = await api.get<MailFolder[]>(`/portal/email/accounts/${id}/folders`)
  if (id !== accountID.value) return
  folders.value = list
  if (!list.some((f) => f.id === folderID.value)) folderID.value = (list.find((f) => f.role === 'inbox') ?? list[0])?.id ?? 0
}

function listURL(before?: number) {
  const q = new URLSearchParams()
  if (searched.value) {
    q.set('account', String(accountID.value))
    q.set('q', searched.value)
    if (askAI.value) q.set('match', 'any')
  } else {
    q.set('folder', String(folderID.value))
  }
  if (before) q.set('before', String(before))
  return `/portal/email/messages?${q}`
}

async function loadList() {
  const n = ++listing
  if (!accountID.value || (!folderID.value && !searched.value)) {
    messages.value = []
    return
  }
  const res = await api.get<{ messages: MailSummary[]; more: boolean }>(listURL())
  if (n !== listing) return
  messages.value = res.messages
  more.value = res.more
}
async function older() {
  const n = ++listing
  const res = await api.get<{ messages: MailSummary[]; more: boolean }>(listURL(messages.value.at(-1)?.id))
  if (n !== listing) return
  messages.value.push(...res.messages)
  more.value = res.more
}

async function attempt(run: () => Promise<unknown>) {
  problem.value = ''
  try {
    await run()
  } catch (e) {
    problem.value = errorText(e, t('mail.failed'))
  }
}

async function refresh() {
  await loadSetup()
  await loadFolders()
  // Don't throw away older messages the person asked to see.
  if (messages.value.length <= 50) await loadList()
}

const reload = () => attempt(async () => { await loadSetup(); await loadFolders(); await loadList() })

async function chooseAccount() {
  folderID.value = 0
  open.value = null
  search.value = searched.value = ''
  await attempt(async () => { await loadFolders(); await loadList() })
}
async function chooseFolder(id: number) {
  if (!mayLeave()) return
  folderID.value = id
  open.value = draft.value = null
  search.value = searched.value = ''
  messages.value = []
  await attempt(loadList)
}

async function runSearch() {
  const text = search.value.trim()
  open.value = null
  await attempt(async () => {
    searched.value = text
    if (text && askAI.value) {
      busy.value = true
      try {
        const res = await api.post<{ words: string }>('/portal/ai/email-search', { question: text })
        searched.value = res.words || text
        notice.value = t('mail.searchedFor', { words: searched.value })
      } finally {
        busy.value = false
      }
    } else {
      notice.value = ''
    }
    await loadList()
  })
}

async function read(m: MailSummary) {
  if (!mayLeave()) return
  const n = ++opening
  draft.value = null
  notice.value = ''
  await attempt(async () => {
    const full = await api.get<MailMessage>(`/portal/email/messages/${m.id}`)
    if (n !== opening) return
    open.value = full
    if (!m.seen) {
      await api.patch(`/portal/email/messages/${m.id}`, { seen: true })
      m.seen = full.seen = true
      await loadFolders()
    }
  })
}

async function changed(gone: boolean) {
  if (gone) open.value = null
  else if (open.value) open.value = await api.get<MailMessage>(`/portal/email/messages/${open.value.id}`).catch(() => null)
  await reload()
}

function write() {
  if (!mayLeave()) return
  open.value = null
  notice.value = ''
  draft.value = { account: accountID.value, to: '', cc: '', bcc: '', subject: '', text: '', kept: [] }
}
async function sent(text: string) {
  draft.value = open.value = null
  notice.value = text
  await reload()
  // The provider's copy shows up a moment later.
  setTimeout(() => void refresh().catch(() => {}), 4000)
}

async function connect() {
  if (busy.value) return
  busy.value = true
  await attempt(async () => {
    const res = await api.post<{ id: number }>('/portal/email/accounts', form)
    form.password = ''
    adding.value = false
    await loadSetup()
    accountID.value = res.id
    await chooseAccount()
  })
  busy.value = false
}
async function repassword() {
  busy.value = true
  await attempt(async () => {
    await api.put(`/portal/email/accounts/${accountID.value}`, { password: form.password, name: account.value?.name ?? '' })
    form.password = ''
    await reload()
  })
  busy.value = false
}
async function disconnect() {
  if (!mayLeave()) return
  if (!confirm(t('mail.confirmDisconnect', { address: account.value?.address ?? '' }))) return
  await attempt(async () => {
    await api.delete(`/portal/email/accounts/${accountID.value}`)
    accountID.value = folderID.value = 0
    folders.value = []
    messages.value = []
    open.value = draft.value = null
    await reload()
  })
}
const syncNow = () => attempt(async () => {
  await api.post(`/portal/email/accounts/${accountID.value}/sync`)
  setTimeout(() => void refresh().catch(() => {}), 3000)
})

onMounted(async () => {
  await reload()
  // Quicker at first, while a new account's mail is still being copied.
  let ticks = 0
  timer = setInterval(() => {
    if (++ticks % 3 === 0 || !account.value?.synced_at) void refresh().catch(() => {})
  }, 5000)
})
// The list of installed modules can arrive after this page has opened.
watch(
  () => modules.modules['ai-assistant'],
  (installed) => {
    if (installed) api.get<{ ready: boolean }>('/portal/ai/status').then((s) => (aiReady.value = s.ready)).catch(() => {})
  },
  { immediate: true },
)
onBeforeUnmount(() => clearInterval(timer))

const folderName = (f: MailFolder) => (f.role ? t(`mail.folder.${f.role}`) : f.name)
const inSent = computed(() => !searched.value && ['sent', 'drafts'].includes(folders.value.find((f) => f.id === folderID.value)?.role ?? ''))
</script>

<template>
  <div>
    <header class="page-head">
      <div><h1>{{ t('mail.title') }}</h1></div>
      <button v-if="account && !account.problem" type="button" @click="write">{{ t('mail.write') }}</button>
    </header>
    <p v-if="problem" role="alert" class="error-message">{{ problem }}</p>
    <p v-if="notice" role="status">{{ notice }}</p>
    <p v-if="!setup && !problem" role="status">{{ t('common.loading') }}</p>

    <p v-else-if="setup && !setup.configured" class="card pad">{{ t('mail.notSetUp') }}</p>

    <form v-else-if="setup && (!accounts.length || adding)" class="card pad narrow" @submit.prevent="connect">
      <h2>{{ t('mail.connect') }}</h2>
      <p class="hint">{{ t('mail.connectHint', { provider: setup.provider?.name ?? '' }) }}</p>
      <label>{{ t('mail.address') }}<input v-model="form.address" type="email" required autocomplete="email" dir="ltr" /></label>
      <label>{{ t('mail.password') }}<input v-model="form.password" type="password" required autocomplete="off" dir="ltr" /></label>
      <label>{{ t('mail.yourName') }}<input v-model="form.name" type="text" maxlength="200" dir="auto" /></label>
      <p class="actions">
        <button type="submit" :disabled="busy">{{ busy ? t('mail.connecting') : t('mail.connectButton') }}</button>
        <button v-if="accounts.length" type="button" class="secondary" @click="adding = false">{{ t('common.cancel') }}</button>
      </p>
    </form>

    <template v-else-if="setup && account">
      <div class="bar">
        <select v-model="accountID" :aria-label="t('mail.account')" @change="chooseAccount">
          <option v-for="a in accounts" :key="a.id" :value="a.id">{{ a.address }}</option>
        </select>
        <form class="search" role="search" @submit.prevent="runSearch">
          <input v-model="search" type="search" :placeholder="t('mail.search')" :aria-label="t('mail.search')" dir="auto" />
          <label v-if="aiReady" class="ask"><input v-model="askAI" type="checkbox" /> {{ t('mail.askAI') }}</label>
          <button type="submit" class="secondary" :disabled="busy">{{ t('mail.searchButton') }}</button>
        </form>
        <button type="button" class="secondary" @click="syncNow">{{ t('mail.check') }}</button>
        <button type="button" class="secondary" @click="adding = true">{{ t('mail.addAccount') }}</button>
        <button type="button" class="secondary" @click="disconnect">{{ t('mail.disconnect') }}</button>
      </div>

      <form v-if="account.problem" class="card pad narrow" @submit.prevent="repassword">
        <p role="alert" class="error-message">{{ t('mail.passwordProblem') }}</p>
        <label>{{ t('mail.password') }}<input v-model="form.password" type="password" required autocomplete="off" dir="ltr" /></label>
        <button type="submit" :disabled="busy">{{ t('mail.connectButton') }}</button>
      </form>

      <p v-if="!account.synced_at && !account.problem" role="status">{{ t('mail.firstCopy') }}</p>

      <div class="panes" :class="{ reading: open || draft }">
        <nav class="folders" :aria-label="t('mail.folders')">
          <button v-for="f in folders" :key="f.id" type="button" class="secondary" :class="{ on: f.id === folderID && !searched }" @click="chooseFolder(f.id)">
            <bdi>{{ folderName(f) }}</bdi> <span v-if="f.unread" class="count">{{ f.unread }}</span>
          </button>
        </nav>
        <section class="list card" :aria-label="t('mail.messages')">
          <p v-if="!messages.length" class="pad dim">{{ searched ? t('mail.nothingFound') : t('mail.empty') }}</p>
          <button v-for="m in messages" :key="m.id" type="button" class="row" :class="{ unread: !m.seen, on: open?.id === m.id }" @click="read(m)">
            <span class="top"><bdi class="who">{{ inSent ? m.to : m.from_name || m.from_addr }}</bdi><span class="date">{{ formatDate(m.date) }}</span></span>
            <bdi class="subject">{{ m.flagged ? '★ ' : '' }}{{ m.answered ? '↩ ' : '' }}{{ m.has_files ? '📎 ' : '' }}{{ m.subject || t('mail.noSubject') }}</bdi>
            <bdi class="snippet">{{ m.snippet }}</bdi>
          </button>
          <button v-if="more" type="button" class="secondary older" @click="attempt(older)">{{ t('mail.older') }}</button>
        </section>
        <div class="reader">
          <Compose v-if="draft" ref="writing" :key="`${draft.draft_id}-${draft.reply_to}-${draft.forward_of}`" :start="draft" :accounts="accounts.filter((a) => !a.problem)" @done="sent" @cancel="draft = null" />
          <MessageView v-else-if="open" :message="open" :me="account.address" :folders="folders" :ai="aiReady" @compose="draft = $event" @changed="changed" @back="open = null" />
          <p v-else class="dim pad">{{ t('mail.choose') }}</p>
        </div>
      </div>
    </template>
  </div>
</template>

<style scoped>
.pad { padding: 1rem; }
.narrow { max-width: 28rem; display: flex; flex-direction: column; gap: 0.75rem; margin-bottom: 1rem; }
.narrow label { display: flex; flex-direction: column; gap: 0.25rem; }
.dim { color: var(--text-dim); }
.actions { display: flex; gap: 0.5rem; }
.bar { display: flex; flex-wrap: wrap; gap: 0.5rem; margin-bottom: 0.75rem; }
.search { display: flex; gap: 0.4rem; flex: 1 1 18rem; align-items: center; }
.search input[type='search'] { flex: 1; min-width: 0; }
.ask { display: flex; gap: 0.25rem; align-items: center; white-space: nowrap; font-size: 0.85rem; }
.panes { display: grid; grid-template-columns: 10rem minmax(15rem, 22rem) minmax(0, 1fr); gap: 0.75rem; align-items: start; }
.folders { display: flex; flex-direction: column; gap: 2px; }
.folders button { display: flex; justify-content: space-between; gap: 0.5rem; text-align: start; border-color: transparent; background: transparent; }
.folders button.on { background: var(--accent-soft); }
.count { font-weight: 700; }
.list { max-height: 75vh; overflow: auto; }
.row { display: flex; flex-direction: column; gap: 2px; width: 100%; text-align: start; background: transparent; color: var(--text); border-radius: 0; border-bottom: 1px solid var(--border); font-weight: 400; min-width: 0; }
.row:hover:not(:disabled), .row.on { background: var(--surface-hover); }
.row.unread .who, .row.unread .subject { font-weight: 700; }
.top { display: flex; justify-content: space-between; gap: 0.5rem; }
.who, .subject, .snippet { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.date, .snippet { color: var(--text-dim); font-size: 0.8rem; flex-shrink: 0; }
.older { margin: 0.5rem; }
@media (max-width: 900px) {
  .panes { grid-template-columns: minmax(0, 1fr); }
  .folders { flex-direction: row; overflow-x: auto; }
  .reader { display: none; }
  .panes.reading .reader { display: block; }
  .panes.reading .list, .panes.reading .folders { display: none; }
  .list { max-height: none; }
}
</style>

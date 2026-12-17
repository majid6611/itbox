<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { api } from '../../api/client'
import { usePortalStore } from '../../stores/portal'
import { usePortalModulesStore } from '../../stores/portalModules'
import { useChatStore } from '../../stores/chat'
import { useRouter } from 'vue-router'
import { useFilesStore, type FileItem } from '../../stores/files'
import type { CalendarEvent, CalendarEventsResponse, WikiRecent } from '../../api/types'
import { fileFolder, todayEvents, todayRange, unreadRows, wikiPathParts } from '../../utils/home'
import Icon from '../../components/Icon.vue'

const portal = usePortalStore()
const portalModules = usePortalModulesStore()
const chat = useChatStore()
const files = useFilesStore()
const router = useRouter()

// Each "what's new" section loads on its own, so one module being down
// never hides the others.
type Load<T> = { data: T | null; failed: boolean }
const events = ref<Load<CalendarEvent[]>>({ data: null, failed: false })
const wiki = ref<Load<WikiRecent[]>>({ data: null, failed: false })
const recentFiles = ref<Load<FileItem[]>>({ data: null, failed: false })
const unreadFailed = ref(false)

async function loadInto<T>(target: { value: Load<T> }, get: () => Promise<T>) {
  target.value = { data: target.value.data, failed: false }
  try {
    target.value = { data: await get(), failed: false }
  } catch {
    target.value = { data: target.value.data, failed: true }
  }
}
const loadEvents = () =>
  loadInto(events, async () => {
    const { start, end } = todayRange(new Date())
    const res = await api.get<CalendarEventsResponse>(
      `/portal/calendar/events?start=${encodeURIComponent(start)}&end=${encodeURIComponent(end)}`,
    )
    return todayEvents(res.events ?? [])
  })
const loadWiki = () => loadInto(wiki, async () => ((await api.get<{ pages: WikiRecent[] }>('/portal/wiki/recent')).pages ?? []).slice(0, 5))
const loadFiles = () => loadInto(recentFiles, async () => (await api.get<{ files: FileItem[] }>('/portal/files/recent')).files ?? [])
async function loadUnread() {
  unreadFailed.value = false
  try {
    await Promise.all([chat.fetchUnread(), chat.fetchCustomGroups()])
  } catch {
    unreadFailed.value = true
  }
}

// Wait until we know which modules exist, then load only those sections.
let started = false
watch(
  () => portalModules.checked,
  (checked) => {
    if (!checked || started) return
    started = true
    if (portalModules.modules.chat) loadUnread()
    if (portalModules.calendarAvailable) loadEvents()
    if (portalModules.modules.wiki) loadWiki()
    if (portalModules.fileshareHostname) loadFiles()
  },
  { immediate: true },
)

const unread = computed(() => unreadRows(chat.visibleUnread, chat.customGroups))
const timeFmt = new Intl.DateTimeFormat(undefined, { hour: 'numeric', minute: '2-digit' })
const dateFmt = new Intl.DateTimeFormat(undefined, { month: 'short', day: 'numeric' })
const eventTime = (e: CalendarEvent) => (e.all_day ? 'All day' : timeFmt.format(new Date(e.start)))
const when = (iso: string) => dateFmt.format(new Date(iso))
const fileName = (p: string) => p.slice(p.lastIndexOf('/') + 1)
function openFile(f: FileItem) {
  files.path = fileFolder(f.name)
  router.push({ name: 'portal-files' })
}
const showNeeds = computed(() => portalModules.modules.chat || portalModules.calendarAvailable)
const showNew = computed(() => portalModules.modules.wiki || !!portalModules.fileshareHostname)

// One card per thing this company has switched on — nothing else. A new
// employee sees exactly what they can use, instead of landing on a page
// for a feature that isn't there.
// VPN is offered only to people the admin has turned it on for.
const vpn = ref<{ available: boolean; key_expires_at?: string; key_expired: boolean } | null>(null)
const vpnFailed = ref(false)
async function loadVpn() {
  vpnFailed.value = false
  try {
    vpn.value = await api.get('/portal/vpn')
  } catch {
    vpnFailed.value = true
  }
}
onMounted(loadVpn)
const vpnKeyUntil = computed(() => (vpn.value?.key_expires_at ? new Date(vpn.value.key_expires_at).toLocaleString() : ''))

const cards = computed(() => {
  const list: { to: object; icon: string; title: string; text: string; badge?: string }[] = []
  if (portalModules.modules.wiki) {
    list.push({ to: { name: 'portal-wiki', params: { pathMatch: [] } }, icon: 'wiki', title: 'Wiki', text: 'Company guides and how-tos.' })
  }
  if (portalModules.modules.chat) {
    list.push({
      to: { name: 'portal-chat' },
      icon: 'chat',
      title: 'Chat',
      text: 'Message colleagues, groups and share files.',
      badge: chat.totalUnread ? `${chat.totalUnread} unread` : undefined,
    })
  }
  if (portalModules.calendarAvailable) {
    list.push({ to: { name: 'portal-calendar' }, icon: 'calendar', title: 'Calendar', text: 'The company calendar and your own.' })
  }
  if (portalModules.fileshareHostname) {
    list.push({ to: { name: 'portal-files' }, icon: 'folder', title: 'Files', text: 'Shared and personal folders.' })
  }
  if (portalModules.modules.voip) {
    list.push({ to: { name: 'portal-phone' }, icon: 'phone', title: 'Phone', text: 'Your extension, voicemail and the directory.' })
  }
  return list
})
</script>

<template>
  <div>
    <h1>Welcome, {{ portal.username }}</h1>
    <p class="subtitle">Everything your company has set up for you.</p>

    <div v-if="portalModules.failed && !portalModules.checked" role="alert">
      Couldn’t load your services.
      <button type="button" @click="portalModules.fetchAll()">Retry now</button>
    </div>
    <p v-else-if="!portalModules.checked" class="hint">Loading…</p>
    <template v-else>
      <section v-if="showNeeds" class="sec">
        <h2>Needs you</h2>
        <div class="panels">
          <div v-if="portalModules.modules.chat" class="card panel">
            <h3>Unread chats</h3>
            <p v-if="unreadFailed" class="hint">Couldn’t load. <button type="button" @click="loadUnread">Retry</button></p>
            <ul v-else-if="unread.length" class="rows">
              <li v-for="u in unread.slice(0, 5)" :key="u.key">
                <router-link :to="{ name: 'portal-chat', query: { kind: u.kind, name: String(u.name) } }">
                  <span>{{ u.label }}</span><span class="badge">{{ u.count }}</span>
                </router-link>
              </li>
            </ul>
            <p v-else class="hint">No unread messages.</p>
          </div>
          <div v-if="portalModules.calendarAvailable" class="card panel">
            <h3>Today</h3>
            <p v-if="events.failed" class="hint">Couldn’t load. <button type="button" @click="loadEvents">Retry</button></p>
            <p v-else-if="!events.data" class="hint">Loading…</p>
            <ul v-else-if="events.data.length" class="rows">
              <li v-for="e in events.data.slice(0, 5)" :key="e.uid + e.start">
                <router-link :to="{ name: 'portal-calendar', query: { view: 'day' } }"><span>{{ e.title }}</span><span class="when">{{ eventTime(e) }}</span></router-link>
              </li>
            </ul>
            <p v-else class="hint">Nothing on the calendar today.</p>
          </div>
        </div>
      </section>

      <section v-if="showNew" class="sec">
        <h2>What’s new</h2>
        <div class="panels">
          <div v-if="portalModules.modules.wiki" class="card panel">
            <h3>Latest wiki pages</h3>
            <p v-if="wiki.failed" class="hint">Couldn’t load. <button type="button" @click="loadWiki">Retry</button></p>
            <p v-else-if="!wiki.data" class="hint">Loading…</p>
            <ul v-else-if="wiki.data.length" class="rows">
              <li v-for="w in wiki.data" :key="w.id">
                <router-link :to="{ name: 'portal-wiki', params: { pathMatch: wikiPathParts(w.path) } }">
                  <span>{{ w.title }}<small> · {{ w.author }}</small></span><span class="when">{{ when(w.updated_at) }}</span>
                </router-link>
              </li>
            </ul>
            <p v-else class="hint">No pages yet.</p>
          </div>
          <div v-if="portalModules.fileshareHostname" class="card panel">
            <h3>Recently changed files</h3>
            <p v-if="recentFiles.failed" class="hint">Couldn’t load. <button type="button" @click="loadFiles">Retry</button></p>
            <p v-else-if="!recentFiles.data" class="hint">Loading…</p>
            <ul v-else-if="recentFiles.data.length" class="rows">
              <li v-for="f in recentFiles.data" :key="f.name">
                <a href="#" @click.prevent="openFile(f)"><span>{{ fileName(f.name) }}</span><span class="when">{{ f.modified ? when(f.modified) : '' }}</span></a>
              </li>
            </ul>
            <p v-else class="hint">No files yet.</p>
          </div>
        </div>
      </section>
    </template>

    <h2 v-if="cards.length" class="sec-title">Shortcuts</h2>
    <div v-if="cards.length" class="cards">
      <router-link v-for="c in cards" :key="c.title" :to="c.to" class="card tile">
        <Icon :name="c.icon" :size="22" />
        <div>
          <strong>{{ c.title }}</strong>
          <span v-if="c.badge" class="badge">{{ c.badge }}</span>
          <p>{{ c.text }}</p>
        </div>
      </router-link>
    </div>
    <p v-if="!cards.length && portalModules.checked && vpn && !vpn.available" class="notice">Nothing has been switched on for employees yet — ask your admin.</p>

    <div v-if="vpnFailed" role="alert">
      Couldn’t check VPN access.
      <button @click="loadVpn">Retry VPN check</button>
    </div>
    <p v-else-if="!vpn" role="status">Checking VPN access…</p>
    <div v-if="vpn?.available" class="card vpn">
      <h2>Work from home (VPN)</h2>
      <p v-if="vpn.key_expired" class="hint">Your setup key has expired. Ask your admin for a new one.</p>
      <template v-else>
        <p class="hint">
          Download your setup file and follow the steps in it to connect from outside the office. Your admin approves
          each new device once it has joined.
          <span v-if="vpnKeyUntil">The key in the file works until {{ vpnKeyUntil }}.</span>
        </p>
        <a class="button" href="/api/portal/vpn/setup-file">Download setup file</a>
      </template>
    </div>

    <p class="hint account-hint">
      Need to change your password? Open <router-link :to="{ name: 'portal-account' }">your account</router-link>.
    </p>
  </div>
</template>

<style scoped>
.sec { max-width: 52rem; margin-bottom: 1.5rem; }
.sec h2, .sec-title { font-size: 1.05rem; margin: 0 0 .6rem; }
.sec-title { max-width: 52rem; margin-top: 1.5rem; }
.panels { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 20rem), 1fr)); gap: 1rem; }
.panel { padding: 1rem 1.25rem; }
.panel h3 { margin: 0 0 .5rem; font-size: .95rem; color: var(--text-dim); font-weight: 600; }
.rows { list-style: none; margin: 0; padding: 0; }
.rows a { display: flex; justify-content: space-between; gap: .75rem; padding: .4rem 0; color: inherit; text-decoration: none; border-top: 1px solid var(--border, transparent); }
.rows li:first-child a { border-top: 0; }
.rows a:hover { color: var(--accent); }
.rows small, .when { color: var(--text-dim); font-size: .8rem; white-space: nowrap; }
.panel .hint { margin: 0; }
h1 {
  margin-bottom: 0.35rem;
}
.subtitle {
  color: var(--text-dim);
  margin-bottom: 1.5rem;
}
.cards {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(15rem, 1fr));
  gap: 1rem;
  max-width: 52rem;
}
.tile {
  display: flex;
  gap: 0.9rem;
  align-items: flex-start;
  padding: 1.1rem 1.25rem;
  text-decoration: none;
  color: inherit;
}
.tile:hover {
  border-color: var(--accent);
}
.tile p {
  margin: 0.25rem 0 0;
  font-size: 0.85rem;
  color: var(--text-dim);
}
.badge {
  margin-left: 0.5rem;
  padding: 0.1rem 0.5rem;
  border-radius: 999px;
  background: var(--accent);
  color: #fff;
  font-size: 0.75rem;
}
.vpn {
  max-width: 52rem;
  margin-top: 1.25rem;
  padding: 1.1rem 1.25rem;
}
.vpn h2 {
  margin: 0 0 0.4rem;
  font-size: 1.05rem;
}
.notice {
  color: var(--text-dim);
}
.account-hint {
  margin-top: 2rem;
}
h1 { overflow-wrap: anywhere; }
.cards { grid-template-columns: repeat(auto-fit, minmax(min(100%, 16rem), 1fr)); }
.tile {
  min-height: 6.75rem;
  align-items: center;
  transition: background-color .15s ease, border-color .15s ease;
}
.tile .icon {
  box-sizing: content-box;
  padding: .7rem;
  color: var(--accent);
  background: var(--accent-soft);
  border-radius: 10px;
}
.tile:hover { background: var(--surface-hover); }
.badge { display: inline-block; color: var(--accent-contrast); }
</style>

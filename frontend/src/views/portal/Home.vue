<script setup lang="ts">
import { t, tn, formatDate, formatDateTime, formatTime } from '../../i18n'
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
const eventTime = (e: CalendarEvent) => (e.all_day ? t('home.allDay') : formatTime(e.start, { hour: 'numeric', minute: '2-digit' }))
const when = (iso: string) => formatDate(iso, { month: 'short', day: 'numeric' })
const fileName = (p: string) => p.slice(p.lastIndexOf('/') + 1)
function openFile(f: FileItem) {
  files.path = fileFolder(f.name)
  router.push({ name: 'portal-files' })
}
const showNeeds = computed(() => portalModules.modules.chat || portalModules.calendarAvailable)
const showNew = computed(() => portalModules.modules.wiki || !!portalModules.fileshareHostname)
const showTiles = computed(() => portalModules.checked && !showNeeds.value && !showNew.value && cards.value.length > 0)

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
const vpnKeyUntil = computed(() => (vpn.value?.key_expires_at ? formatDateTime(vpn.value.key_expires_at) : ''))

const cards = computed(() => {
  const list: { to: object; icon: string; title: string; text: string; badge?: string }[] = []
  if (portalModules.modules.wiki) {
    list.push({ to: { name: 'portal-wiki', params: { pathMatch: [] } }, icon: 'wiki', title: t('nav.wiki'), text: t('home.wikiText') })
  }
  if (portalModules.modules.chat) {
    list.push({
      to: { name: 'portal-chat' },
      icon: 'chat',
      title: t('nav.chat'),
      text: t('home.chatText'),
      badge: chat.totalUnread ? tn('home.unreadCount', chat.totalUnread) : undefined,
    })
  }
  if (portalModules.modules.email) {
    list.push({ to: { name: 'portal-mail' }, icon: 'mail', title: t('nav.mail'), text: t('home.mailText') })
  }
  if (portalModules.calendarAvailable) {
    list.push({ to: { name: 'portal-calendar' }, icon: 'calendar', title: t('nav.calendar'), text: t('home.calendarText') })
  }
  if (portalModules.fileshareHostname) {
    list.push({ to: { name: 'portal-files' }, icon: 'folder', title: t('nav.files'), text: t('home.filesText') })
  }
  if (portalModules.modules.tasks) {
    list.push({ to: { name: 'portal-tasks' }, icon: 'tasks', title: t('nav.tasks'), text: t('home.tasksText') })
  }
  if (portalModules.modules['meeting-transcripts']) {
    list.push({ to: { name: 'portal-transcripts' }, icon: 'logs', title: t('nav.transcripts'), text: t('home.transcriptsText') })
  }
  if (portalModules.modules['ai-assistant']) {
    list.push({ to: { name: 'portal-assistant' }, icon: 'assistant', title: t('nav.assistant'), text: t('home.assistantText') })
  }
  if (portalModules.modules.voip) {
    list.push({ to: { name: 'portal-phone' }, icon: 'phone', title: t('nav.phone'), text: t('home.phoneText') })
  }
  return list
})
</script>

<template>
  <div>
    <header class="page-head">
      <div>
        <h1>{{ t('home.welcome', { name: portal.username ?? '' }) }}</h1>
        <p>{{ t('home.subtitle') }}</p>
      </div>
    </header>

    <div v-if="portalModules.failed && !portalModules.checked" role="alert">
      {{ t('home.servicesFailed') }}
      <button type="button" @click="portalModules.fetchAll()">{{ t('common.retryNow') }}</button>
    </div>
    <p v-else-if="!portalModules.checked" class="hint">{{ t('common.loading') }}</p>
    <div v-else class="columns">
      <section v-if="showNeeds" class="sec">
        <h2>{{ t('home.needsYou') }}</h2>
        <div class="panels">
          <div v-if="portalModules.modules.chat" class="card panel">
            <h3>{{ t('home.unreadChats') }}</h3>
            <p v-if="unreadFailed" class="hint">{{ t('common.couldntLoad') }} <button type="button" @click="loadUnread">{{ t('common.retry') }}</button></p>
            <ul v-else-if="unread.length" class="rows">
              <li v-for="u in unread.slice(0, 5)" :key="u.key">
                <router-link :to="{ name: 'portal-chat', query: { kind: u.kind, name: String(u.name) } }">
                  <span>{{ u.label }}</span><span class="badge">{{ u.count }}</span>
                </router-link>
              </li>
            </ul>
            <p v-else class="hint">{{ t('home.noUnread') }}</p>
          </div>
          <div v-if="portalModules.calendarAvailable" class="card panel">
            <h3>{{ t('home.today') }}</h3>
            <p v-if="events.failed" class="hint">{{ t('common.couldntLoad') }} <button type="button" @click="loadEvents">{{ t('common.retry') }}</button></p>
            <p v-else-if="!events.data" class="hint">{{ t('common.loading') }}</p>
            <ul v-else-if="events.data.length" class="rows">
              <li v-for="e in events.data.slice(0, 5)" :key="e.uid + e.start">
                <router-link :to="{ name: 'portal-calendar', query: { view: 'day' } }"><span dir="auto">{{ e.title }}</span><span class="when">{{ eventTime(e) }}</span></router-link>
              </li>
            </ul>
            <p v-else class="hint">{{ t('home.nothingToday') }}</p>
          </div>
        </div>
      </section>

      <section v-if="showNew" class="sec">
        <h2>{{ t('home.whatsNew') }}</h2>
        <div class="panels">
          <div v-if="portalModules.modules.wiki" class="card panel">
            <h3>{{ t('home.latestWiki') }}</h3>
            <p v-if="wiki.failed" class="hint">{{ t('common.couldntLoad') }} <button type="button" @click="loadWiki">{{ t('common.retry') }}</button></p>
            <p v-else-if="!wiki.data" class="hint">{{ t('common.loading') }}</p>
            <ul v-else-if="wiki.data.length" class="rows">
              <li v-for="w in wiki.data" :key="w.id">
                <router-link :to="{ name: 'portal-wiki', params: { pathMatch: wikiPathParts(w.path) } }">
                  <span dir="auto">{{ w.title }}<small> · {{ w.author }}</small></span><span class="when">{{ when(w.updated_at) }}</span>
                </router-link>
              </li>
            </ul>
            <p v-else class="hint">{{ t('home.noPages') }}</p>
          </div>
          <div v-if="portalModules.fileshareHostname" class="card panel">
            <h3>{{ t('home.recentFiles') }}</h3>
            <p v-if="recentFiles.failed" class="hint">{{ t('common.couldntLoad') }} <button type="button" @click="loadFiles">{{ t('common.retry') }}</button></p>
            <p v-else-if="!recentFiles.data" class="hint">{{ t('common.loading') }}</p>
            <ul v-else-if="recentFiles.data.length" class="rows">
              <li v-for="f in recentFiles.data" :key="f.name">
                <a href="#" @click.prevent="openFile(f)"><span dir="auto">{{ fileName(f.name) }}</span><span class="when">{{ f.modified ? when(f.modified) : '' }}</span></a>
              </li>
            </ul>
            <p v-else class="hint">{{ t('home.noFiles') }}</p>
          </div>
        </div>
      </section>
    </div>

    <!-- The side menu already lists everything; tiles only fill a Home page
         that would otherwise be empty. -->
    <h2 v-if="showTiles" class="sec-title">{{ t('home.shortcuts') }}</h2>
    <div v-if="showTiles" class="cards">
      <router-link v-for="c in cards" :key="c.title" :to="c.to" class="card tile">
        <Icon :name="c.icon" :size="22" />
        <div>
          <strong>{{ c.title }}</strong>
          <span v-if="c.badge" class="badge">{{ c.badge }}</span>
          <p>{{ c.text }}</p>
        </div>
      </router-link>
    </div>
    <p v-if="!cards.length && portalModules.checked && vpn && !vpn.available" class="notice">{{ t('home.nothingOn') }}</p>

    <div v-if="vpnFailed" role="alert">
      {{ t('home.vpnFailed') }}
      <button @click="loadVpn">{{ t('home.vpnRetry') }}</button>
    </div>
    <p v-else-if="!vpn" role="status">{{ t('home.vpnChecking') }}</p>
    <div v-if="vpn?.available" class="card vpn">
      <h2>{{ t('home.vpnTitle') }}</h2>
      <p v-if="vpn.key_expired" class="hint">{{ t('home.vpnExpired') }}</p>
      <template v-else>
        <p class="hint">
          {{ t('home.vpnSteps') }}
          <span v-if="vpnKeyUntil">{{ t('home.vpnKeyUntil', { date: vpnKeyUntil }) }}</span>
        </p>
        <a class="button" href="/api/portal/vpn/setup-file">{{ t('home.vpnDownload') }}</a>
      </template>
    </div>

    <p class="hint account-hint">
      {{ t('home.needPassword') }} <router-link :to="{ name: 'portal-account' }">{{ t('home.yourAccountLink') }}</router-link>.
    </p>
  </div>
</template>

<style scoped>
.columns { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 24rem), 1fr)); gap: 1.5rem; align-items: start; }
.sec h2, .sec-title { font-size: 1.05rem; margin: 0 0 .6rem; }
.sec-title { margin-top: 1.5rem; }
.panels { display: grid; gap: 1rem; }
.panel { padding: 1rem 1.25rem; }
.panel h3 { margin: 0 0 .5rem; font-size: .95rem; color: var(--text-dim); font-weight: 600; }
.rows { list-style: none; margin: 0; padding: 0; }
.rows a { display: flex; justify-content: space-between; gap: .75rem; padding: .4rem 0; color: inherit; text-decoration: none; border-top: 1px solid var(--border, transparent); }
.rows li:first-child a { border-top: 0; }
.rows a:hover { color: var(--accent); }
.rows small, .when { color: var(--text-dim); font-size: .8rem; white-space: nowrap; }
.panel .hint { margin: 0; }
.cards {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(15rem, 1fr));
  gap: 1rem;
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
  margin-inline-start: 0.5rem;
  padding: 0.1rem 0.5rem;
  border-radius: 999px;
  background: var(--accent);
  color: #fff;
  font-size: 0.75rem;
}
.vpn {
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

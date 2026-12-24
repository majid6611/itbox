<script setup lang="ts">
import { t } from './i18n'
import { computed, ref, watch } from 'vue'
import { useAuthStore } from './stores/auth'
import { usePortalStore } from './stores/portal'
import { usePortalModulesStore } from './stores/portalModules'
import { useChatStore } from './stores/chat'
import { useThemeStore } from './stores/theme'
import { useRoute, useRouter } from 'vue-router'
import { signedOut } from './session'
import { sessionRetry } from './router'
import Icon from './components/Icon.vue'

const auth = useAuthStore()
const portal = usePortalStore()
const portalModules = usePortalModulesStore()
const chat = useChatStore()
const themeStore = useThemeStore()
const route = useRoute()
const router = useRouter()

const menuOpen = ref(false)
const PAGE_TITLES: Record<string, string> = { dashboard: 'nav.overview', modules: 'nav.moduleStore', users: 'nav.users', logs: 'nav.activityLogs', settings: 'nav.settings', about: 'nav.about', vpn: 'nav.vpn', backup: 'nav.backup', voip: 'nav.phoneSystem', 'compute-mesh': 'nav.computeMesh', 'wiki-permissions': 'nav.wikiPermissions', 'calendar-settings': 'nav.calendar', assets: 'nav.equipment', devices: 'nav.devices', 'file-share': 'nav.fileSharing' }
const pageTitle = computed(() => t(PAGE_TITLES[String(route.name)] ?? 'nav.workspace'))
watch(() => route.path, () => { menuOpen.value = false })

const inPortal = computed(() => route.path.startsWith('/portal'))

// Only fetch once we know there's an employee session to fetch as — the
// portal auth guard runs before this component even mounts, so by the
// time portal.username is set, /api/portal/modules is callable.
watch(
  () => portal.username,
  (username) => {
    if (username && !portalModules.checked) portalModules.fetchAll()
  },
  { immediate: true },
)

// The chat WebSocket lives here, not in Chat.vue, so the nav badge and
// browser notifications keep working while an employee is on any other
// portal page — the whole point of a nav-level "signal" is noticing a
// message without having the chat page open in the first place.
watch(
  () => [portal.username, portalModules.modules.chat] as const,
  ([username, chatEnabled]) => {
    if (username && chatEnabled && !chat.wsConnected) {
      chat.connectWS(username)
    } else if ((!username || !chatEnabled) && chat.ws) {
      chat.disconnectWS()
    }
  },
)

// Unread chat count in the browser tab's title, e.g. "(3) IT Platform" — the
// one place you can see it while working in another tab.
watch(
  [() => chat.totalUnread, () => themeStore.name],
  ([n, name]) => {
    document.title = n > 0 ? `(${n > 99 ? '99+' : n}) ${name}` : name
  },
  { immediate: true },
)

const signingOut = ref(false)
const logoutFailed = ref(false)
async function handleLogout() {
  if (signingOut.value) return
  const employee = inPortal.value
  signingOut.value = true
  logoutFailed.value = false
  try {
    if (employee) await portal.logout()
    else await auth.logout()
    // Discard cached messages and other account data before the next login.
    signedOut(employee)
  } catch {
    signingOut.value = false
    logoutFailed.value = true
  }
}
</script>

<template>
  <div class="app-shell" :class="{ 'admin-layout': !inPortal && auth.email }">
    <a class="skip-link" href="#main-content">{{ t('nav.skip') }}</a>
    <header v-if="inPortal && portal.username" class="topbar">
      <router-link :to="{ name: 'portal-home' }" class="brand brand-link" :title="t('nav.home')">
        <Icon name="mark" :size="20" />
        <span>{{ themeStore.name }}</span>
      </router-link>
      <nav>
        <router-link v-if="portalModules.modules.wiki" :to="{ name: 'portal-wiki', params: { pathMatch: [] } }">
          <Icon name="wiki" :size="16" /> {{ t('nav.wiki') }}
        </router-link>
        <router-link v-if="portalModules.modules.chat" :to="{ name: 'portal-chat' }" class="nav-link-with-badge">
          <Icon name="chat" :size="16" /> {{ t('nav.chat') }}
          <span v-if="chat.hasUnread" class="nav-badge" :aria-label="t('nav.unread')"></span>
        </router-link>
        <router-link v-if="portalModules.calendarAvailable" :to="{ name: 'portal-calendar' }">
          <Icon name="calendar" :size="16" /> {{ t('nav.calendar') }}
        </router-link>
        <router-link v-if="portalModules.contactsAvailable" :to="{ name: 'portal-contacts' }">
          <Icon name="contacts" :size="16" /> {{ t('nav.contacts') }}
        </router-link>
        <router-link v-if="portalModules.fileshareHostname" :to="{ name: 'portal-files' }">
          <Icon name="folder" :size="16" /> {{ t('nav.files') }}
        </router-link>
        <router-link v-if="portalModules.modules.voip" :to="{ name: 'portal-phone' }">
          <Icon name="phone" :size="16" /> {{ t('nav.phone') }}
        </router-link>
      </nav>
      <div class="account">
        <router-link :to="{ name: 'portal-account' }" class="account-link" :title="t('nav.account')">{{ portal.username }}</router-link>
        <button class="secondary" :disabled="signingOut" @click="handleLogout"><Icon name="logout" :size="15" /> {{ t('nav.logOut') }}</button>
      </div>
    </header>
    <header v-else-if="!inPortal && auth.email" class="topbar admin" :class="{ expanded: menuOpen }">
      <div class="brand">
        <Icon name="mark" :size="20" />
        <span>{{ themeStore.name }}<small>{{ t('nav.adminWorkspace') }}</small></span>
      </div>
      <button class="menu-toggle secondary" :aria-expanded="menuOpen" aria-controls="admin-navigation" @click="menuOpen = !menuOpen">{{ menuOpen ? t('nav.closeMenu') : t('nav.menu') }}</button>
      <nav id="admin-navigation" :aria-label="t('nav.administration')">
        <span class="nav-label">{{ t('nav.workspaceLabel') }}</span>
        <router-link to="/"><Icon name="dashboard" :size="16" /> {{ t('nav.dashboard') }}</router-link>
        <router-link to="/users"><Icon name="people" :size="16" /> {{ t('nav.users') }}</router-link>
        <router-link to="/modules"><Icon name="modules" :size="16" /> {{ t('nav.moduleStore') }}</router-link>
        <router-link to="/logs"><Icon name="logs" :size="16" /> {{ t('nav.logs') }}</router-link>
        <router-link to="/settings"><Icon name="settings" :size="16" /> {{ t('nav.settings') }}</router-link>
        <router-link to="/about"><Icon name="info" :size="16" /> {{ t('nav.about') }}</router-link>
      </nav>
      <div class="account">
        <span>{{ auth.email }}</span>
        <button class="secondary" :disabled="signingOut" @click="handleLogout"><Icon name="logout" :size="15" /> {{ t('nav.logOut') }}</button>
      </div>
    </header>
    <main id="main-content" :class="{ admin: !inPortal && auth.email }">
      <div v-if="!inPortal && auth.email" class="workspace-bar"><span>{{ t('nav.workspace') }} <span class="breadcrumb-divider">/</span> <strong>{{ pageTitle }}</strong></span><span class="workspace-role">{{ t('nav.administrator') }}</span></div>
      <p v-if="logoutFailed" role="alert" class="error">{{ t('nav.logoutFailed') }}</p>
      <div v-if="sessionRetry" role="alert">
        {{ t('nav.sessionFailed') }}
        <button type="button" @click="router.replace(sessionRetry)">{{ t('common.retry') }}</button>
      </div>
      <p v-else-if="!route.matched.length && !route.name && route.path === '/'" role="status">{{ t('nav.checkingSession') }}</p>
      <p v-else-if="!route.matched.length">{{ t('nav.notFound') }} <router-link :to="inPortal ? '/portal' : '/'">{{ t('nav.goHome') }}</router-link></p>
      <router-view v-else />
    </main>
  </div>
</template>

<style scoped>
.topbar {
  display: flex;
  align-items: center;
  gap: 2.5rem;
  padding: 0.75rem 1.75rem;
  font-family: var(--font-ui);
  font-size: 0.9rem;
}
.topbar:not(.admin) {
  background: var(--surface);
  border-bottom: 1px solid var(--border);
}
.brand {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  font-weight: 700;
  font-size: 0.95rem;
  color: var(--text);
}
.topbar.admin .brand {
  color: var(--admin-nav-text);
}
.brand .icon {
  color: var(--accent);
}
.topbar nav {
  display: flex;
  align-items: center;
  gap: 0.35rem;
  flex: 1;
}
.topbar nav a {
  display: inline-flex;
  align-items: center;
  gap: 0.4rem;
}
.topbar:not(.admin) nav a {
  color: var(--text-dim);
  font-weight: 500;
  padding: 0.4rem 0.7rem;
  border-radius: 7px;
}
.topbar:not(.admin) nav a:hover {
  background: var(--surface-hover);
}
.topbar:not(.admin) nav a.router-link-active {
  color: var(--accent);
  background: var(--accent-soft);
}
.nav-link-with-badge {
  position: relative;
}
.nav-badge {
  position: absolute;
  top: -3px;
  inset-inline-end: -8px;
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: var(--danger-text);
  border: 2px solid var(--surface);
}

/* The admin portal's own chrome, not the app's light/dark theme — a
 * deliberately darker header so "you're in the control panel" is legible
 * at a glance, distinct from the calmer employee portal above. */
.topbar.admin {
  background: var(--admin-nav-bg);
  border-bottom: 1px solid var(--admin-nav-border);
  color: var(--admin-nav-text);
}
.topbar.admin nav a {
  color: var(--admin-nav-text-dim);
  font-weight: 500;
  padding: 0.35rem 0.7rem;
  border-radius: 7px;
}
.topbar.admin nav a:hover {
  color: var(--admin-nav-text);
}
.topbar.admin nav a.router-link-active {
  background: var(--admin-nav-active-bg);
  color: var(--admin-nav-text);
}
.topbar.admin .brand-link {
  color: inherit;
  text-decoration: none;
}
.account-link {
  color: inherit;
  text-decoration: none;
}
.account-link:hover {
  text-decoration: underline;
}
.account {
  color: var(--admin-nav-text-dim);
  font-size: 0.85rem;
}
.topbar.admin .account .secondary {
  background: transparent;
  color: var(--admin-nav-text-dim);
  border-color: var(--admin-nav-active-bg);
}
.topbar.admin .account .secondary:hover {
  background: var(--admin-nav-active-bg);
  color: var(--admin-nav-text);
}

.account {
  display: flex;
  align-items: center;
  gap: 0.75rem;
}
.account button {
  display: inline-flex;
  align-items: center;
  gap: 0.4rem;
  font-size: 0.82rem;
  padding: 0.4rem 0.75rem;
}
main {
  padding: 2rem 1.75rem;
  max-width: 72rem;
  margin: 0 auto;
}

/* Phones: the bar becomes two rows (brand + account, then the nav, which
 * scrolls sideways if it must) instead of one row wider than the screen. */
@media (max-width: 700px) {
  .topbar {
    flex-wrap: wrap;
    gap: 0.5rem 0.75rem;
    padding: 0.6rem 0.9rem;
  }
  .topbar .account {
    margin-inline-start: auto;
    gap: 0.5rem;
  }
  .topbar nav {
    order: 3;
    flex-basis: 100%;
    overflow-x: auto;
    white-space: nowrap;
  }
  main {
    padding: 1rem 0.9rem;
  }
}
</style>

<style scoped>
.skip-link { position: fixed; top: -100px; inset-inline-start: 1rem; z-index: 100; padding: .7rem 1rem; background: var(--surface); border: 2px solid var(--accent); border-radius: 8px; }
.skip-link:focus { top: 1rem; }
.admin-layout { padding-inline-start: 236px; }
.topbar.admin { position: fixed; inset-block: 0; inset-inline: 0 auto; width: 236px; flex-direction: column; align-items: stretch; padding: 2rem 1rem 1rem; gap: 2.5rem; z-index: 30; border-inline-end: 1px solid var(--admin-nav-border); }
.topbar.admin .brand { padding: 0 .75rem; gap: .75rem; }
.brand small { display: block; margin-top: .3rem; font-size: .58rem; letter-spacing: .14em; color: var(--admin-nav-text-dim); font-weight: 500; }
.topbar.admin nav { flex-direction: column; align-items: stretch; gap: .4rem; }
.nav-label { font-size: .62rem; letter-spacing: .14em; color: var(--admin-nav-text-dim); padding: 0 .85rem .65rem; }
.topbar.admin nav a { padding: .75rem .85rem; gap: .75rem; border-radius: 9px; }
.topbar.admin nav a.router-link-active { box-shadow: inset 3px 0 var(--accent); }
.topbar.admin .account { border-top: 1px solid var(--admin-nav-border); padding: 1rem .5rem 0; flex-direction: column; align-items: stretch; gap: .8rem; }
.topbar.admin .account > span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: .75rem; }
.topbar.admin .account button { justify-content: center; }
main.admin { max-width: 1440px; padding: 0 2.5rem 3rem; }
.workspace-bar { height: 76px; display: flex; align-items: center; justify-content: space-between; border-bottom: 1px solid var(--border); margin-bottom: 2rem; font-size: .8rem; color: var(--text-dim); }
.workspace-bar strong { color: var(--text); font-weight: 600; }
.breadcrumb-divider { margin: 0 .8rem; color: var(--text-faint); }
.workspace-role { border: 1px solid var(--border); border-radius: 6px; padding: .25rem .6rem; background: var(--surface); font-size: .72rem; }
.menu-toggle { display: none; }
@media (max-width: 1000px) { main.admin { padding: 0 1.5rem 2rem; } .admin-layout { padding-inline-start: 208px; } .topbar.admin { width: 208px; } }
@media (max-width: 700px) {
 .admin-layout { padding-inline-start: 0; }
 .topbar.admin { position: sticky; top: 0; width: 100%; flex-direction: row; align-items: center; padding: .9rem; gap: .7rem; }
 .topbar.admin .brand { padding: 0; } .brand small { display: none; }
 .menu-toggle { display: block; margin-inline-start: auto; }
 .topbar.admin nav, .topbar.admin .account { display: none; }
 .topbar.admin.expanded nav { display: flex; flex-basis: 100%; white-space: normal; }
 .topbar.admin.expanded .account { display: flex; flex-basis: 100%; margin: 0; }
 main.admin { padding: 0 1rem 2rem; } .workspace-bar { height: 58px; margin-bottom: 1.5rem; } .workspace-role { display: none; }
}
.topbar.admin {
  background: linear-gradient(155deg, var(--admin-nav-active-bg), var(--admin-nav-bg) 37%);
  overflow-y: auto;
  scrollbar-width: thin;
}
.topbar.admin .brand .icon {
  box-sizing: content-box;
  padding: .5rem;
  color: var(--admin-nav-text);
  background: var(--accent);
  border-radius: 9px;
}
.topbar.admin nav a {
  min-height: 44px;
  transition: background-color .15s ease, color .15s ease;
}
.topbar.admin nav a.router-link-active .icon { color: var(--admin-nav-text); }
.topbar.admin :focus-visible { outline-color: var(--admin-nav-text); }
.topbar.admin .account { margin-top: auto; }
.topbar:not(.admin) {
  padding-inline: max(1rem, calc((100% - 72rem) / 2 + 1.75rem));
}
.topbar:not(.admin) .account { color: var(--text-dim); }
.topbar:not(.admin) .account-link { overflow-wrap: anywhere; }
.workspace-bar { height: 64px; }
@media (max-width: 900px) {
  .topbar:not(.admin) { flex-wrap: wrap; gap: .65rem 1rem; }
  .topbar:not(.admin) nav { order: 3; flex-basis: 100%; overflow-x: auto; }
  .topbar:not(.admin) .account { margin-inline-start: auto; }
}
@media (max-width: 700px) {
  .topbar.admin.expanded { max-height: 100dvh; }
  .topbar.admin.expanded nav { overflow: visible; }
  .workspace-bar { height: 50px; margin-bottom: 1rem; }
}
</style>

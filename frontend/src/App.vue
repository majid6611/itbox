<script setup lang="ts">
import { showDark } from './darkMode'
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
watch(() => route.path, () => { menuOpen.value = false })

const inPortal = computed(() => route.path.startsWith('/portal'))

// Whoever is signed in here decides light or dark.
const signedIn = () => (inPortal.value ? (portal.username ? portal : null) : auth.email ? auth : null)
const dark = computed(() => signedIn()?.dark ?? false)
watch(
  () => signedIn()?.dark,
  (value) => value !== undefined && showDark(value),
  { immediate: true },
)
async function toggleDark() {
  const who = signedIn()
  if (!who) return
  try {
    await who.setDark(!who.dark)
  } catch {
    // It stays as chosen on this screen; the next sign-in shows what was saved.
  }
}
// A page whose module this person's groups don't have. The server refuses it
// too; this is so they see why.
const noAccess = computed(() => typeof route.meta.module === 'string' && portalModules.denied.includes(route.meta.module))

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
  <div class="app-shell" :class="{ 'side-layout': inPortal ? portal.username : auth.email }">
    <a class="skip-link" href="#main-content">{{ t('nav.skip') }}</a>
    <header v-if="inPortal && portal.username" class="topbar side portal">
      <router-link :to="{ name: 'portal-home' }" class="brand brand-link">
        <Icon name="mark" :size="20" />
        <span>{{ themeStore.name }}</span>
      </router-link>
      <nav>
        <router-link :to="{ name: 'portal-home' }" exact-active-class="here" active-class="">
          <Icon name="dashboard" :size="16" /> {{ t('nav.home') }}
        </router-link>
        <router-link v-if="portalModules.fileshareHostname" :to="{ name: 'portal-files' }">
          <Icon name="folder" :size="16" /> {{ t('nav.files') }}
        </router-link>
        <router-link v-if="portalModules.modules.email" :to="{ name: 'portal-mail' }">
          <Icon name="mail" :size="16" /> {{ t('nav.mail') }}
        </router-link>
        <router-link v-if="portalModules.modules.chat" :to="{ name: 'portal-chat' }">
          <Icon name="chat" :size="16" /> {{ t('nav.chat') }}
          <span v-if="chat.hasUnread" class="nav-badge" :aria-label="t('nav.unread')"></span>
        </router-link>
        <router-link v-if="portalModules.calendarAvailable" :to="{ name: 'portal-calendar' }">
          <Icon name="calendar" :size="16" /> {{ t('nav.calendar') }}
        </router-link>
        <router-link v-if="portalModules.contactsAvailable" :to="{ name: 'portal-contacts' }">
          <Icon name="contacts" :size="16" /> {{ t('nav.contacts') }}
        </router-link>
        <router-link v-if="portalModules.modules.wiki" :to="{ name: 'portal-wiki', params: { pathMatch: [] } }">
          <Icon name="wiki" :size="16" /> {{ t('nav.wiki') }}
        </router-link>
        <router-link v-if="portalModules.modules['ai-assistant']" :to="{ name: 'portal-assistant' }">
          <Icon name="assistant" :size="16" /> {{ t('nav.assistant') }}
        </router-link>
        <router-link v-if="portalModules.modules.tasks" :to="{ name: 'portal-tasks' }">
          <Icon name="tasks" :size="16" /> {{ t('nav.tasks') }}
        </router-link>
        <router-link v-if="portalModules.modules['meeting-transcripts']" :to="{ name: 'portal-transcripts' }">
          <Icon name="logs" :size="16" /> {{ t('nav.transcripts') }}
        </router-link>
        <router-link v-if="portalModules.modules.voip" :to="{ name: 'portal-phone' }">
          <Icon name="phone" :size="16" /> {{ t('nav.phone') }}
        </router-link>
      </nav>
      <div class="account">
        <router-link :to="{ name: 'portal-account' }" class="account-link" :title="t('nav.account')">{{ portal.username }}</router-link>
        <button class="secondary mode" :disabled="signingOut" :title="dark ? t('nav.lightMode') : t('nav.darkMode')" @click="toggleDark"><Icon :name="dark ? 'sun' : 'moon'" :size="15" /> <span>{{ dark ? t('nav.lightMode') : t('nav.darkMode') }}</span></button>
        <button class="secondary" :disabled="signingOut" @click="handleLogout"><Icon name="logout" :size="15" /> {{ t('nav.logOut') }}</button>
      </div>
    </header>
    <header v-else-if="!inPortal && auth.email" class="topbar side admin" :class="{ expanded: menuOpen }">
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
        <router-link to="/servers"><Icon name="server" :size="16" /> {{ t('nav.servers') }}</router-link>
        <router-link to="/logs"><Icon name="logs" :size="16" /> {{ t('nav.logs') }}</router-link>
        <router-link to="/settings"><Icon name="settings" :size="16" /> {{ t('nav.settings') }}</router-link>
        <router-link to="/about"><Icon name="info" :size="16" /> {{ t('nav.about') }}</router-link>
      </nav>
      <div class="account">
        <span>{{ auth.email }}</span>
        <button class="secondary mode" :disabled="signingOut" :title="dark ? t('nav.lightMode') : t('nav.darkMode')" @click="toggleDark"><Icon :name="dark ? 'sun' : 'moon'" :size="15" /> <span>{{ dark ? t('nav.lightMode') : t('nav.darkMode') }}</span></button>
        <button class="secondary" :disabled="signingOut" @click="handleLogout"><Icon name="logout" :size="15" /> {{ t('nav.logOut') }}</button>
      </div>
    </header>
    <main id="main-content" :class="{ admin: !inPortal && auth.email, portal: inPortal && portal.username }">
      <p v-if="logoutFailed" role="alert" class="error">{{ t('nav.logoutFailed') }}</p>
      <div v-if="sessionRetry" role="alert">
        {{ t('nav.sessionFailed') }}
        <button type="button" @click="router.replace(sessionRetry)">{{ t('common.retry') }}</button>
      </div>
      <p v-else-if="!route.matched.length && !route.name && route.path === '/'" role="status">{{ t('nav.checkingSession') }}</p>
      <p v-else-if="!route.matched.length">{{ t('nav.notFound') }} <router-link :to="inPortal ? '/portal' : '/'">{{ t('nav.goHome') }}</router-link></p>
      <p v-else-if="noAccess" role="status">{{ t('moduleAccess.none') }} <router-link to="/portal">{{ t('nav.goHome') }}</router-link></p>
      <router-view v-else />
    </main>
  </div>
</template>

<style scoped>
/* One side menu for both areas: dark for the admin, light for employees, so
 * it is obvious which one you are in. On phones it folds into a top bar. */
.side-layout { padding-inline-start: 236px; }
.topbar.side {
  position: fixed;
  inset-block: 0;
  inset-inline: 0 auto;
  z-index: 30;
  width: 236px;
  display: flex;
  flex-direction: column;
  align-items: stretch;
  gap: 2rem;
  padding: 1.5rem 0.85rem 1rem;
  overflow-y: auto;
  scrollbar-width: thin;
  font-family: var(--font-ui);
  font-size: 0.9rem;
}
.brand {
  display: flex;
  align-items: center;
  gap: 0.75rem;
  padding: 0 0.5rem;
  font-weight: 700;
  font-size: 0.95rem;
  color: var(--text);
  text-decoration: none;
  overflow-wrap: anywhere;
}
.brand .icon {
  flex: none;
  box-sizing: content-box;
  padding: 0.5rem;
  color: var(--accent-contrast);
  background: var(--accent);
  border-radius: 9px;
}
.brand small { display: block; margin-top: 0.3rem; font-size: 0.7rem; color: var(--admin-nav-text-dim); font-weight: 500; }
.topbar nav { display: flex; flex-direction: column; gap: 0.2rem; }
.topbar nav a {
  position: relative;
  display: flex;
  align-items: center;
  gap: 0.75rem;
  min-height: 42px;
  padding: 0.55rem 0.8rem;
  border-radius: 8px;
  font-weight: 500;
  transition: background-color 0.15s ease, color 0.15s ease;
}
.nav-badge {
  margin-inline-start: auto;
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: var(--danger-text);
}
.account {
  margin-top: auto;
  display: flex;
  flex-direction: column;
  align-items: stretch;
  gap: 0.6rem;
  padding: 1rem 0.5rem 0;
  font-size: 0.82rem;
}
.account > span, .account-link { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: inherit; }
.account-link { font-weight: 600; text-decoration: none; }
.account-link:hover { text-decoration: underline; }
.account button {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 0.4rem;
  font-size: 0.82rem;
  padding: 0.4rem 0.75rem;
}

.topbar.portal { background: var(--surface); border-inline-end: 1px solid var(--border); }
.topbar.portal nav a { color: var(--text-dim); }
.topbar.portal nav a:hover { background: var(--surface-hover); color: var(--text); }
.topbar.portal nav a.here,
.topbar.portal nav a.router-link-active:not([href='/portal']) {
  background: var(--accent-soft);
  color: var(--accent);
  box-shadow: inset var(--edge) 0 var(--accent);
}
.topbar.portal .account { border-top: 1px solid var(--border); color: var(--text-dim); }

.topbar.admin {
  background: linear-gradient(155deg, var(--admin-nav-active-bg), var(--admin-nav-bg) 37%);
  border-inline-end: 1px solid var(--admin-nav-border);
  color: var(--admin-nav-text);
}
.topbar.admin .brand { color: var(--admin-nav-text); }
.topbar.admin .brand .icon { color: var(--admin-nav-text); }
.nav-label { font-size: 0.75rem; color: var(--admin-nav-text-dim); padding: 0 0.8rem 0.5rem; }
.topbar.admin nav a { color: var(--admin-nav-text-dim); }
.topbar.admin nav a:hover { color: var(--admin-nav-text); }
.topbar.admin nav a.router-link-active {
  background: var(--admin-nav-active-bg);
  color: var(--admin-nav-text);
  box-shadow: inset var(--edge) 0 var(--accent);
}
.topbar.admin :focus-visible { outline-color: var(--admin-nav-text); }
.topbar.admin .account { border-top: 1px solid var(--admin-nav-border); color: var(--admin-nav-text-dim); }
.topbar.admin .account .secondary { background: transparent; color: var(--admin-nav-text-dim); border-color: var(--admin-nav-active-bg); }
/* On a phone the menu row has no room for words. */
@media (max-width: 700px) {
  .account .mode span { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); }
}
.topbar.admin .account .secondary:hover { background: var(--admin-nav-active-bg); color: var(--admin-nav-text); }
/* The marker sits on the edge the text starts from. */
.topbar.side nav a { --edge: 3px; }
[dir='rtl'] .topbar.side nav a { --edge: -3px; }

main { max-width: 72rem; margin: 0 auto; padding: 2rem 1.75rem; }
main.admin { max-width: none; padding: 2rem 2.5rem 3rem; }
main.portal { max-width: none; padding: 2rem 2.5rem 2.5rem; }
.menu-toggle { display: none; }
.skip-link { position: fixed; top: -100px; inset-inline-start: 1rem; z-index: 100; padding: 0.7rem 1rem; background: var(--surface); border: 2px solid var(--accent); border-radius: 8px; }
.skip-link:focus { top: 1rem; }

@media (max-width: 1000px) {
  .side-layout { padding-inline-start: 208px; }
  .topbar.side { width: 208px; }
  main.admin { padding: 1.5rem 1.5rem 2rem; }
  main.portal { padding: 1.5rem; }
}
/* Phones: brand and account on one row. The employee menu scrolls sideways
 * under it; the admin one opens with a button. */
@media (max-width: 700px) {
  .side-layout { padding-inline-start: 0; }
  .topbar.side {
    position: sticky;
    inset-block: 0 auto;
    inset-inline: 0;
    width: 100%;
    flex-direction: row;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.5rem 0.7rem;
    padding: 0.6rem 0.9rem;
    border-inline-end: 0;
    border-bottom: 1px solid var(--border);
  }
  .brand { padding: 0; }
  .brand small { display: none; }
  .account { margin-top: 0; margin-inline-start: auto; flex-direction: row; align-items: center; padding: 0; }
  .topbar.side .account { border-top: 0; }
  .topbar.portal nav { order: 3; flex-basis: 100%; flex-direction: row; overflow-x: auto; white-space: nowrap; scrollbar-width: none; }
  .topbar.portal nav a { flex: none; }
  .topbar.portal nav a.here,
  .topbar.portal nav a.router-link-active:not([href='/portal']) { box-shadow: none; }
  .nav-badge { margin-inline-start: -0.4rem; }
  .menu-toggle { display: block; margin-inline-start: auto; }
  .topbar.admin nav, .topbar.admin .account { display: none; }
  .topbar.admin.expanded { max-height: 100dvh; }
  .topbar.admin.expanded nav { display: flex; flex-basis: 100%; }
  .topbar.admin.expanded .account { display: flex; flex-basis: 100%; margin: 0; }
  main { padding: 1rem 0.9rem; }
  main.admin { padding: 1rem 1rem 2rem; }
  main.portal { padding: 1rem 0.9rem 2rem; }
}
</style>

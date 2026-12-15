<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { api } from '../../api/client'
import { usePortalStore } from '../../stores/portal'
import { usePortalModulesStore } from '../../stores/portalModules'
import { useChatStore } from '../../stores/chat'
import Icon from '../../components/Icon.vue'

const portal = usePortalStore()
const portalModules = usePortalModulesStore()
const chat = useChatStore()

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
    <div v-else-if="cards.length" class="cards">
      <router-link v-for="c in cards" :key="c.title" :to="c.to" class="card tile">
        <Icon :name="c.icon" :size="22" />
        <div>
          <strong>{{ c.title }}</strong>
          <span v-if="c.badge" class="badge">{{ c.badge }}</span>
          <p>{{ c.text }}</p>
        </div>
      </router-link>
    </div>
    <p v-else-if="vpn && !vpn.available" class="notice">Nothing has been switched on for employees yet — ask your admin.</p>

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

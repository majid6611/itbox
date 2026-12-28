<script setup lang="ts">
// A small hand-authored set, not an icon library — just the handful this
// app actually needs (nav + a couple of status/empty-state spots), kept
// as plain geometric primitives (rect/circle/line/simple paths) rather
// than dense bezier icon-font data.
withDefaults(defineProps<{ name: string; size?: number }>(), { size: 18 })
</script>

<template>
  <svg
    :width="size"
    :height="size"
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    stroke-width="2"
    stroke-linecap="round"
    stroke-linejoin="round"
    :class="['icon', { flip: name === 'arrow' }]"
    aria-hidden="true"
  >
    <template v-if="name === 'people'">
      <circle cx="9" cy="8" r="3" /><path d="M3 21v-2a6 6 0 0112 0v2M16 5a3 3 0 010 6M21 21v-2a6 6 0 00-4-5" />
    </template>
    <template v-else-if="name === 'search'"><circle cx="10.5" cy="10.5" r="6.5" /><path d="m16 16 5 5" /></template>
    <template v-else-if="name === 'arrow'"><path d="M5 12h14m-5-5 5 5-5 5" /></template>
    <template v-else-if="name === 'tasks'"><rect x="3" y="4" width="5" height="16" rx="1.5" /><rect x="10" y="4" width="5" height="10" rx="1.5" /><rect x="17" y="4" width="4" height="13" rx="1.5" /></template>
    <template v-else-if="name === 'dashboard'">
      <rect x="3" y="3" width="7.5" height="7.5" rx="1.8" />
      <rect x="13.5" y="3" width="7.5" height="7.5" rx="1.8" />
      <rect x="3" y="13.5" width="7.5" height="7.5" rx="1.8" />
      <rect x="13.5" y="13.5" width="7.5" height="7.5" rx="1.8" />
    </template>
    <template v-else-if="name === 'server'"><rect x="3" y="4" width="18" height="7" rx="1.8" /><rect x="3" y="13" width="18" height="7" rx="1.8" /><path d="M7 7.5h.01M7 16.5h.01" /></template>
    <template v-else-if="name === 'modules'">
      <rect x="3.5" y="7.5" width="17" height="13" rx="1.8" />
      <path d="M3.5 7.5L12 3.5l8.5 4" />
      <line x1="12" y1="7.5" x2="12" y2="20.5" />
    </template>
    <template v-else-if="name === 'settings'">
      <circle cx="12" cy="12" r="3.4" />
      <circle cx="12" cy="12" r="8.2" stroke-dasharray="2 3.4" />
    </template>
    <template v-else-if="name === 'wiki'">
      <path d="M5.5 4A1.8 1.8 0 003.7 5.8v14A1.8 1.8 0 015.5 18H18V4H5.5z" />
      <line x1="7.5" y1="7.5" x2="13" y2="7.5" />
      <line x1="7.5" y1="11.2" x2="13" y2="11.2" />
    </template>
    <template v-else-if="name === 'chat'">
      <path d="M4 5.5A1.5 1.5 0 015.5 4h13A1.5 1.5 0 0120 5.5v10a1.5 1.5 0 01-1.5 1.5H9l-4.5 4v-4H5.5A1.5 1.5 0 014 15.5v-10z" />
    </template>
    <template v-else-if="name === 'assistant'">
      <path d="M12 3l1.9 5.1L19 10l-5.1 1.9L12 17l-1.9-5.1L5 10l5.1-1.9z" />
      <path d="M18 15l.8 2.2L21 18l-2.2.8L18 21l-.8-2.2L15 18l2.2-.8z" />
    </template>
    <template v-else-if="name === 'logs'">
      <rect x="5" y="3.5" width="14" height="17" rx="1.8" />
      <line x1="8.5" y1="8.5" x2="15.5" y2="8.5" />
      <line x1="8.5" y1="12" x2="15.5" y2="12" />
      <line x1="8.5" y1="15.5" x2="12.5" y2="15.5" />
    </template>
    <template v-else-if="name === 'info'">
      <circle cx="12" cy="12" r="8.5" />
      <line x1="12" y1="11" x2="12" y2="16.5" />
      <circle cx="12" cy="7.7" r="0.9" fill="currentColor" stroke="none" />
    </template>
    <template v-else-if="name === 'calendar'">
      <rect x="3.5" y="5" width="17" height="15" rx="1.8" />
      <line x1="3.5" y1="9.5" x2="20.5" y2="9.5" />
      <line x1="7.5" y1="3" x2="7.5" y2="6.5" />
      <line x1="16.5" y1="3" x2="16.5" y2="6.5" />
    </template>
    <template v-else-if="name === 'contacts'">
      <circle cx="12" cy="9" r="3.2" />
      <path d="M5.5 19.5c.8-3.2 3.3-4.8 6.5-4.8s5.7 1.6 6.5 4.8" />
      <line x1="3.5" y1="7" x2="3.5" y2="11" />
      <line x1="20.5" y1="7" x2="20.5" y2="11" />
    </template>
    <template v-else-if="name === 'mail'"><rect x="3" y="5" width="18" height="14" rx="2" /><path d="M3 7l9 6 9-6" /></template>
    <template v-else-if="name === 'phone'">
      <rect x="7" y="2.5" width="10" height="19" rx="2" />
      <line x1="11" y1="18" x2="13" y2="18" />
    </template>
    <template v-else-if="name === 'file'"><path d="M6 3h8l4 4v14H6zM14 3v4h4" /></template>
    <template v-else-if="name === 'folder'">
      <path d="M3.5 6.5A1.8 1.8 0 015.3 4.7H9.5l2 2.3h7.2a1.8 1.8 0 011.8 1.8v9.5a1.8 1.8 0 01-1.8 1.8H5.3a1.8 1.8 0 01-1.8-1.8V6.5z" />
    </template>
    <template v-else-if="name === 'moon'">
      <path d="M20 14.5A8 8 0 019.5 4a8 8 0 1010.5 10.5z" />
    </template>
    <template v-else-if="name === 'sun'">
      <circle cx="12" cy="12" r="4" />
      <path d="M12 3v2M12 19v2M3 12h2M19 12h2M5.6 5.6l1.4 1.4M17 17l1.4 1.4M5.6 18.4L7 17M17 7l1.4-1.4" />
    </template>
    <template v-else-if="name === 'logout'">
      <path d="M9.5 4.5h-4a1.5 1.5 0 00-1.5 1.5v12a1.5 1.5 0 001.5 1.5h4" />
      <line x1="20.5" y1="12" x2="9.5" y2="12" />
      <polyline points="16 7.5 20.5 12 16 16.5" />
    </template>
    <template v-else-if="name === 'mark'">
      <rect x="3" y="3" width="8" height="8" rx="2" />
      <rect x="13" y="3" width="8" height="8" rx="2" fill="currentColor" stroke="none" />
      <rect x="3" y="13" width="8" height="8" rx="2" fill="currentColor" stroke="none" />
      <rect x="13" y="13" width="8" height="8" rx="2" />
    </template>
  </svg>
</template>

<style scoped>
.icon {
  flex-shrink: 0;
}
</style>

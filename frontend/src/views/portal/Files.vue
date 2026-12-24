<script setup lang="ts">
import { t } from '../../i18n'
import { ref } from 'vue'
import FileBrowser from '../../components/FileBrowser.vue'
import FileShareGuide from '../../components/FileShareGuide.vue'
import { usePortalStore } from '../../stores/portal'
import { usePortalModulesStore } from '../../stores/portalModules'

const portal = usePortalStore()
const modules = usePortalModulesStore()
const tab = ref<'files' | 'drive'>('files')
</script>

<template>
  <div>
    <h1>{{ t('nav.files') }}</h1>
    <p class="subtitle">{{ t('files.subtitle') }}</p>
    <p v-if="!modules.checked && !modules.failed" class="hint">{{ t('common.loading') }}</p>
    <p v-else-if="!modules.checked" class="hint">
      {{ t('files.unreachable') }}
      <button type="button" class="secondary" @click="modules.fetchAll()">{{ t('common.retryNow') }}</button>
    </p>
    <template v-else-if="modules.fileshareHostname">
      <div class="tabs" role="tablist">
        <button type="button" role="tab" :aria-selected="tab === 'files'" :class="{ active: tab === 'files' }" @click="tab = 'files'">{{ t('files.mine') }}</button>
        <button type="button" role="tab" :aria-selected="tab === 'drive'" :class="{ active: tab === 'drive' }" @click="tab = 'drive'">{{ t('files.asDrive') }}</button>
      </div>
      <FileBrowser v-if="tab === 'files'" />
      <FileShareGuide v-else :hostname="modules.fileshareHostname" :username="portal.username ?? undefined" />
    </template>
    <p v-else class="hint">{{ t('files.notSetUp') }}</p>
  </div>
</template>

<style scoped>
h1 {
  margin-bottom: 0.35rem;
}
.subtitle {
  color: var(--text-dim);
  font-size: 0.92rem;
  margin: 0 0 1.25rem;
}
.hint {
  color: var(--text-dim);
}
.tabs {
  display: flex;
  gap: 0.4rem;
  margin-bottom: 1.1rem;
  border-bottom: 1px solid var(--border);
}
.tabs button {
  background: transparent;
  color: var(--text-dim);
  border: 0;
  border-bottom: 2px solid transparent;
  border-radius: 0;
  padding: 0.55rem 0.9rem;
}
.tabs button.active {
  color: var(--text);
  border-bottom-color: var(--accent);
  font-weight: 600;
}
</style>

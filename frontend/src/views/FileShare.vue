<script setup lang="ts">
import { t } from '../i18n'
import { computed, onMounted } from 'vue'
import Rich from '../components/Rich.vue'
import FileShareGuide from '../components/FileShareGuide.vue'
import { useModulesStore } from '../stores/modules'

const modules = useModulesStore()
onMounted(() => modules.refreshStatus())

const hostname = computed(() => modules.links['fileshare-webdav']?.[0]?.hostname ?? '')
const isPrivate = computed(() => modules.statuses['fileshare-webdav']?.visibility === 'private')
</script>

<template>
  <div>
    <h1>{{ t('share.title') }}</h1>
    <p class="subtitle"><Rich k="share.lead" /></p>
    <p v-if="isPrivate" class="hint"><Rich k="share.private" /></p>
    <div v-if="modules.loadFailed" role="alert">
      {{ t('share.loadFailed') }}
      <button :disabled="modules.loading" @click="modules.refreshStatus()">{{ t('common.retry') }}</button>
    </div>
    <p v-else-if="modules.loading" role="status">{{ t('share.loading') }}</p>
    <FileShareGuide v-else-if="hostname" :hostname="hostname" />
    <p v-else class="hint">{{ t('share.installFirst') }}</p>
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
  font-size: 0.9rem;
}
</style>

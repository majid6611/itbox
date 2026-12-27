<script setup lang="ts">
// The admin chooses which model runs, seeing what this server can carry.
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { api } from '../api/client'
import { t } from '../i18n'

interface Model { id: string; tag: string; download_gb: number; needs_gb: number; downloaded: boolean; unfit?: 'memory' | 'disk' }
interface Status {
  hardware: { memory_gb: number; threads: number; free_disk_gb: number; avx2: boolean }
  models: Model[]
  chosen: string
  recommended: string
  state: 'none' | 'starting' | 'downloading' | 'ready' | 'failed'
  progress: number
}

const status = ref<Status | null>(null)
const picked = ref('')
const problem = ref('')
const saving = ref(false)
let timer: ReturnType<typeof setTimeout> | undefined
let gone = false

async function load() {
  clearTimeout(timer)
  try {
    const next = await api.get<Status>('/ai/status')
    // Don't move the admin's selection while they are choosing.
    if (!status.value) picked.value = next.chosen || next.recommended
    status.value = next
    problem.value = ''
  } catch {
    problem.value = t('ai.loadFailed')
  }
  if (!gone) timer = setTimeout(load, status.value?.state === 'ready' || status.value?.state === 'none' ? 30000 : 3000)
}
onMounted(load)
onBeforeUnmount(() => {
  gone = true
  clearTimeout(timer)
})

async function choose(model: string) {
  saving.value = true
  problem.value = ''
  try {
    await api.put('/ai/model', { model })
    if (!model) picked.value = status.value?.recommended ?? ''
    await load()
  } catch {
    problem.value = t('ai.saveFailed')
  } finally {
    saving.value = false
  }
}

const canSave = computed(() => !!picked.value && picked.value !== status.value?.chosen)
</script>

<template>
  <div>
    <h1>{{ t('ai.title') }}</h1>
    <p class="hint">{{ t('ai.intro') }}</p>
    <p v-if="problem" role="alert" class="error-message">{{ problem }}</p>
    <p v-if="!status && !problem" role="status">{{ t('common.loading') }}</p>

    <template v-if="status">
      <section class="card">
        <h2>{{ t('ai.server') }}</h2>
        <p>{{ t('ai.hardware', { memory: status.hardware.memory_gb, threads: status.hardware.threads, disk: Math.floor(status.hardware.free_disk_gb) }) }}</p>
        <p v-if="!status.hardware.avx2" class="error-message">{{ t('ai.oldProcessor') }}</p>
        <p v-if="!status.recommended" class="error-message">{{ t('ai.tooSmall') }}</p>
      </section>

      <form class="card" @submit.prevent="choose(picked)">
        <h2>{{ t('ai.model') }}</h2>
        <label v-for="m in status.models" :key="m.id" class="model" :class="{ off: m.unfit }">
          <input v-model="picked" type="radio" name="model" :value="m.id" :disabled="!!m.unfit || saving" />
          <span>
            <strong>{{ t(`ai.models.${m.id}.name`) }}</strong>
            <span v-if="m.id === status.recommended" class="pill pill-good">{{ t('ai.recommended') }}</span>
            <span v-if="m.id === status.chosen" class="pill pill-neutral">{{ t('ai.inUse') }}</span>
            <span class="detail">{{ t(`ai.models.${m.id}.about`) }}</span>
            <span class="detail">{{ t('ai.needs', { memory: m.needs_gb, download: m.download_gb }) }}</span>
            <span v-if="m.unfit" class="detail">{{ t(`ai.unfit.${m.unfit}`) }}</span>
          </span>
        </label>
        <p class="actions">
          <button type="submit" :disabled="!canSave || saving">{{ t('ai.use') }}</button>
          <button v-if="status.chosen" type="button" class="secondary" :disabled="saving" @click="choose('')">{{ t('ai.turnOff') }}</button>
        </p>
      </form>

      <p role="status">
        {{ status.state === 'downloading' ? t('ai.state.downloading', { percent: status.progress }) : t(`ai.state.${status.state}`) }}
      </p>
      <p class="hint">{{ t('ai.groups') }} <router-link to="/users">{{ t('nav.users') }}</router-link></p>
    </template>
  </div>
</template>

<style scoped>
.card {
  margin-bottom: 1rem;
  padding: 1rem 1.25rem;
}
.card h2 {
  margin-top: 0;
}
.model {
  display: flex;
  gap: 0.75rem;
  align-items: flex-start;
  padding: 0.75rem 0;
  border-bottom: 1px solid var(--border);
}
.model .pill {
  margin-inline-start: 0.5rem;
}
.model input {
  width: auto;
  margin-top: 0.3rem;
}
.detail {
  display: block;
  color: var(--text-dim);
  font-size: 0.9rem;
}
.off strong {
  color: var(--text-dim);
}
.actions {
  display: flex;
  gap: 0.75rem;
}
.hint {
  color: var(--text-dim);
}
</style>

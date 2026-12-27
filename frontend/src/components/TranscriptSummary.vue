<script setup lang="ts">
// The AI assistant's draft summary of one transcript. Shows nothing at all if
// the assistant can't be reached or has nothing to offer.
import { onBeforeUnmount, ref, watch } from 'vue'
import { api } from '../api/client'
import { t } from '../i18n'

const props = defineProps<{ path: string }>()

interface Summary { status: 'none' | 'queued' | 'working' | 'done' | 'error'; summary: string; edited_by?: string; ready: boolean }

const state = ref<Summary | null>(null)
const editing = ref(false)
const draft = ref('')
const problem = ref('')
const busy = ref(false)
let timer: ReturnType<typeof setTimeout> | undefined
let gone = false

async function call(request: Promise<Summary>) {
  const path = props.path
  const next = await request
  if (gone || path !== props.path) return
  state.value = next
  clearTimeout(timer)
  if (next.status === 'queued' || next.status === 'working') timer = setTimeout(load, 5000)
}
async function load() {
  try {
    await call(api.get<Summary>(props.path))
  } catch {
    if (!state.value) return
    timer = setTimeout(load, 15000)
  }
}
watch(
  () => props.path,
  () => {
    clearTimeout(timer)
    state.value = null
    editing.value = false
    problem.value = ''
    load()
  },
  { immediate: true },
)
onBeforeUnmount(() => {
  gone = true
  clearTimeout(timer)
})

async function send(request: () => Promise<Summary>) {
  busy.value = true
  problem.value = ''
  try {
    await call(request())
    editing.value = false
  } catch {
    problem.value = t('summary.failed')
  } finally {
    busy.value = false
  }
}
const write = () => send(() => api.post<Summary>(props.path))
const save = () => send(() => api.put<Summary>(props.path, { summary: draft.value }))
function edit() {
  draft.value = state.value?.summary ?? ''
  editing.value = true
}
</script>

<template>
  <section v-if="state && (state.status !== 'none' || state.ready)" class="card summary">
    <h2>{{ t('summary.title') }}</h2>
    <p v-if="state.status === 'none'">
      <button type="button" :disabled="busy" @click="write">{{ t('summary.write') }}</button>
    </p>
    <p v-else-if="state.status === 'queued' || state.status === 'working'" role="status">{{ t('summary.writing') }}</p>
    <template v-else-if="state.status === 'error'">
      <p class="error-message">{{ t('summary.failed') }}</p>
      <button v-if="state.ready" type="button" class="secondary" :disabled="busy" @click="write">{{ t('common.retry') }}</button>
    </template>
    <form v-else-if="editing" @submit.prevent="save">
      <textarea v-model="draft" rows="14" dir="auto" :aria-label="t('summary.title')"></textarea>
      <p class="actions">
        <button type="submit" :disabled="busy || !draft.trim()">{{ t('summary.save') }}</button>
        <button type="button" class="secondary" @click="editing = false">{{ t('summary.cancel') }}</button>
      </p>
    </form>
    <template v-else>
      <p class="hint">{{ state.edited_by ? t('summary.editedBy', { name: state.edited_by }) : t('summary.draft') }}</p>
      <p class="text" dir="auto">{{ state.summary }}</p>
      <p class="actions">
        <button type="button" class="secondary small" @click="edit">{{ t('summary.edit') }}</button>
        <button v-if="state.ready" type="button" class="secondary small" :disabled="busy" @click="write">{{ t('summary.again') }}</button>
      </p>
    </template>
    <p v-if="problem" role="alert" class="error-message">{{ problem }}</p>
  </section>
</template>

<style scoped>
.summary {
  margin-bottom: 1rem;
  padding: 1rem 1.25rem;
}
.summary h2 {
  margin-top: 0;
}
.text {
  white-space: pre-wrap;
  line-height: 1.55;
}
.hint {
  color: var(--text-dim);
  font-size: 0.9rem;
}
.actions {
  display: flex;
  gap: 0.5rem;
}
textarea {
  width: 100%;
}
</style>

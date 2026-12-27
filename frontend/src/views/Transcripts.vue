<script setup lang="ts">
import { ref, watch } from 'vue'
import { api, ApiError } from '../api/client'
import TranscriptSummary from '../components/TranscriptSummary.vue'
import { t, formatDateTime } from '../i18n'

// The same page serves employees (/portal/transcripts) and the admin
// (/transcripts); the server decides what each may read.
const props = defineProps<{ id?: string; admin?: boolean }>()

type Transcript = {
  id: number
  started_at: string
  status: 'recording' | 'queued' | 'transcribing' | 'done' | 'error'
  kind: 'group' | 'private_group' | 'direct' | 'none'
  conversation: string
  speakers: string[]
  lines?: { start_ms: number; speaker: string; text: string }[]
}

const base = () => (props.admin ? '/transcripts' : '/portal/transcripts')
const list = ref<Transcript[] | null>(null)
const one = ref<Transcript | null>(null)
const problem = ref('')

async function load() {
  problem.value = ''
  list.value = one.value = null
  try {
    if (props.id) one.value = await api.get<Transcript>(`${base()}/${encodeURIComponent(props.id)}`)
    else list.value = (await api.get<{ transcripts: Transcript[] }>(`${base()}/list`)).transcripts
  } catch (e) {
    problem.value = e instanceof ApiError && e.status === 404 ? t('transcripts.missing') : t('transcripts.loadFailed')
  }
}
watch(() => [props.id, props.admin], load, { immediate: true })

async function remove(id: number) {
  if (!confirm(t('transcripts.confirmDelete'))) return
  try {
    await api.delete(`${base()}/${id}`)
    await load()
  } catch {
    problem.value = t('transcripts.deleteFailed')
  }
}

function about(m: Transcript) {
  if (m.kind === 'private_group') return t('transcripts.privateGroup')
  return m.conversation || t('transcripts.noConversation')
}
function clock(ms: number) {
  const s = Math.floor(ms / 1000)
  const two = (n: number) => String(n).padStart(2, '0')
  const h = Math.floor(s / 3600)
  const m = Math.floor(s / 60) % 60
  return h ? `${h}:${two(m)}:${two(s % 60)}` : `${m}:${two(s % 60)}`
}
// The admin reads only calls that belong to no conversation.
const canOpen = (m: Transcript) => !props.admin || m.kind === 'none'
</script>

<template>
  <div>
    <h1>{{ t('transcripts.title') }}</h1>
    <p v-if="!id" class="hint">{{ admin ? t('transcripts.adminIntro') : t('transcripts.intro') }}</p>
    <p v-if="problem" role="alert" class="error-message">{{ problem }} <button type="button" class="secondary small" @click="load">{{ t('common.retry') }}</button></p>

    <template v-if="one">
      <p><router-link :to="base()">{{ t('transcripts.all') }}</router-link></p>
      <p class="hint">
        {{ formatDateTime(one.started_at) }} · <bdi>{{ about(one) }}</bdi>
      </p>
      <!-- The assistant itself decides who may have one. -->
      <TranscriptSummary
        v-if="one.status === 'done' && one.lines?.length"
        :path="`${admin ? '' : '/portal'}/ai/summaries/${one.id}`"
      />
      <p v-if="one.status === 'error'" class="error-message">{{ t('transcripts.failed') }}</p>
      <p v-else-if="one.status !== 'done'" role="status">{{ t('transcripts.pending') }}</p>
      <p v-else-if="admin && one.kind !== 'none'" class="hint">{{ t('transcripts.membersOnly') }}</p>
      <p v-else-if="!one.lines?.length" class="hint">{{ t('transcripts.nothingSaid') }}</p>
      <ol v-else class="card lines">
        <li v-for="(l, i) in one.lines" :key="i">
          <span class="at">{{ clock(l.start_ms) }}</span>
          <strong><bdi>{{ l.speaker }}</bdi></strong>
          <span dir="auto">{{ l.text }}</span>
        </li>
      </ol>
    </template>

    <template v-else-if="list">
      <p v-if="!list.length" class="hint">{{ t('transcripts.empty') }}</p>
      <ul v-else class="card calls">
        <li v-for="m in list" :key="m.id">
          <component :is="canOpen(m) ? 'router-link' : 'span'" :to="canOpen(m) ? `${base()}/${m.id}` : undefined">
            {{ formatDateTime(m.started_at) }}
          </component>
          <span><bdi>{{ about(m) }}</bdi></span>
          <span class="hint-inline"><bdi>{{ m.speakers.join(', ') }}</bdi></span>
          <span v-if="m.status !== 'done'" class="pill" :class="m.status === 'error' ? 'pill-bad' : 'pill-warn'">{{ t(`transcripts.state.${m.status}`) }}</span>
          <button v-if="admin && m.status !== 'recording'" type="button" class="secondary small end" @click="remove(m.id)">{{ t('transcripts.delete') }}</button>
        </li>
      </ul>
    </template>
    <p v-else-if="!problem" role="status">{{ t('common.loading') }}</p>
  </div>
</template>

<style scoped>
.calls,
.lines {
  list-style: none;
  padding: 0.5rem 1.25rem;
  margin: 0;
}
.calls li {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.4rem 1rem;
  padding: 0.6rem 0;
  border-bottom: 1px solid var(--border);
}
.lines li {
  display: grid;
  grid-template-columns: 4.5rem minmax(5rem, 10rem) 1fr;
  gap: 0.75rem;
  padding: 0.45rem 0;
  border-bottom: 1px solid var(--border);
  line-height: 1.55;
}
.calls li:last-child,
.lines li:last-child {
  border-bottom: 0;
}
.end {
  margin-inline-start: auto;
}
.at,
.hint,
.hint-inline {
  color: var(--text-dim);
}
.at {
  font-variant-numeric: tabular-nums;
}
@media (max-width: 40rem) {
  .lines li {
    grid-template-columns: 4rem 1fr;
  }
  .lines li > :last-child {
    grid-column: 1 / -1;
  }
}
</style>

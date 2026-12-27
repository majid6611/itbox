<script setup lang="ts">
// An event or task the assistant read out of a sentence. Everything can be
// corrected here, and nothing is stored until Save, which makes the same
// requests the Calendar and Tasks pages make.
import { computed, onMounted, ref, watch } from 'vue'
import { api } from '../api/client'
import { t } from '../i18n'
import { usePortalStore } from '../stores/portal'
import { TASKS } from '../tasks'

export interface Plan { kind: 'event' | 'task'; title: string; date?: string; start?: string; end?: string; book: 'personal' | 'company' }

const props = defineProps<{ offer: Plan; request: string }>()
const emit = defineEmits<{ cancel: []; saved: [] }>()

const portal = usePortalStore()
const title = ref(props.offer.title)
const date = ref(props.offer.date ?? '')
const start = ref(props.offer.start ?? '')
const end = ref(props.offer.end ?? '')
const book = ref(props.offer.book)
const state = ref<'new' | 'saving' | 'saved' | 'failed'>('new')

interface Board { id: number; name: string }
const boards = ref<Board[]>([])
const board = ref(0) // 0 is a new board, offered when there is none
const members = ref<string[]>([])
const assignee = ref(portal.username)
let made = 0 // the card already added, if saving stopped half way

const named = (name: string) => props.request.toLowerCase().split(/[^\p{L}\p{N}._-]+/u).includes(name.toLowerCase())

onMounted(async () => {
  if (props.offer.kind !== 'task') return
  try {
    boards.value = await api.get<Board[]>(`${TASKS}/boards`)
    // A board named in the sentence, or else the first.
    board.value = (boards.value.find((b) => props.request.toLowerCase().includes(b.name.toLowerCase())) ?? boards.value[0])?.id ?? 0
  } catch {
    state.value = 'failed'
  }
})

watch(board, async (id) => {
  members.value = []
  made = 0
  if (!id) return
  try {
    const b = await api.get<{ members: { username: string; disabled: boolean }[] }>(`${TASKS}/boards/${id}`)
    members.value = b.members.filter((m) => !m.disabled).map((m) => m.username)
    assignee.value = members.value.find((m) => m !== portal.username && named(m)) ?? portal.username
  } catch {
    // It is then assigned to the person asking.
  }
})

watch(start, (value) => {
  // Moving the start keeps the end after it.
  if (value && end.value <= value) end.value = `${String(Math.min(Number(value.slice(0, 2)) + 1, 23)).padStart(2, '0')}:${value.startsWith('23') ? '59' : value.slice(3)}`
})

const ready = computed(() => !!title.value.trim() && (props.offer.kind === 'task' || !!date.value))

async function saveEvent() {
  const allDay = !start.value
  const next = new Date(`${date.value}T00:00:00Z`)
  next.setUTCDate(next.getUTCDate() + 1)
  await api.post('/portal/calendar/events', {
    calendar: book.value,
    title: title.value.trim(),
    description: '',
    start: allDay ? `${date.value}T00:00:00.000Z` : new Date(`${date.value}T${start.value}`).toISOString(),
    end: allDay ? next.toISOString() : new Date(`${date.value}T${end.value}`).toISOString(),
    all_day: allDay,
    time_zone: Intl.DateTimeFormat().resolvedOptions().timeZone,
  })
}

async function saveTask() {
  if (!board.value) {
    const columns = [t('tasks.todo'), t('tasks.doing'), t('tasks.done')]
    const created = await api.post<{ id: number }>(`${TASKS}/boards`, { name: t('planCard.myBoard'), columns })
    boards.value = [{ id: created.id, name: t('planCard.myBoard') }]
    board.value = created.id
  }
  if (!made) {
    const b = await api.get<{ columns: { id: number }[] }>(`${TASKS}/boards/${board.value}`)
    made = (await api.post<{ id: number }>(`${TASKS}/boards/${board.value}/cards`, { column_id: b.columns[0].id, title: title.value.trim() })).id
  }
  // Who it is for and when it is due are set on the card once it exists.
  const card = await api.get<{ rev: number; description: string }>(`${TASKS}/cards/${made}`)
  await api.patch(`${TASKS}/cards/${made}`, {
    rev: card.rev,
    title: title.value.trim(),
    description: card.description,
    assignee: assignee.value,
    due: date.value || null,
  })
}

async function save() {
  if (!ready.value || state.value === 'saving') return
  state.value = 'saving'
  try {
    await (props.offer.kind === 'event' ? saveEvent() : saveTask())
    state.value = 'saved'
    emit('saved')
  } catch {
    state.value = 'failed'
  }
}

const where = computed(() =>
  props.offer.kind === 'event' ? t(`planCard.${book.value}`) : (boards.value.find((b) => b.id === board.value)?.name ?? ''),
)
</script>

<template>
  <div class="plan">
    <template v-if="state === 'saved'">
      <p><strong><bdi>{{ title }}</bdi></strong></p>
      <p v-if="date"><bdi dir="ltr">{{ date }} {{ offer.kind === 'event' && start ? `${start}–${end}` : '' }}</bdi></p>
      <p role="status">{{ t('planCard.saved', { where }) }}</p>
    </template>
    <form v-else @submit.prevent="save">
      <p class="note">{{ t(offer.kind === 'event' ? 'planCard.newEvent' : 'planCard.newTask') }}</p>
      <input v-model="title" type="text" dir="auto" maxlength="200" :aria-label="t('planCard.title')" :placeholder="t('planCard.title')" />
      <label>
        {{ t(offer.kind === 'event' ? 'planCard.date' : 'planCard.due') }}
        <input v-model="date" type="date" name="date" />
      </label>
      <template v-if="offer.kind === 'event'">
        <p class="times">
          <label>{{ t('planCard.from') }} <input v-model="start" type="time" name="start" /></label>
          <label v-if="start">{{ t('planCard.to') }} <input v-model="end" type="time" name="end" /></label>
        </p>
        <p v-if="!start" class="note">{{ t('planCard.allDay') }}</p>
        <label>
          {{ t('planCard.where') }}
          <select v-model="book">
            <option value="personal">{{ t('planCard.personal') }}</option>
            <option value="company">{{ t('planCard.company') }}</option>
          </select>
        </label>
      </template>
      <template v-else>
        <label>
          {{ t('planCard.board') }}
          <select v-model="board">
            <option v-if="!boards.length" :value="0">{{ t('planCard.myBoard') }}</option>
            <option v-for="b in boards" :key="b.id" :value="b.id">{{ b.name }}</option>
          </select>
        </label>
        <label v-if="members.length > 1">
          {{ t('planCard.for') }}
          <select v-model="assignee">
            <option v-for="m in members" :key="m" :value="m">{{ m }}</option>
          </select>
        </label>
      </template>
      <p class="actions">
        <button type="submit" :disabled="!ready || state === 'saving'">{{ t('contactCard.save') }}</button>
        <button type="button" class="secondary" @click="emit('cancel')">{{ t('contactCard.cancel') }}</button>
      </p>
      <p v-if="state === 'failed'" role="alert" class="error-message">{{ t('contactCard.failed') }}</p>
    </form>
  </div>
</template>

<style scoped>
.plan {
  min-width: 16rem;
}
.plan p {
  margin: 0;
}
.plan form {
  display: flex;
  flex-direction: column;
  gap: 0.35rem;
}
.note {
  color: var(--text-dim);
  font-size: 0.9rem;
}
.plan label {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  font-size: 0.9rem;
}
.plan label input,
.plan label select {
  width: auto;
}
.plan .times {
  display: flex;
  flex-wrap: wrap;
  gap: 0.75rem;
}
.plan .actions {
  display: flex;
  gap: 0.5rem;
  margin-top: 0.25rem;
}
</style>

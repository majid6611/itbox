<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import Dialog from './Dialog.vue'
import { api, ApiError, errorText } from '../../api/client'
import { t } from '../../i18n'
import { TASKS, type Board, type Card } from '../../tasks'

const props = defineProps<{ id: number; board: Board }>()
// changed: the board should be fetched again.
const emit = defineEmits<{ close: []; changed: [] }>()

const card = ref<Card | null>(null)
const form = reactive({ title: '', description: '', assignee: '', due: '', column: 0 })
const problem = ref('')
const busy = ref(false)
// Text the person typed that someone else's change replaced.
const lost = ref<string[]>([])

const fields = (c: Card) => ({ title: c.title, description: c.description, assignee: c.assignee ?? '', due: c.due ?? '', column: c.column_id })

function show(c: Card) {
  card.value = c
  Object.assign(form, fields(c))
}
// merge shows their version but keeps what only this person changed; where
// both changed the same thing theirs is shown, and typed text is listed.
function merge(theirs: Card) {
  const was = fields(card.value!)
  const mine = { ...form }
  const now = fields(theirs)
  show(theirs)
  for (const k of Object.keys(was) as (keyof typeof was)[]) {
    if (mine[k] !== was[k] && now[k] === was[k]) Object.assign(form, { [k]: mine[k] })
  }
  lost.value = (['title', 'description'] as const).filter((k) => mine[k] !== was[k] && now[k] !== was[k] && mine[k] !== now[k]).map((k) => mine[k])
}
onMounted(async () => {
  try {
    show(await api.get<Card>(`${TASKS}/cards/${props.id}`))
  } catch (e) {
    problem.value = errorText(e, t('tasks.loadFailed'))
  }
})

async function run(change: () => Promise<unknown>) {
  if (busy.value) return
  busy.value = true
  problem.value = ''
  lost.value = []
  try {
    await change()
    emit('changed')
    emit('close')
  } catch (e) {
    const theirs = e instanceof ApiError && e.status === 409 ? savedByOthers(e.message) : null
    if (theirs) {
      merge(theirs)
      problem.value = t('tasks.conflict')
    } else {
      problem.value = errorText(e, t('tasks.failed'))
    }
    emit('changed')
  } finally {
    busy.value = false
  }
}
function savedByOthers(body: string): Card | null {
  try {
    return JSON.parse(body).card ?? null
  } catch {
    return null
  }
}

const save = () =>
  run(async () => {
    const c = card.value!
    const edited =
      form.title !== c.title || form.description !== c.description || form.assignee !== (c.assignee ?? '') || form.due !== (c.due ?? '')
    if (edited) {
      const saved = await api.patch<Card>(`${TASKS}/cards/${c.id}`, {
        rev: c.rev,
        title: form.title,
        description: form.description,
        assignee: form.assignee || null,
        due: form.due || null,
      })
      // Still in the old column until the move below succeeds.
      card.value = { ...saved, column_id: c.column_id }
    }
    if (form.column !== c.column_id) await api.post(`${TASKS}/cards/${c.id}/move`, { column_id: form.column, before: null })
  })
const archive = () => run(() => api.post(`${TASKS}/cards/${props.id}/archive`))
</script>

<template>
  <Dialog :title="t('tasks.task')" @close="emit('close')">
    <p v-if="problem" role="alert" class="error-message">{{ problem }}</p>
    <div v-if="lost.length" class="lost">
      <strong>{{ t('tasks.yourText') }}</strong>
      <p v-for="(text, i) in lost" :key="i" dir="auto">{{ text }}</p>
    </div>
    <form v-if="card" @submit.prevent="save">
      <label>{{ t('tasks.cardTitle') }}<input v-model="form.title" type="text" dir="auto" maxlength="200" required /></label>
      <label>{{ t('tasks.description') }}<textarea v-model="form.description" dir="auto" rows="5" maxlength="5000"></textarea></label>
      <div class="row">
        <label>
          {{ t('tasks.assignee') }}
          <select v-model="form.assignee">
            <option value="">{{ t('tasks.nobody') }}</option>
            <option v-for="m in board.members" :key="m.username" :value="m.username">{{ m.username }}</option>
          </select>
        </label>
        <label>{{ t('tasks.due') }}<input v-model="form.due" type="date" /></label>
        <label>
          {{ t('tasks.moveTo') }}
          <select v-model="form.column">
            <option v-for="c in board.columns" :key="c.id" :value="c.id">{{ c.name }}</option>
          </select>
        </label>
      </div>
      <footer>
        <button type="submit" :disabled="busy">{{ t('common.save') }}</button>
        <button type="button" class="secondary" :disabled="busy" @click="archive">{{ t('tasks.archive') }}</button>
      </footer>
    </form>
    <p v-else-if="!problem" role="status">{{ t('common.loading') }}</p>
  </Dialog>
</template>

<style scoped>
label {
  display: grid;
  gap: 0.25rem;
  margin-bottom: 0.75rem;
  font-weight: 600;
}
.row {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(9rem, 1fr));
  gap: 0 0.75rem;
}
/* Selectable, so it can be copied back. */
.lost {
  background: var(--warning-bg);
  border-radius: 7px;
  padding: 0.6rem 0.8rem;
  margin-bottom: 0.75rem;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
footer {
  display: flex;
  gap: 0.5rem;
  justify-content: space-between;
}
</style>

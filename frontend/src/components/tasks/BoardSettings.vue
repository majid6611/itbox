<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import Dialog from './Dialog.vue'
import { api, errorText } from '../../api/client'
import { t } from '../../i18n'
import { TASKS, type Board } from '../../tasks'

const props = defineProps<{ board: Board; problem: string }>()
const emit = defineEmits<{ close: []; act: [change: () => Promise<unknown>]; deleted: [] }>()

const people = ref<string[]>([])
const adding = ref('')
const name = ref(props.board.name)
const failed = ref('')
watch(() => props.board.name, (n) => (name.value = n))
onMounted(async () => {
  if (!props.board.admin) return
  try {
    people.value = await api.get<string[]>(`${TASKS}/people`)
  } catch (e) {
    failed.value = errorText(e, t('tasks.loadFailed'))
  }
})
const others = computed(() => people.value.filter((p) => !props.board.members.some((m) => m.username === p)))
const base = () => `${TASKS}/boards/${props.board.id}`
const person = (u: string) => `${base()}/members/${encodeURIComponent(u)}`
const setRole = (u: string, admin: boolean) => emit('act', () => api.put(person(u), { admin }))

function changeRole(e: Event, u: string) {
  const box = e.target as HTMLInputElement
  const want = box.checked
  // The tick shows what the server has; it changes when the board comes back.
  box.checked = !want
  setRole(u, want)
}
function add() {
  if (!adding.value) return
  setRole(adding.value, false)
  adding.value = ''
}
function remove(u: string) {
  if (confirm(t('tasks.confirmRemove', { name: u }))) emit('act', () => api.delete(person(u)))
}
async function deleteBoard() {
  if (!confirm(t('tasks.confirmDeleteBoard', { name: props.board.name }))) return
  try {
    await api.delete(base())
    emit('deleted')
  } catch (e) {
    failed.value = errorText(e, t('tasks.failed'))
  }
}
</script>

<template>
  <Dialog :title="board.name" @close="emit('close')">
    <p v-if="failed || problem" role="alert" class="error-message">{{ failed || problem }}</p>
    <form v-if="board.admin" class="line" @submit.prevent="emit('act', () => api.patch(base(), { name }))">
      <input v-model="name" type="text" dir="auto" maxlength="60" required :aria-label="t('tasks.boardName')" />
      <button type="submit" class="secondary">{{ t('tasks.rename') }}</button>
    </form>
    <ul>
      <li v-for="m in board.members" :key="m.username">
        <span class="who"><bdi>{{ m.username }}</bdi> <span v-if="m.disabled" class="dim">({{ t('tasks.disabled') }})</span></span>
        <template v-if="board.admin">
          <label><input type="checkbox" :checked="m.admin" @change="changeRole($event, m.username)" /> {{ t('tasks.makeAdmin') }}</label>
          <button type="button" class="secondary small" :aria-label="`${t('tasks.remove')} ${m.username}`" @click="remove(m.username)">{{ t('tasks.remove') }}</button>
        </template>
        <span v-else-if="m.admin" class="dim">{{ t('tasks.makeAdmin') }}</span>
      </li>
    </ul>
    <form v-if="board.admin" class="line" @submit.prevent="add">
      <select v-model="adding" :aria-label="t('tasks.addPerson')">
        <option value="">{{ t('tasks.choosePerson') }}</option>
        <option v-for="p in others" :key="p" :value="p">{{ p }}</option>
      </select>
      <button type="submit" :disabled="!adding">{{ t('tasks.add') }}</button>
    </form>
    <p v-if="board.admin" class="danger">
      <button type="button" class="secondary small" @click="deleteBoard">{{ t('tasks.deleteBoard') }}</button>
    </p>
  </Dialog>
</template>

<style scoped>
ul {
  list-style: none;
  padding: 0;
}
li {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.75rem;
  padding: 0.4rem 0;
  border-bottom: 1px solid var(--border);
}
.who {
  flex: 1;
}
.line {
  display: flex;
  gap: 0.5rem;
  margin-bottom: 0.75rem;
}
.line > :first-child {
  flex: 1;
  min-width: 0;
}
.dim {
  color: var(--text-dim);
}
.danger {
  margin: 1.5rem 0 0;
}
.danger button {
  color: var(--danger-text);
}
</style>

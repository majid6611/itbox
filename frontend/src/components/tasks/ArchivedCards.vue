<script setup lang="ts">
import { onMounted, ref } from 'vue'
import Dialog from './Dialog.vue'
import { api, errorText } from '../../api/client'
import { t } from '../../i18n'
import { TASKS, type Board } from '../../tasks'

const props = defineProps<{ board: Board }>()
const emit = defineEmits<{ close: []; changed: [] }>()

const cards = ref<{ id: number; title: string; column: string }[] | null>(null)
const problem = ref('')
async function load() {
  try {
    cards.value = await api.get(`${TASKS}/boards/${props.board.id}/archived`)
  } catch (e) {
    problem.value = errorText(e, t('tasks.loadFailed'))
  }
}
onMounted(load)

async function run(change: () => Promise<unknown>) {
  problem.value = ''
  try {
    await change()
    emit('changed')
  } catch (e) {
    problem.value = errorText(e, t('tasks.failed'))
  }
  await load()
}
const restore = (id: number) => run(() => api.post(`${TASKS}/cards/${id}/restore`))
function destroy(id: number, title: string) {
  if (confirm(t('tasks.confirmDelete', { name: title }))) void run(() => api.delete(`${TASKS}/cards/${id}`))
}
</script>

<template>
  <Dialog :title="t('tasks.archived')" @close="emit('close')">
    <p v-if="problem" role="alert" class="error-message">{{ problem }}</p>
    <p v-if="cards && !cards.length" class="dim">{{ t('tasks.noArchived') }}</p>
    <ul v-else-if="cards">
      <li v-for="c in cards" :key="c.id">
        <span class="what">
          <bdi>{{ c.title }}</bdi>
          <small class="dim">{{ t('tasks.from', { name: c.column }) }}</small>
        </span>
        <button type="button" class="secondary small" @click="restore(c.id)">{{ t('tasks.restore') }}</button>
        <button v-if="board.admin" type="button" class="secondary small delete" @click="destroy(c.id, c.title)">{{ t('tasks.deleteForGood') }}</button>
      </li>
    </ul>
    <p v-else-if="!problem" role="status">{{ t('common.loading') }}</p>
  </Dialog>
</template>

<style scoped>
ul {
  list-style: none;
  margin: 0;
  padding: 0;
}
li {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.5rem;
  padding: 0.5rem 0;
  border-bottom: 1px solid var(--border);
}
.what {
  flex: 1;
  display: grid;
  overflow-wrap: anywhere;
}
.dim {
  color: var(--text-dim);
}
.delete {
  color: var(--danger-text);
}
</style>

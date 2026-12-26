<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { api, errorText } from '../api/client'
import { formatNumber, t } from '../i18n'

type Board = { id: number; name: string; admins: string[]; members: number; cards: number }
const boards = ref<Board[] | null>(null)
const people = ref<string[]>([])
const chosen = reactive<Record<number, string>>({})
const problem = ref('')

async function load() {
  try {
    boards.value = await api.get<Board[]>('/tasks/boards')
  } catch (e) {
    problem.value = errorText(e, t('tasks.loadFailed'))
    return
  }
  try {
    people.value = await api.get<string[]>('/tasks/people')
  } catch (e) {
    problem.value = errorText(e, t('tasks.loadFailed'))
  }
}
onMounted(load)

async function run(change: () => Promise<unknown>) {
  problem.value = ''
  try {
    await change()
  } catch (e) {
    problem.value = errorText(e, t('tasks.failed'))
  }
  await load()
}
const appoint = (b: Board) => run(() => api.put(`/tasks/boards/${b.id}/admins/${encodeURIComponent(chosen[b.id])}`))
function destroy(b: Board) {
  if (confirm(t('tasks.confirmDeleteBoard', { name: b.name }))) void run(() => api.delete(`/tasks/boards/${b.id}`))
}
</script>

<template>
  <div>
    <h1>{{ t('tasks.adminTitle') }}</h1>
    <p class="dim">{{ t('tasks.adminIntro') }}</p>
    <p v-if="problem" role="alert" class="error-message">{{ problem }}</p>
    <p v-if="boards && !boards.length" class="dim">{{ t('tasks.adminEmpty') }}</p>
    <div v-else-if="boards" class="table-wrap card">
      <table>
        <thead>
          <tr>
            <th>{{ t('tasks.boardName') }}</th>
            <th>{{ t('tasks.admins') }}</th>
            <th>{{ t('tasks.memberCount') }}</th>
            <th>{{ t('tasks.cardCount') }}</th>
            <th></th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="b in boards" :key="b.id">
            <td><strong dir="auto">{{ b.name }}</strong></td>
            <td><bdi>{{ b.admins.join(', ') || '—' }}</bdi></td>
            <td>{{ formatNumber(b.members) }}</td>
            <td>{{ formatNumber(b.cards) }}</td>
            <td class="actions">
              <select v-model="chosen[b.id]" :aria-label="t('tasks.addPerson')">
                <option :value="undefined">{{ t('tasks.choosePerson') }}</option>
                <option v-for="p in people.filter((p) => !b.admins.includes(p))" :key="p" :value="p">{{ p }}</option>
              </select>
              <button type="button" class="secondary small" :disabled="!chosen[b.id]" @click="appoint(b)">{{ t('tasks.appoint') }}</button>
              <button type="button" class="secondary small delete" @click="destroy(b)">{{ t('tasks.deleteBoard') }}</button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <p v-else-if="!problem" role="status">{{ t('common.loading') }}</p>
  </div>
</template>

<style scoped>
.dim {
  color: var(--text-dim);
}
.table-wrap {
  overflow-x: auto;
}
table {
  width: 100%;
  border-collapse: collapse;
}
th,
td {
  text-align: start;
  padding: 0.55rem 0.75rem;
  border-bottom: 1px solid var(--border);
}
.actions {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem;
  justify-content: flex-end;
}
.delete {
  color: var(--danger-text);
}
</style>

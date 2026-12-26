<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { api, errorText } from '../../api/client'
import { t } from '../../i18n'
import { notice, TASKS } from '../../tasks'

const router = useRouter()
const boards = ref<{ id: number; name: string; admin: boolean }[] | null>(null)
const name = ref('')
const problem = ref('')
const busy = ref(false)

async function load() {
  problem.value = ''
  try {
    boards.value = await api.get(`${TASKS}/boards`)
  } catch {
    problem.value = t('tasks.loadFailed')
  }
}
onMounted(load)
onBeforeUnmount(() => (notice.value = ''))

async function create() {
  if (busy.value || !name.value.trim()) return
  busy.value = true
  problem.value = ''
  try {
    // The first columns are written in the creator's language, then are theirs.
    const columns = [t('tasks.todo'), t('tasks.doing'), t('tasks.done')]
    const made = await api.post<{ id: number }>(`${TASKS}/boards`, { name: name.value, columns })
    await router.push(`/portal/tasks/${made.id}`)
  } catch (e) {
    problem.value = errorText(e, t('tasks.failed'))
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div>
    <h1>{{ t('tasks.title') }}</h1>
    <p class="dim">{{ t('tasks.intro') }}</p>
    <p v-if="notice" role="alert" class="error-message">{{ notice }}</p>
    <p v-if="problem" role="alert" class="error-message">{{ problem }} <button type="button" class="secondary small" @click="load">{{ t('common.retry') }}</button></p>

    <form class="new card" @submit.prevent="create">
      <label for="board-name">{{ t('tasks.boardName') }}</label>
      <input id="board-name" v-model="name" type="text" dir="auto" maxlength="60" required />
      <button type="submit" :disabled="busy">{{ t('tasks.create') }}</button>
    </form>

    <template v-if="boards">
      <p v-if="!boards.length" class="dim">{{ t('tasks.empty') }}</p>
      <ul v-else>
        <li v-for="b in boards" :key="b.id">
          <router-link :to="`/portal/tasks/${b.id}`" class="card"><bdi>{{ b.name }}</bdi></router-link>
        </li>
      </ul>
    </template>
    <p v-else-if="!problem" role="status">{{ t('common.loading') }}</p>
  </div>
</template>

<style scoped>
.dim {
  color: var(--text-dim);
}
.new {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.75rem;
  margin-bottom: 1.25rem;
  padding: 1rem 1.25rem;
}
.new input {
  flex: 1;
  min-width: 12rem;
}
ul {
  list-style: none;
  margin: 0;
  padding: 0;
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(15rem, 1fr));
  gap: 1rem;
}
li a {
  display: block;
  min-height: 5rem;
  padding: 1rem 1.25rem;
  font-weight: 700;
  font-size: 1.05rem;
  color: var(--text);
  overflow-wrap: anywhere;
  border-block-start: 3px solid var(--accent);
}
</style>

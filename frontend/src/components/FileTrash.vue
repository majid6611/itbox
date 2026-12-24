<script setup lang="ts">
import { t, formatDate } from '../i18n'
import { onMounted } from 'vue'
import { useFilesStore } from '../stores/files'

const emit = defineEmits<{ (e: 'back'): void; (e: 'restored', path: string): void }>()
const files = useFilesStore()
onMounted(() => files.loadTrash())

async function restore(id: string) {
  const to = await files.restore(id)
  if (to) emit('restored', to)
}
function when(iso: string) {
  return formatDate(iso, { month: 'short', day: 'numeric', year: 'numeric' })
}
</script>

<template>
  <div class="trash">
    <p><button type="button" class="secondary small" @click="emit('back')"><span class="flip">←</span> {{ t('files.back') }}</button></p>
    <h2>{{ t('files.trash') }}</h2>
    <p class="hint">{{ t('files.trashHint') }}</p>
    <p v-if="files.error" role="alert" class="error">
      {{ files.error }} <button type="button" class="secondary small" @click="files.loadTrash()">{{ t('common.tryAgain') }}</button>
    </p>
    <p v-else-if="files.trash.length === 0" class="empty">{{ t('files.trashEmpty') }}</p>
    <ul v-else class="rows">
      <li v-for="item in files.trash" :key="item.id">
        <div class="name">
          <strong><bdi>{{ item.name }}</bdi></strong>
          <span class="meta">{{ t('files.deletedOn', { date: when(item.deleted) }) }}<template v-if="item.from"> · {{ t('files.from', { place: item.from }) }}</template></span>
        </div>
        <button type="button" class="secondary" @click="restore(item.id)">{{ t('files.restore') }}</button>
      </li>
    </ul>
  </div>
</template>

<style scoped>
.hint,
.meta {
  color: var(--text-dim);
  font-size: 0.9rem;
}
.empty {
  color: var(--text-dim);
  padding: 1.5rem 0;
}
.error {
  background: var(--danger-bg);
  color: var(--danger-text);
  padding: 0.6rem 0.85rem;
  border-radius: 8px;
}
.rows {
  list-style: none;
  padding: 0;
  margin: 0;
  border: 1px solid var(--border);
  border-radius: 10px;
  background: var(--surface);
}
.rows li {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 1rem;
  padding: 0.7rem 1rem;
  border-bottom: 1px solid var(--border);
}
.rows li:last-child {
  border-bottom: 0;
}
.name {
  display: flex;
  flex-direction: column;
  min-width: 0;
}
.name strong {
  overflow-wrap: anywhere;
}
</style>

<script setup lang="ts">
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
  return new Date(iso).toLocaleDateString(undefined, { month: 'short', day: 'numeric', year: 'numeric' })
}
</script>

<template>
  <div class="trash">
    <p><button type="button" class="secondary small" @click="emit('back')">← Back to my files</button></p>
    <h2>Trash</h2>
    <p class="hint">Deleted files stay here for 30 days, then they are gone for good.</p>
    <p v-if="files.error" role="alert" class="error">
      {{ files.error }} <button type="button" class="secondary small" @click="files.loadTrash()">Try again</button>
    </p>
    <p v-else-if="files.trash.length === 0" class="empty">Trash is empty.</p>
    <ul v-else class="rows">
      <li v-for="t in files.trash" :key="t.id">
        <div class="name">
          <strong>{{ t.name }}</strong>
          <span class="meta">deleted {{ when(t.deleted) }}<template v-if="t.from"> · from {{ t.from }}</template></span>
        </div>
        <button type="button" class="secondary" @click="restore(t.id)">Restore</button>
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

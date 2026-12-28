<script setup lang="ts">
// Choose a file (to attach) or a folder (to save into) from the Files area.
import { onMounted, ref } from 'vue'
import { api, errorText } from '../../api/client'
import { t } from '../../i18n'
import type { FileItem } from '../../stores/files'

const props = defineProps<{ folder?: boolean }>()
const emit = defineEmits<{ pick: [path: string, name: string]; cancel: [] }>()
const path = ref('')
const items = ref<FileItem[]>([])
const problem = ref('')
const join = (name: string) => (path.value ? `${path.value}/${name}` : name)

async function open(to: string) {
  problem.value = ''
  try {
    const res = await api.get<{ items: FileItem[] | null }>(`/portal/files?path=${encodeURIComponent(to)}`)
    path.value = to
    items.value = (res.items ?? []).filter((i) => i.dir || !props.folder)
  } catch (e) {
    problem.value = errorText(e, t('mail.filesFailed'))
  }
}
onMounted(() => open(''))
</script>

<template>
  <div class="card picker">
    <p class="where">
      <button v-if="path" type="button" class="secondary" @click="open(path.split('/').slice(0, -1).join('/'))">{{ t('mail.up') }}</button>
      <bdi>{{ path || t('nav.files') }}</bdi>
    </p>
    <p v-if="problem" role="alert" class="error-message">{{ problem }}</p>
    <ul>
      <li v-for="i in items" :key="i.name">
        <button type="button" class="secondary" @click="i.dir ? open(join(i.name)) : emit('pick', join(i.name), i.name)">
          {{ i.dir ? '📁' : '📄' }} <bdi>{{ i.label || i.name }}</bdi>
        </button>
      </li>
    </ul>
    <p class="actions">
      <button v-if="folder && path" type="button" @click="emit('pick', path, '')">{{ t('mail.saveHere') }}</button>
      <button type="button" class="secondary" @click="emit('cancel')">{{ t('common.cancel') }}</button>
    </p>
  </div>
</template>

<style scoped>
.picker { padding: 0.75rem; margin: 0.5rem 0; }
.where { display: flex; gap: 0.5rem; align-items: center; margin: 0 0 0.5rem; }
ul { list-style: none; margin: 0; padding: 0; max-height: 14rem; overflow: auto; }
li button { width: 100%; text-align: start; margin-bottom: 2px; }
.actions { display: flex; gap: 0.5rem; margin: 0.5rem 0 0; }
</style>

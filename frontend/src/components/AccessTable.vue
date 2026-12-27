<script setup lang="ts">
// Which modules each group may use. Every box starts ticked: only the unticked
// ones are stored, so a new group or module needs nothing doing.
import { computed, ref, watch } from 'vue'
import { api, errorText } from '../api/client'
import { t } from '../i18n'
import { moduleName } from '../i18n/modules'

const props = defineProps<{ groups: string[] }>()

interface Off { group: string; module: string }
const modules = ref<{ id: string; name: string }[]>([])
const off = ref(new Set<string>())
const loaded = ref(false)
const saving = ref(false)
const saved = ref(false)
const error = ref('')

const key = (group: string, module: string) => JSON.stringify([group, module])
const label = (m: { id: string; name: string }) => (m.id === 'fileshare-webdav' ? t('moduleAccess.files') : moduleName(m))
const shown = computed(() => loaded.value && props.groups.length > 0 && modules.value.length > 0)

async function load() {
  error.value = ''
  saved.value = false
  try {
    const res = await api.get<{ modules: { id: string; name: string }[]; off: Off[] }>('/access')
    modules.value = res.modules
    off.value = new Set(res.off.map((o) => key(o.group, o.module)))
    loaded.value = true
  } catch (e) {
    error.value = errorText(e, t('moduleAccess.loadFailed'))
  }
}
// A group added or removed changes the rows.
watch(() => props.groups.join('\n'), load, { immediate: true })

function toggle(group: string, module: string, ticked: boolean) {
  saved.value = false
  if (ticked) off.value.delete(key(group, module))
  else off.value.add(key(group, module))
}

async function save() {
  saving.value = true
  saved.value = false
  error.value = ''
  const list: Off[] = []
  for (const group of props.groups) {
    for (const m of modules.value) {
      if (off.value.has(key(group, m.id))) list.push({ group, module: m.id })
    }
  }
  try {
    await api.put('/access', { off: list })
    saved.value = true
  } catch (e) {
    error.value = errorText(e, t('moduleAccess.saveFailed'))
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <section v-if="shown || error">
    <h2>{{ t('moduleAccess.title') }}</h2>
    <form v-if="shown" @submit.prevent="save">
      <div class="scroll">
        <table class="users-table">
          <thead>
            <tr>
              <th>{{ t('common.name') }}</th>
              <th v-for="m in modules" :key="m.id">{{ label(m) }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="g in groups" :key="g">
              <th scope="row">{{ g }}</th>
              <td v-for="m in modules" :key="m.id">
                <input
                  type="checkbox"
                  :aria-label="`${g}: ${label(m)}`"
                  :checked="!off.has(key(g, m.id))"
                  :disabled="saving"
                  @change="toggle(g, m.id, ($event.target as HTMLInputElement).checked)"
                />
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <p class="hint">{{ t('moduleAccess.note') }}</p>
      <button type="submit" :disabled="saving">{{ saving ? t('moduleAccess.saving') : t('moduleAccess.save') }}</button>
      <span v-if="saved" role="status" class="hint">{{ t('moduleAccess.saved') }}</span>
    </form>
    <p v-if="error" role="alert" class="failed">{{ error }} <button v-if="!shown" type="button" @click="load">{{ t('common.retry') }}</button></p>
  </section>
</template>

<style scoped>
.scroll {
  overflow-x: auto;
}
tbody th {
  text-align: start;
  font-weight: 600;
}
.hint {
  color: var(--text-dim);
  font-size: 0.9rem;
}
button + .hint {
  margin-inline-start: 0.75rem;
}
.failed {
  color: var(--danger-text, #b42318);
}
</style>

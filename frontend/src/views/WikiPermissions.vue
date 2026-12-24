<script setup lang="ts">
import { t } from '../i18n'
import { useUnsavedChanges } from '../utils/useUnsavedChanges'
import { computed, onMounted, ref, watch } from 'vue'
import { useWikiAdminStore } from '../stores/wikiAdmin'
import { useGroupsStore } from '../stores/groups'
import { useModulesStore } from '../stores/modules'
import type { WikiPermissionRule } from '../api/types'

const wikiAdmin = useWikiAdminStore()
const groups = useGroupsStore()
const modules = useModulesStore()
const wikiReady = computed(() => modules.statuses['wiki']?.status === 'running')
const selectedPath = ref('')
const draft = ref<WikiPermissionRule[]>([])
const saving = ref(false)
const saved = ref(false)

const loading = ref(true)
const loadFailed = ref(false)
const reading = ref(false)
const rulesFailed = ref(false)
const saveFailed = ref(false)
const original = ref<WikiPermissionRule[]>([])
const dirty = computed(() => JSON.stringify(original.value) !== JSON.stringify(draft.value))
const canLeave = useUnsavedChanges(dirty, saving)
const unused = computed(() => groups.groups.filter(g => !draft.value.some(r => r.group === g.name)))
watch(draft, () => {
  saved.value = false
  saveFailed.value = false
}, { deep: true })

async function load() {
  loading.value = true
  loadFailed.value = false
  try {
    await modules.fetchAll()
    if (!wikiReady.value) return
    await Promise.all([wikiAdmin.fetchPages(), groups.fetchAll()])
    loadFailed.value = !groups.available
  } catch {
    loadFailed.value = true
  } finally {
    loading.value = false
  }
}
onMounted(load)

async function selectPage(path: string) {
  if (reading.value || (path === selectedPath.value && !rulesFailed.value) || !canLeave()) return
  selectedPath.value = path
  reading.value = true
  rulesFailed.value = false
  original.value = []
  draft.value = []
  try {
    await wikiAdmin.fetchRules(path)
    original.value = wikiAdmin.rules
    draft.value = original.value.map(r => ({ ...r }))
  } catch {
    rulesFailed.value = true
  } finally {
    reading.value = false
  }
}

function addRule() {
  const group = unused.value[0]
  if (group) draft.value.push({ group: group.name, access: 'read' })
}

async function save() {
  if (!dirty.value || reading.value || rulesFailed.value || saving.value) return
  if (!draft.value.length && !confirm(t('wikiPerms.removeAll'))) return
  saving.value = true
  saveFailed.value = false
  try {
    const rules = draft.value.map(r => ({ ...r }))
    await wikiAdmin.saveRules(selectedPath.value, rules)
    original.value = rules
    saved.value = true
  } catch {
    saveFailed.value = true
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <div>
    <h1>{{ t('wikiPerms.title') }}</h1>
    <p class="hint">{{ t('wikiPerms.lead') }}</p>

    <p v-if="loading" role="status">{{ t('wikiPerms.loading') }}</p>
    <div v-else-if="loadFailed" role="alert">
      {{ t('wikiPerms.loadFailed') }}
      <button @click="load">{{ t('common.retry') }}</button>
    </div>
    <p v-else-if="modules.statuses.wiki?.status === 'stopped'" class="hint">{{ t('wikiPerms.disabled') }} <router-link to="/modules">{{ t('wikiPerms.openStore') }}</router-link></p>
    <p v-else-if="modules.statuses.wiki?.status === 'error'" role="alert">{{ t('wikiPerms.failed') }} <router-link to="/modules">{{ t('wikiPerms.openStore') }}</router-link></p>
    <p v-else-if="!wikiReady" class="hint">
      {{ modules.statuses['wiki']?.status === 'installing'
        ? t('wikiPerms.installing')
        : t('wikiPerms.notInstalled') }}
    </p>
    <div v-else class="layout">
      <ul class="page-list">
        <li v-for="p in wikiAdmin.pages" :key="p.id">
          <button :disabled="reading || saving" :class="{ active: p.path === selectedPath }" @click="selectPage(p.path)">
            <bdi>{{ p.path }}</bdi>
          </button>
        </li>
      </ul>
      <p v-if="!wikiAdmin.loading && wikiAdmin.pages.length === 0" class="hint">{{ t('wikiPerms.noPages') }}</p>

      <div v-if="selectedPath" class="rules-panel">
        <h2><bdi>{{ selectedPath }}</bdi></h2>
        <p v-if="reading" role="status">{{ t('wikiPerms.loadingRules') }}</p>
        <div v-else-if="rulesFailed" role="alert">
          {{ t('wikiPerms.rulesFailed') }}
          <button @click="selectPage(selectedPath)">{{ t('common.retry') }}</button>
        </div>
        <template v-else>
          <p class="hint">{{ draft.length ? t('wikiPerms.onlyListed') : t('wikiPerms.openToAll') }}</p>
          <div v-for="(rule, i) in draft" :key="i" class="rule-row">
            <select v-model="rule.group" :disabled="saving" :aria-label="t('wikiPerms.group')">
              <option v-if="!groups.groups.some(g => g.name === rule.group)" :value="rule.group">{{ t('wikiPerms.unavailableGroup', { name: rule.group }) }}</option>
              <option v-for="g in groups.groups" :disabled="g.name !== rule.group && !unused.includes(g)" :key="g.name" :value="g.name">{{ g.name }}</option>
            </select>
            <select v-model="rule.access" :disabled="saving" :aria-label="t('wikiPerms.access')">
              <option value="read">{{ t('wikiPerms.read') }}</option>
              <option value="write">{{ t('wikiPerms.readWrite') }}</option>
            </select>
            <button class="secondary" :disabled="saving" @click="draft.splice(i, 1)">{{ t('common.remove') }}</button>
          </div>
          <button class="secondary" :disabled="saving || !unused.length" @click="addRule">{{ t('wikiPerms.addRule') }}</button>
          <div class="save-row">
            <button :disabled="saving || !dirty" @click="save">{{ saving ? t('common.saving') : t('common.save') }}</button>
            <span v-if="saved" role="status" class="saved">{{ t('common.saved') }}</span>
          </div>
          <p v-if="saveFailed" role="alert">{{ t('wikiPerms.saveFailed') }}</p>
        </template>
      </div>
    </div>
  </div>
</template>

<style scoped>
h1 {
  margin-bottom: 0.75rem;
}
.hint {
  font-size: 0.9rem;
  color: var(--text-dim);
  max-width: 40rem;
  margin-bottom: 1.5rem;
  line-height: 1.55;
}
.layout {
  display: flex;
  gap: 2rem;
}
.page-list {
  list-style: none;
  padding: 0;
  margin: 0;
  min-width: 16rem;
}
.page-list button {
  display: block;
  width: 100%;
  text-align: start;
  background: none;
  border: none;
  padding: 0.4rem 0.6rem;
  cursor: pointer;
  color: var(--text);
  font-weight: 400;
  border-radius: 6px;
  font-size: 0.88rem;
}
.page-list button:hover {
  background: var(--surface-hover);
}
.page-list button.active {
  background: var(--accent-soft);
  color: var(--accent);
  font-weight: 600;
}
.rules-panel {
  flex: 1;
  max-width: 28rem;
}
.rules-panel h2 {
  font-size: 1rem;
}
.rule-row {
  display: flex;
  gap: 0.5rem;
  margin-bottom: 0.5rem;
  align-items: center;
}
.save-row {
  display: flex;
  align-items: center;
  gap: 0.75rem;
  margin-top: 1rem;
}
.saved {
  color: var(--success-text);
  font-size: 0.85rem;
  font-weight: 600;
}
</style>

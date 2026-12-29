<script setup lang="ts">
import { t, formatDate, formatSize } from '../i18n'
import { computed, nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import Icon from './Icon.vue'
import FileTrash from './FileTrash.vue'
import { useRouter } from 'vue-router'
import { convertible, editable, itemPath, useFilesStore, type DocumentKind, type FileItem } from '../stores/files'
import { usePortalModulesStore } from '../stores/portalModules'
import { itemsFromDrop, itemsFromFileList, MAX_FILES, type UploadItem } from '../utils/dropEntries'

const files = useFilesStore()
const router = useRouter()
const modules = usePortalModulesStore()
// The editor needs both the Office module and the file share.
const officeOn = computed(() => !!modules.modules.office && !!modules.fileshareHostname)
const opensInEditor = (item: FileItem) => officeOn.value && !item.dir && editable(item.name)
const converts = (item: FileItem) => officeOn.value && !item.dir && convertible(item.name)
const converting = ref(false)
async function convertAndOpen(item: FileItem) {
  if (converting.value || !window.confirm(t('files.convertAsk', { name: shownName(item) }))) return
  converting.value = true
  notice.value = t('files.converting', { name: shownName(item) })
  const path = await files.convert(pathOf(item))
  converting.value = false
  notice.value = ''
  if (path) router.push(editorRoute(path))
}
const view = ref<'files' | 'trash'>('files')
const query = ref('')
const notice = ref('')
const dragging = ref(false)
const picker = ref<HTMLInputElement | null>(null)
const folderPicker = ref<HTMLInputElement | null>(null)

let timer: ReturnType<typeof setTimeout> | undefined
function onSearchInput() {
  clearTimeout(timer)
  timer = setTimeout(() => files.search(query.value), 250)
}
function clearSearch() {
  clearTimeout(timer)
  query.value = ''
  files.search('')
}
onMounted(() => files.open(files.path))
onBeforeUnmount(() => clearTimeout(timer))

const searching = computed(() => files.results !== null)
const rows = computed(() => files.results ?? files.items)
const atTop = computed(() => files.path === '' && !searching.value)

const crumbs = computed(() => {
  const out = [{ label: t('nav.files'), path: '' }]
  const segs = files.path ? files.path.split('/') : []
  segs.forEach((seg, i) => out.push({ label: i === 0 ? (files.labels[seg] ?? seg) : seg, path: segs.slice(0, i + 1).join('/') }))
  return out
})

const pathOf = (item: FileItem) => itemPath(files.path, item, searching.value)
const shownName = (item: FileItem) => item.label ?? (searching.value ? item.name.split('/').pop()! : item.name)
function whereIs(item: FileItem) {
  const parts = item.name.split('/').slice(0, -1)
  if (parts.length) parts[0] = files.labels[parts[0]] ?? parts[0]
  return parts.join(' › ')
}
// The assistant reads these; it checks the file again with the person's own access.
const askable = (item: FileItem) => !!modules.modules['ai-assistant'] && !item.dir && /\.(pdf|docx|txt|md)$/i.test(item.name)
const askAbout = (item: FileItem) => ({ name: 'portal-assistant', query: { file: pathOf(item) } })
const downloadUrl = (item: FileItem) => `/api/portal/files/download?path=${encodeURIComponent(pathOf(item))}`

function go(path: string) {
  notice.value = ''
  clearSearch()
  files.open(path)
}
function openItem(item: FileItem) {
  if (!item.dir) return
  go(pathOf(item))
}

const editorRoute = (path: string) => ({ name: 'portal-office', query: { path } })

// ---- new document ----
const writing = ref(false)
const docKind = ref<DocumentKind>('docx')
const docName = ref('')
async function startDocument() {
  writing.value = true
  creating.value = false
  docName.value = ''
  await nextTick()
  document.getElementById('new-document-name')?.focus()
}
async function makeDocument() {
  const name = docName.value.trim()
  if (!name) return
  writing.value = false
  notice.value = ''
  const path = await files.newDocument(docKind.value, name)
  if (path) router.push(editorRoute(path))
}

const when = (iso?: string) => (iso ? formatDate(iso, { month: 'short', day: 'numeric', year: 'numeric' }) : '')

// ---- upload ----
async function send(items: UploadItem[], folders: string[] = [], truncated = false) {
  if (searching.value) return
  if (atTop.value) {
    notice.value = t('files.topHint')
    return
  }
  if (!items.length && !folders.length) return
  notice.value = ''
  await files.uploadItems(items, folders)
  if (truncated) notice.value = t('files.onlyFirst', { max: MAX_FILES })
}
function onPick(e: Event) {
  const input = e.target as HTMLInputElement
  const list = Array.from(input.files ?? [])
  input.value = ''
  send(itemsFromFileList(list))
}

// A counter, not a flag: moving over a child element fires dragleave on the
// one just left, which would make the "drop here" outline flicker off.
let dragDepth = 0
const carriesFiles = (e: DragEvent) => Array.from(e.dataTransfer?.types ?? []).includes('Files')
function onDragEnter(e: DragEvent) {
  if (!carriesFiles(e)) return
  dragDepth++
  dragging.value = true
}
function onDragLeave() {
  dragDepth = Math.max(0, dragDepth - 1)
  if (dragDepth === 0) dragging.value = false
}
async function onDrop(e: DragEvent) {
  dragDepth = 0
  dragging.value = false
  if (!e.dataTransfer || searching.value) return
  // Read the drop right now: the browser empties it as soon as this handler yields.
  const dropped = itemsFromDrop(e.dataTransfer)
  const r = await dropped
  await send(r.items, r.folders, r.truncated)
}

// ---- new folder / rename ----
const creating = ref(false)
const folderName = ref('')
async function startFolder() {
  creating.value = true
  folderName.value = ''
  await nextTick()
  document.getElementById('new-folder-name')?.focus()
}
async function makeFolder() {
  const name = folderName.value.trim()
  if (!name) return
  creating.value = false
  notice.value = ''
  await files.newFolder(name)
}
const renaming = ref<string | null>(null)
const renameText = ref('')
async function startRename(item: FileItem) {
  renaming.value = pathOf(item)
  renameText.value = shownName(item)
  await nextTick()
  document.getElementById('rename-name')?.focus()
}
async function doRename(item: FileItem) {
  const name = renameText.value.trim()
  renaming.value = null
  if (!name || name === shownName(item)) return
  notice.value = ''
  await files.rename(item, name)
}
async function doDelete(item: FileItem) {
  notice.value = ''
  const before = files.error
  await files.remove(item)
  if (files.error === before || files.error === '') notice.value = t('files.movedToTrash', { name: shownName(item) })
}
function openTrash() {
  notice.value = ''
  view.value = 'trash'
}
async function restored(path: string) {
  notice.value = t('files.restoredTo', { place: path.split('/').slice(0, -1).join(' › ') || t('files.yourFiles') })
}
</script>

<template>
  <FileTrash v-if="view === 'trash'" @back="view = 'files'; files.open(files.path)" @restored="restored" />
  <div
    v-else
    class="browser"
    :class="{ dragging }"
    @dragenter.prevent="onDragEnter"
    @dragover.prevent
    @dragleave.prevent="onDragLeave"
    @drop.prevent="onDrop"
  >
    <div class="toolbar">
      <template v-if="!atTop && !searching">
        <button type="button" :disabled="files.uploading" @click="picker?.click()">{{ t('files.uploadFiles') }}</button>
        <button type="button" class="secondary" :disabled="files.uploading" @click="folderPicker?.click()">{{ t('files.uploadFolder') }}</button>
        <button type="button" class="secondary" @click="startFolder">{{ t('files.newFolder') }}</button>
        <button v-if="officeOn" type="button" class="secondary" @click="startDocument">{{ t('files.newDocument') }}</button>
        <input ref="picker" type="file" multiple hidden :aria-label="t('files.chooseFiles')" @change="onPick" />
        <input ref="folderPicker" type="file" webkitdirectory hidden :aria-label="t('files.chooseFolder')" @change="onPick" />
      </template>
      <label class="search">
        <Icon name="search" :size="16" />
        <input v-model="query" type="search" :placeholder="t('files.searchByName')" :aria-label="t('files.searchByName')" @input="onSearchInput" />
      </label>
      <button type="button" class="secondary" @click="openTrash">{{ t('files.trash') }}</button>
    </div>

    <nav v-if="!searching" class="crumbs" :aria-label="t('files.folder')">
      <template v-for="(c, i) in crumbs" :key="c.path">
        <span v-if="i" class="sep">›</span>
        <strong v-if="i === crumbs.length - 1"><bdi>{{ c.label }}</bdi></strong>
        <a v-else href="#" @click.prevent="go(c.path)"><bdi>{{ c.label }}</bdi></a>
      </template>
    </nav>
    <p v-else class="crumbs">
      {{ t('files.resultsFor', { query: query.trim() }) }}
      <button type="button" class="secondary small" @click="clearSearch">{{ t('files.clearSearch') }}</button>
    </p>

    <p v-if="files.error" role="alert" class="error">
      {{ files.error }} <button type="button" class="secondary small" @click="files.refresh()">{{ t('common.tryAgain') }}</button>
    </p>
    <p v-if="notice" role="status" class="notice">{{ notice }}</p>
    <p v-if="files.uploading" role="status" class="notice">
      <template v-if="files.progress.total">{{ t('files.uploadingOf', { current: Math.min(files.progress.done + 1, files.progress.total), total: files.progress.total, name: files.progress.current }) }}</template>
      <template v-else>{{ t('wikiTools.uploading') }}</template>
    </p>

    <form v-if="creating" class="inline" @submit.prevent="makeFolder">
      <input id="new-folder-name" v-model="folderName" :placeholder="t('files.folderName')" :aria-label="t('files.folderName')" dir="auto" maxlength="255" />
      <button type="submit">{{ t('common.create') }}</button>
      <button type="button" class="secondary" @click="creating = false">{{ t('common.cancel') }}</button>
    </form>

    <form v-if="writing && !atTop && !searching" class="inline" @submit.prevent="makeDocument">
      <select v-model="docKind" :aria-label="t('files.documentType')">
        <option value="docx">{{ t('files.kindDocx') }}</option>
        <option value="xlsx">{{ t('files.kindXlsx') }}</option>
        <option value="pptx">{{ t('files.kindPptx') }}</option>
      </select>
      <input id="new-document-name" v-model="docName" :placeholder="t('files.documentName')" :aria-label="t('files.documentName')" dir="auto" maxlength="250" />
      <button type="submit">{{ t('common.create') }}</button>
      <button type="button" class="secondary" @click="writing = false">{{ t('common.cancel') }}</button>
    </form>

    <p v-if="files.loading && rows.length === 0" class="hint">{{ t('common.loading') }}</p>
    <p v-else-if="rows.length === 0 && !files.error" class="empty">
      <template v-if="searching">{{ t('files.noName') }}</template>
      <template v-else-if="atTop">{{ t('files.nothingYet') }}</template>
      <template v-else>{{ t('files.emptyFolder') }}</template>
    </p>
    <p v-if="searching && files.partial" class="hint">{{ t('files.partial') }}</p>

    <div v-if="rows.length" class="list">
    <div class="head" aria-hidden="true">
      <span class="name">{{ t('files.colName') }}</span>
      <span class="size">{{ t('files.colSize') }}</span>
      <span class="when">{{ t('files.colModified') }}</span>
      <span class="actions"></span>
    </div>
    <ul class="rows">
      <li v-for="item in rows" :key="pathOf(item)">
        <Icon :name="item.dir ? 'folder' : 'file'" :size="20" class="kind" />
        <form v-if="renaming === pathOf(item)" class="inline grow" @submit.prevent="doRename(item)">
          <input id="rename-name" v-model="renameText" :aria-label="t('files.newName')" dir="auto" maxlength="255" />
          <button type="submit">{{ t('common.save') }}</button>
          <button type="button" class="secondary" @click="renaming = null">{{ t('common.cancel') }}</button>
        </form>
        <template v-else>
          <div class="name">
            <a v-if="item.dir" href="#" @click.prevent="openItem(item)"><bdi>{{ shownName(item) }}</bdi></a>
            <router-link v-else-if="opensInEditor(item)" :to="editorRoute(pathOf(item))"><bdi>{{ shownName(item) }}</bdi></router-link>
            <a v-else-if="converts(item)" href="#" @click.prevent="convertAndOpen(item)"><bdi>{{ shownName(item) }}</bdi></a>
            <a v-else :href="downloadUrl(item)" download><bdi>{{ shownName(item) }}</bdi></a>
            <span v-if="searching" class="meta">{{ t('files.in', { place: whereIs(item) }) }}</span>
          </div>
          <span class="meta size">{{ item.dir ? '' : formatSize(item.size) }}</span>
          <span class="meta when">{{ when(item.modified) }}</span>
          <span v-if="!item.label" class="actions">
            <router-link v-if="askable(item)" class="button secondary small" :to="askAbout(item)">{{ t('files.ask') }}</router-link>
            <a v-if="!item.dir" class="button secondary small" :href="downloadUrl(item)" download>{{ t('common.download') }}</a>
            <button type="button" class="secondary small" @click="startRename(item)">{{ t('wiki.rename') }}</button>
            <button type="button" class="secondary small" @click="doDelete(item)">{{ t('common.delete') }}</button>
          </span>
        </template>
      </li>
    </ul>
    </div>
    <p v-if="dragging" class="drop">{{ atTop ? t('files.topHint') : t('files.dropHere') }}</p>
  </div>
</template>

<style scoped>
.browser {
  position: relative;
}
.toolbar {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem;
  align-items: center;
  margin-bottom: 0.9rem;
}
.search {
  display: flex;
  align-items: center;
  gap: 0.4rem;
  flex: 0 1 20rem;
  min-width: 12rem;
  margin-inline-start: auto;
  border: 1px solid var(--border-strong);
  border-radius: 8px;
  background: var(--surface);
  padding: 0 0.6rem;
}
.search input {
  border: 0;
  outline: 0;
  background: transparent;
  flex: 1;
  min-height: 38px;
}
.crumbs {
  margin: 0 0 0.8rem;
  color: var(--text-dim);
}
.sep {
  margin: 0 0.35rem;
}
.error {
  background: var(--danger-bg);
  color: var(--danger-text);
  padding: 0.6rem 0.85rem;
  border-radius: 8px;
}
.notice {
  background: var(--success-bg);
  color: var(--success-text);
  padding: 0.6rem 0.85rem;
  border-radius: 8px;
}
.hint,
.meta {
  color: var(--text-dim);
  font-size: 0.9rem;
}
.empty {
  color: var(--text-dim);
  padding: 2rem 0;
  text-align: center;
}
.inline {
  display: flex;
  gap: 0.5rem;
  align-items: center;
  margin: 0 0 0.8rem;
}
.inline.grow {
  flex: 1;
  margin: 0;
}
.inline input {
  flex: 1;
  min-width: 0;
}
.list {
  border: 1px solid var(--border);
  border-radius: 12px;
  background: var(--surface);
  box-shadow: var(--shadow-card);
  overflow: hidden;
}
.rows {
  list-style: none;
  padding: 0;
  margin: 0;
}
.head {
  display: flex;
  gap: 0.75rem;
  padding: 0.6rem 1rem;
  padding-inline-start: calc(1rem + 20px + 0.75rem);
  border-bottom: 1px solid var(--border);
  background: var(--bg);
  font-size: 0.78rem;
  font-weight: 600;
  color: var(--text-dim);
}
.rows li:hover {
  background: var(--surface-hover);
}
.rows li {
  display: flex;
  align-items: center;
  gap: 0.75rem;
  padding: 0.6rem 1rem;
  border-bottom: 1px solid var(--border);
}
.rows li:last-child {
  border-bottom: 0;
}
.kind {
  color: var(--text-dim);
  flex: none;
}
.name {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
}
.name a {
  overflow-wrap: anywhere;
  font-weight: 600;
}
.size {
  width: 6rem;
  text-align: end;
}
.when {
  width: 9rem;
}
.actions {
  width: 17rem;
  justify-content: flex-end;
  display: flex;
  gap: 0.35rem;
  flex: none;
}
/* Row actions stay quiet until wanted: a list is for reading names. */
.rows .actions .button,
.rows .actions button {
  min-height: 30px;
  padding: 0.25rem 0.6rem;
  font-size: 0.82rem;
  background: transparent;
  border: 1px solid transparent;
  box-shadow: none;
  color: var(--text-dim);
}
.rows .actions .button:hover,
.rows .actions button:hover:not(:disabled) {
  background: var(--surface);
  border-color: var(--border-strong);
  color: var(--text);
}
.rows li {
  min-height: 3rem;
}
.button {
  display: inline-flex;
  align-items: center;
  text-decoration: none;
}
.dragging .list,
.dragging .empty {
  outline: 2px dashed var(--accent);
  outline-offset: 4px;
}
.drop {
  text-align: center;
  color: var(--accent);
  font-weight: 600;
}
@media (max-width: 640px) {
  .when,
  .size,
  .head {
    display: none;
  }
  .rows li {
    flex-wrap: wrap;
  }
  .search {
    flex-basis: 100%;
    margin-inline-start: 0;
  }
  .actions {
    width: 100%;
    justify-content: flex-end;
  }
}
</style>

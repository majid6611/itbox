<script setup lang="ts">
import { t, formatDateTime, formatSize } from '../../i18n'
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { onBeforeRouteLeave, onBeforeRouteUpdate, useRoute, useRouter } from 'vue-router'
import { EditorContent, useEditor } from '@tiptap/vue-3'
import StarterKit from '@tiptap/starter-kit'
import Link from '@tiptap/extension-link'
import Placeholder from '@tiptap/extension-placeholder'
import Image from '@tiptap/extension-image'
import Underline from '@tiptap/extension-underline'
import Table from '@tiptap/extension-table'
import TableRow from '@tiptap/extension-table-row'
import TableHeader from '@tiptap/extension-table-header'
import TableCell from '@tiptap/extension-table-cell'
import { useWikiStore } from '../../stores/wiki'
import WikiTreeNode, { type WikiTreeNodeData } from '../../components/WikiTreeNode.vue'
import WikiToolbar from '../../components/WikiToolbar.vue'
import { ApiError } from '../../api/client'
import type { WikiPageSummary } from '../../api/types'

const route = useRoute()
const router = useRouter()
const wiki = useWikiStore()

const activePath = computed(() => {
  const raw = route.params.pathMatch
  return Array.isArray(raw) ? raw.join('/') : raw ?? ''
})

const editing = ref(false)
// True once the editor has unsaved changes — leaving the page (another page
// in the tree, another tab, closing the window) then asks first instead of
// silently throwing the work away.
const dirty = ref(false)
const conflict = ref(false)
const saveError = ref('')
const newPageError = ref('')
const showHistory = ref(false)
const showNewPage = ref(false)
const newPage = ref({ path: '', title: '' })
const titleDraft = ref('')
const saving = ref(false)
const uploadBusy = ref(false)
const uploadError = ref('')
const previewRevisionId = ref<number | null>(null)
const previewContent = ref('')
const notFound = ref(false)
const fileInput = ref<HTMLInputElement | null>(null)
const searchQuery = ref('')
const searchResults = ref<WikiPageSummary[]>([])
const searching = ref(false)
const showRename = ref(false)
const renamePath = ref('')

// Shared by both editor instances below — a historical revision can
// contain images/tables too, so the read-only preview editor needs the same
// node types registered or ProseMirror's parser (see next comment) would
// silently drop them when displaying an old version.
const contentExtensions = [
  StarterKit,
  Link.configure({ protocols: ['http', 'https'] }),
  Image,
  Underline,
  Table.configure({ resizable: false }),
  TableRow,
  TableHeader,
  TableCell,
]

// Uploads a dropped/pasted/toolbar-picked image through the exact same
// attachment endpoint the "Files" section uses, then returns the URL to
// embed. Requires the page to already exist (it always does by the time
// you're editing — a new page is created with empty content first).
async function uploadImageFile(file: File): Promise<string> {
  saveError.value = ''
  try {
    const attachment = await wiki.uploadAttachment(activePath.value, file)
    return `/api/portal/wiki/attachments/${attachment.id}`
  } catch (e) {
    saveError.value = t('wiki.uploadFailed')
    throw e
  }
}

// Content is always rendered through this Tiptap/ProseMirror instance,
// never via v-html — ProseMirror's HTML parser only keeps tags/marks its
// schema knows about, which strips <script> and other injected markup.
// Wiki content is shared between employees with no server-side sanitizer,
// so this is the thing standing between one employee's page and stored XSS
// against another's session.
const editor = useEditor({
  extensions: [...contentExtensions, Placeholder.configure({ placeholder: () => t('wiki.writeSomething') })],
  editable: false,
  content: '',
  onUpdate: () => {
    if (editing.value) dirty.value = true
  },
  editorProps: {
    handleDrop(view, event, _slice, moved) {
      if (moved) return false // internal drag (e.g. reordering selection), not a file drop
      const files = Array.from(event.dataTransfer?.files ?? []).filter((f) => f.type.startsWith('image/'))
      if (!files.length) return false
      event.preventDefault()
      const coords = view.posAtCoords({ left: event.clientX, top: event.clientY })
      const pos = coords?.pos ?? view.state.selection.from
      for (const file of files) {
        uploadImageFile(file).then((src) => {
          const node = view.state.schema.nodes.image.create({ src })
          view.dispatch(view.state.tr.insert(pos, node))
        })
      }
      return true
    },
    handlePaste(_view, event) {
      const item = Array.from(event.clipboardData?.items ?? []).find((i) => i.type.startsWith('image/'))
      const file = item?.getAsFile()
      if (!file) return false
      event.preventDefault()
      uploadImageFile(file).then((src) => {
        editor.value?.chain().focus().setImage({ src }).run()
      })
      return true
    },
  },
})

// Same reasoning as `editor` above — old revisions are also rendered
// through ProseMirror's schema-constrained parser rather than v-html, so a
// malicious historical revision can't execute script when previewed either.
const previewEditor = useEditor({
  extensions: contentExtensions,
  editable: false,
  content: '',
})

onBeforeUnmount(() => {
  editor.value?.destroy()
  previewEditor.value?.destroy()
})

// The tree is built from every path segment, not just full page paths, so
// "engineering/onboarding/setup-guide" shows as nested folders even though
// only the full path is a real, clickable page.
const tree = computed<WikiTreeNodeData[]>(() => {
  const root: WikiTreeNodeData[] = []
  const index = new Map<string, WikiTreeNodeData>()
  for (const p of wiki.pages) {
    const parts = p.path.split('/')
    let path = ''
    let siblings = root
    for (let i = 0; i < parts.length; i++) {
      path = path ? `${path}/${parts[i]}` : parts[i]
      let node = index.get(path)
      if (!node) {
        node = { name: parts[i], fullPath: path, children: [] }
        index.set(path, node)
        siblings.push(node)
      }
      if (i === parts.length - 1) node.page = p as WikiPageSummary
      siblings = node.children
    }
  }
  return root
})

// Set right before navigating to a freshly-created page, so loadPage below
// knows to land in edit mode once its fetch resolves — router.push()
// doesn't wait for this watcher's async fetch to finish, so setting
// `editing` before navigating and letting loadPage unconditionally reset it
// afterward loses the race and silently drops back to read-only.
const pendingEditPath = ref<string | null>(null)

async function loadPage(path: string) {
  dirty.value = false
  conflict.value = false
  saveError.value = ''
  uploadError.value = ''
  showHistory.value = false
  previewRevisionId.value = null
  notFound.value = false
  if (!path) {
    editing.value = false
    wiki.current = null
    editor.value?.commands.setContent('')
    return
  }
  try {
    await wiki.fetchPage(path)
    titleDraft.value = wiki.current?.title ?? ''
    editor.value?.commands.setContent(wiki.current?.content ?? '')
    const startEditing = pendingEditPath.value === path
    pendingEditPath.value = null
    editing.value = startEditing
    editor.value?.setEditable(startEditing)
  } catch {
    editing.value = false
    notFound.value = true
    wiki.current = null
  }
}

watch(activePath, (p) => loadPage(p), { immediate: true })

const moduleUnavailable = ref(false)

async function refreshPages() {
  try {
    await wiki.fetchPages()
  } catch {
    // Most likely the wiki module isn't installed — its path route
    // wouldn't exist, so this request 404s before ever reaching it.
    moduleUnavailable.value = true
  }
}
refreshPages()

function startEdit() {
  editing.value = true
  editor.value?.setEditable(true)
}

function cancelEdit() {
  if (dirty.value && !confirm(t('wiki.confirmDiscard'))) return
  editing.value = false
  dirty.value = false
  conflict.value = false
  saveError.value = ''
  editor.value?.setEditable(false)
  editor.value?.commands.setContent(wiki.current?.content ?? '')
  titleDraft.value = wiki.current?.title ?? ''
}

watch(titleDraft, (t) => {
  if (editing.value && t !== (wiki.current?.title ?? '')) dirty.value = true
})

async function save() {
  if (!editor.value || !wiki.current) return
  saving.value = true
  saveError.value = ''
  try {
    await wiki.savePage(activePath.value, titleDraft.value, editor.value.getHTML(), wiki.current.revision_id)
    await wiki.fetchPage(activePath.value)
    editing.value = false
    dirty.value = false
    conflict.value = false
    editor.value.setEditable(false)
    wiki.fetchRecent().catch(() => {})
    if (showHistory.value) await wiki.fetchRevisions(activePath.value)
  } catch (e) {
    if (e instanceof ApiError && e.status === 409) conflict.value = true
    else saveError.value = t('wiki.saveFailed')
  } finally {
    saving.value = false
  }
}

// Someone else saved while this person was editing. Their own text is still
// in the editor; they choose to replace the other version with it, or to
// give theirs up and read the other version.
async function overwriteConflict() {
  const mine = editor.value?.getHTML() ?? ''
  const title = titleDraft.value
  try {
    await wiki.fetchPage(activePath.value)
  } catch {
    saveError.value = t('wiki.gone')
    return
  }
  titleDraft.value = title
  editor.value?.commands.setContent(mine)
  await save()
}
async function discardAndReload() {
  dirty.value = false
  conflict.value = false
  await loadPage(activePath.value)
}

function startNewPageAt(path: string) {
  newPage.value.path = path
  showNewPage.value = true
}

async function createPage() {
  const path = newPage.value.path.trim().replace(/^\/+|\/+$/g, '')
  const title = newPage.value.title.trim()
  if (!path || !title) return
  newPageError.value = ''
  try {
    await wiki.savePage(path, title, '', 0)
  } catch (e) {
    newPageError.value = e instanceof ApiError && e.status === 409 ? t('wiki.exists', { path }) : t('wiki.createFailed')
    return
  }
  showNewPage.value = false
  newPage.value = { path: '', title: '' }
  if (path === activePath.value) {
    // Already on this path (the "Create it" button on a not-found page
    // pre-fills the current path) — pushing the same path wouldn't change
    // the route param, so the watcher below would never re-fire. Load
    // directly instead.
    await loadPage(path)
    editing.value = true
    editor.value?.setEditable(true)
  } else {
    pendingEditPath.value = path
    router.push(`/portal/wiki/${path}`)
  }
}

async function openHistory() {
  showHistory.value = !showHistory.value
  previewRevisionId.value = null
  if (showHistory.value) await wiki.fetchRevisions(activePath.value)
}

async function previewRevision(id: number) {
  previewRevisionId.value = id
  previewContent.value = await wiki.fetchRevisionContent(activePath.value, id)
  previewEditor.value?.commands.setContent(previewContent.value)
}

async function restoreRevision() {
  if (!wiki.current || previewContent.value === undefined) return
  try {
    await wiki.savePage(activePath.value, wiki.current.title, previewContent.value, wiki.current.revision_id)
  } catch (e) {
    if (e instanceof ApiError && e.status === 409) {
      await wiki.fetchRevisions(activePath.value)
      saveError.value = t('wiki.historyConflict')
    }
    return
  }
  await loadPage(activePath.value)
  showHistory.value = false
  wiki.fetchRecent().catch(() => {})
}

// Asked before leaving while there are unsaved edits.
function confirmLeave() {
  return !(editing.value && dirty.value) || confirm(t('wiki.confirmLeave'))
}
onBeforeRouteUpdate(() => confirmLeave())
onBeforeRouteLeave(() => confirmLeave())
function warnBeforeUnload(e: BeforeUnloadEvent) {
  if (editing.value && dirty.value) e.preventDefault()
}
onMounted(() => {
  window.addEventListener('beforeunload', warnBeforeUnload)
  wiki.fetchRecent().catch(() => {})
})
onBeforeUnmount(() => window.removeEventListener('beforeunload', warnBeforeUnload))

// "Engineering › Onboarding › Setup" above the title. A part is a link only
// if there's really a page at that path (folders in the tree usually aren't).
const crumbs = computed(() => {
  const parts = activePath.value.split('/').filter(Boolean)
  return parts.slice(0, -1).map((name, i) => {
    const path = parts.slice(0, i + 1).join('/')
    return { name, path, isPage: wiki.pages.some((p) => p.path === path) }
  })
})

// Search snippets mark matches as <<word>>; turned into plain text/bold
// pieces for the template, never into HTML.
function snippetParts(s: string): { text: string; hit: boolean }[] {
  return s
    .split(/(<<.*?>>)/)
    .filter(Boolean)
    .map((t) => (t.startsWith('<<') && t.endsWith('>>') ? { text: t.slice(2, -2), hit: true } : { text: t, hit: false }))
}

async function removeAttachment(id: number, filename: string) {
  if (!confirm(t('wiki.confirmDeleteFile', { name: filename }))) return
  await wiki.deleteAttachment(activePath.value, id)
}

function when(iso: string) {
  return formatDateTime(iso)
}

let searchDebounce: ReturnType<typeof setTimeout> | undefined
watch(searchQuery, (q) => {
  clearTimeout(searchDebounce)
  if (!q.trim()) {
    searchResults.value = []
    return
  }
  searchDebounce = setTimeout(async () => {
    searching.value = true
    try {
      searchResults.value = await wiki.search(q)
    } finally {
      searching.value = false
    }
  }, 250)
})

function goToSearchResult(path: string) {
  searchQuery.value = ''
  searchResults.value = []
  router.push(`/portal/wiki/${path}`)
}

function startRename() {
  renamePath.value = activePath.value
  showRename.value = true
}

async function confirmRename() {
  const target = renamePath.value.trim().replace(/^\/+|\/+$/g, '')
  if (!target || target === activePath.value) {
    showRename.value = false
    return
  }
  await wiki.renamePage(activePath.value, target)
  showRename.value = false
  router.push(`/portal/wiki/${target}`)
}

async function deletePage() {
  if (!wiki.current) return
  if (!confirm(t('wiki.confirmDelete', { title: wiki.current.title }))) return
  await wiki.deletePage(activePath.value)
  searchQuery.value = ''
  searchResults.value = []
  router.push({ name: 'portal-wiki', params: { pathMatch: [] } })
}

async function uploadFile(e: Event) {
  const input = e.target as HTMLInputElement
  const file = input.files?.[0]
  if (!file) return
  uploadBusy.value = true
  uploadError.value = ''
  try {
    await wiki.uploadAttachment(activePath.value, file)
  } catch {
    uploadError.value = t('wiki.uploadFailed')
  } finally {
    uploadBusy.value = false
    input.value = ''
  }
}

watch(
  () => wiki.current?.id,
  async () => {
    if (wiki.current) await wiki.fetchAttachments(activePath.value)
  },
)
</script>

<template>
  <div v-if="moduleUnavailable" class="empty-state">
    <p>{{ t('wiki.unavailable') }}</p>
  </div>
  <div v-else class="wiki-layout" :class="{ 'has-page': activePath }">
    <aside class="sidebar">
      <input v-model="searchQuery" type="search" class="search-box" :placeholder="t('wiki.searchPages')" />
      <ul v-if="searchQuery.trim()" class="search-results">
        <li v-if="searching" class="hint">{{ t('wiki.searching') }}</li>
        <template v-else>
          <li v-for="r in searchResults" :key="r.id">
            <button class="link-btn" dir="auto" @click="goToSearchResult(r.path)">{{ r.title }}</button>
            <span class="hint-inline"> — {{ r.path }}</span>
            <p v-if="r.snippet" class="snippet" dir="auto">
              <template v-for="(part, i) in snippetParts(r.snippet)" :key="i"><mark v-if="part.hit">{{ part.text }}</mark><template v-else>{{ part.text }}</template></template>
            </p>
          </li>
          <li v-if="searchResults.length === 0" class="hint">{{ t('wiki.noMatches') }}</li>
        </template>
      </ul>
      <template v-else>
        <button class="new-page-btn" @click="showNewPage = !showNewPage">+ {{ t('wiki.newPage') }}</button>
        <form v-if="showNewPage" class="new-page-form" @submit.prevent="createPage">
          <input v-model="newPage.path" dir="ltr" placeholder="category/sub/page" required />
          <input v-model="newPage.title" dir="auto" :placeholder="t('calendar.title')" required />
          <button type="submit">{{ t('common.create') }}</button>
          <p v-if="newPageError" class="form-error">{{ newPageError }}</p>
        </form>
        <ul class="tree">
          <WikiTreeNode v-for="n in tree" :key="n.fullPath" :node="n" :active-path="activePath" />
        </ul>
        <p v-if="!wiki.loading && wiki.pages.length === 0" class="hint">{{ t('home.noPages') }}</p>
      </template>
    </aside>

    <main class="content">
      <div v-if="!activePath" class="landing">
        <h1>{{ t('nav.wiki') }}</h1>
        <p class="hint">{{ t('wiki.pick') }}</p>
        <template v-if="wiki.recent.length">
          <h2>{{ t('wiki.recent') }}</h2>
          <ul class="recent-list">
            <li v-for="r in wiki.recent" :key="r.id">
              <router-link :to="`/portal/wiki/${r.path}`" dir="auto">{{ r.title }}</router-link>
              <span class="hint-inline"> — {{ r.author }}, {{ when(r.updated_at) }}</span>
            </li>
          </ul>
        </template>
      </div>
      <div v-else-if="notFound" class="empty-state">
        <p>{{ t('wiki.noPageAt', { path: activePath }) }}</p>
        <button @click="startNewPageAt(activePath)">{{ t('wiki.createIt') }}</button>
      </div>
      <div v-else-if="wiki.current">
        <nav v-if="crumbs.length" class="crumbs" :aria-label="t('wiki.breadcrumb')">
          <template v-for="(c, i) in crumbs" :key="c.path">
            <router-link v-if="c.isPage" :to="`/portal/wiki/${c.path}`">{{ c.name }}</router-link>
            <span v-else>{{ c.name }}</span>
            <span v-if="i < crumbs.length - 1" class="crumb-sep">›</span>
          </template>
        </nav>
        <div class="page-header">
          <input v-if="editing" v-model="titleDraft" dir="auto" class="title-input" />
          <h1 v-else dir="auto">{{ wiki.current.title }}</h1>
          <div class="actions">
            <template v-if="editing">
              <button :disabled="saving" @click="save">{{ saving ? t('common.saving') : t('common.save') }}</button>
              <button class="secondary" :disabled="saving" @click="cancelEdit">{{ t('common.cancel') }}</button>
            </template>
            <template v-else>
              <button v-if="wiki.current.can_write" @click="startEdit">{{ t('common.edit') }}</button>
              <button class="secondary" @click="openHistory">{{ showHistory ? t('wiki.hideHistory') : t('wiki.history') }}</button>
              <button v-if="wiki.current.can_write" class="secondary" @click="startRename">{{ t('wiki.rename') }}</button>
              <button v-if="wiki.current.can_write" class="danger" @click="deletePage">{{ t('common.delete') }}</button>
            </template>
          </div>
        </div>
        <form v-if="showRename" class="rename-form" @submit.prevent="confirmRename">
          <input v-model="renamePath" dir="ltr" placeholder="new/category/path" required />
          <button type="submit">{{ t('wiki.move') }}</button>
          <button type="button" class="secondary" @click="showRename = false">{{ t('common.cancel') }}</button>
        </form>
        <p class="hint-inline">{{ t('wiki.lastUpdated', { date: when(wiki.current.updated_at), name: wiki.current.updated_by }) }}</p>
        <div v-if="conflict" class="conflict-banner">
          <p><strong>{{ t('wiki.conflict') }}</strong> {{ t('wiki.conflictKept') }}</p>
          <button type="button" @click="overwriteConflict">{{ t('wiki.useMine') }}</button>
          <button type="button" @click="discardAndReload">{{ t('wiki.useTheirs') }}</button>
        </div>
        <p v-if="saveError" class="form-error">{{ saveError }}</p>

        <div v-if="showHistory" class="history-panel">
          <ul>
            <li v-for="r in wiki.revisions" :key="r.id">
              <button class="link-btn" @click="previewRevision(r.id)">
                {{ when(r.created_at) }} — {{ r.author }}
              </button>
            </li>
          </ul>
          <div v-if="previewRevisionId !== null" class="revision-preview">
            <p class="hint-inline">{{ t('wiki.previewing') }}</p>
            <button @click="restoreRevision">{{ t('wiki.restore') }}</button>
            <EditorContent :editor="previewEditor" dir="auto" class="tiptap-view" />
          </div>
        </div>

        <template v-else>
          <WikiToolbar v-if="editing" :editor="editor" :upload-image="uploadImageFile" />
          <EditorContent :editor="editor" dir="auto" :class="['tiptap', { editable: editing }]" />
        </template>

        <section class="attachments">
          <h2>{{ t('nav.files') }}</h2>
          <ul>
            <li v-for="a in wiki.attachments" :key="a.id">
              <a :href="`/api/portal/wiki/attachments/${a.id}`" target="_blank" rel="noopener"><bdi>{{ a.filename }}</bdi></a>
              <span class="hint-inline"> ({{ formatSize(a.size_bytes) }})</span>
              <button v-if="wiki.current.can_write" type="button" class="link-btn" @click="removeAttachment(a.id, a.filename)">{{ t('common.delete') }}</button>
            </li>
          </ul>
          <input ref="fileInput" type="file" :disabled="uploadBusy" @change="uploadFile" />
          <p v-if="uploadError" role="alert" class="form-error">{{ uploadError }}</p>
        </section>
      </div>
    </main>
  </div>
</template>

<style scoped>
.wiki-layout {
  display: flex;
  min-height: calc(100vh - 4.5rem);
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: 14px;
  box-shadow: var(--shadow-card);
}
.sidebar {
  width: 16rem;
  flex-shrink: 0;
  border-inline-end: 1px solid var(--border);
  padding: 1.1rem;
}
.search-box {
  width: 100%;
  margin-bottom: 0.6rem;
  box-sizing: border-box;
}
.search-results {
  list-style: none;
  margin: 0 0 0.5rem;
  padding: 0;
}
.search-results li {
  padding: 0.3rem 0;
  font-size: 0.88rem;
}
.new-page-btn {
  width: 100%;
  margin-bottom: 0.6rem;
}
.new-page-form {
  display: flex;
  flex-direction: column;
  gap: 0.4rem;
  margin-bottom: 0.85rem;
}
.tree {
  margin: 0;
  padding: 0;
}
.content {
  flex: 1;
  min-width: 0;
  padding: 1.25rem 1.5rem;
}
.empty-state {
  color: var(--text-dim);
}
.page-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.75rem 1rem;
}
.page-header h1 {
  flex: 1 1 14rem;
  margin: 0;
  font-size: 1.4rem;
}
.title-input {
  font-size: 1.4rem;
  font-family: var(--font-ui);
  font-weight: 700;
  flex: 1 1 14rem;
  min-width: 0;
}
.actions {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem;
}
.actions .danger {
  background: var(--danger-bg);
  color: var(--danger-text);
}
.rename-form {
  display: flex;
  gap: 0.5rem;
  margin-top: 0.5rem;
}
.rename-form input {
  flex: 1;
  max-width: 24rem;
}
.hint {
  font-size: 0.88rem;
  color: var(--text-dim);
}
.hint-inline {
  font-size: 0.82rem;
  color: var(--text-faint);
}
.snippet {
  margin: 0.15rem 0 0.5rem;
  font-size: 0.8rem;
  color: var(--text-muted, inherit);
}
.snippet mark {
  background: var(--accent-soft);
  color: inherit;
  border-radius: 2px;
}
.form-error {
  margin: 0.4rem 0;
  color: var(--danger-text);
  font-size: 0.85rem;
}
.conflict-banner {
  margin: 0.6rem 0;
  padding: 0.6rem 0.9rem;
  border-inline-start: 3px solid var(--danger-text);
  background: var(--accent-soft);
}
.conflict-banner p {
  margin: 0 0 0.5rem;
}
.conflict-banner button {
  margin-inline-end: 0.5rem;
}
.crumbs {
  margin-bottom: 0.3rem;
  font-size: 0.85rem;
  color: var(--text-muted, inherit);
}
.crumb-sep {
  margin: 0 0.35rem;
}
.landing h2 {
  margin-top: 1.5rem;
  font-size: 1rem;
}
.recent-list {
  list-style: none;
  padding: 0;
}
.recent-list li {
  margin: 0.4rem 0;
}
.history-panel {
  border: 1px solid var(--border);
  border-radius: 10px;
  padding: 0.85rem;
  margin-top: 0.85rem;
  background: var(--surface);
}
.history-panel ul {
  margin: 0;
  padding: 0;
  list-style: none;
}
.link-btn {
  background: none;
  border: none;
  color: var(--accent);
  cursor: pointer;
  padding: 0.2rem 0;
  font-size: 0.88rem;
  font-weight: 600;
}
/* :not(:disabled) is needed to outrank the global button hover, which fills
   the background with the text's own colour. */
.link-btn:hover:not(:disabled) {
  background: none;
  color: var(--accent-hover);
}
.revision-preview {
  margin-top: 0.5rem;
  border-top: 1px solid var(--border);
  padding-top: 0.5rem;
}
.tiptap,
.tiptap-view {
  border: 1px solid transparent;
  border-radius: 6px;
  padding: 0.5rem 0;
  min-height: 4rem;
  line-height: 1.6;
}
.tiptap.editable :deep(.ProseMirror) {
  border: 1px solid var(--border);
  border-radius: 0 0 10px 10px;
  padding: 0.9rem 1rem;
  min-height: 12rem;
  outline: none;
  background: var(--surface);
}
/* The Placeholder extension only marks the empty paragraph with a
   data-placeholder attribute and an is-editor-empty class — it ships no
   CSS of its own, so without this rule the editor looks identical whether
   it's empty or genuinely broken. */
.tiptap.editable :deep(p.is-editor-empty:first-child::before) {
  content: attr(data-placeholder);
  float: inline-start;
  height: 0;
  color: var(--text-faint);
  pointer-events: none;
}
/* ProseMirror's table/image nodes render as plain unstyled <table>/<img> —
   without this, an inserted image can show at full native resolution and a
   table has no visible borders, both looking broken rather than embedded. */
.tiptap :deep(img),
.tiptap-view :deep(img) {
  max-width: 100%;
  border-radius: 6px;
}
.tiptap :deep(table),
.tiptap-view :deep(table) {
  border-collapse: collapse;
  margin: 0.5rem 0;
  width: 100%;
}
.tiptap :deep(td),
.tiptap :deep(th),
.tiptap-view :deep(td),
.tiptap-view :deep(th) {
  border: 1px solid var(--border);
  padding: 0.4rem 0.6rem;
  text-align: start;
}
.tiptap :deep(th),
.tiptap-view :deep(th) {
  background: var(--code-bg);
  font-weight: 700;
}
/* Text in list items and table cells is wrapped in a paragraph; without
   this every bullet and row gets a paragraph's space around it. */
.tiptap :deep(li p),
.tiptap :deep(td p),
.tiptap :deep(th p),
.tiptap-view :deep(li p),
.tiptap-view :deep(td p),
.tiptap-view :deep(th p) {
  margin: 0;
}
.attachments {
  margin-top: 2.5rem;
  border-top: 1px solid var(--border);
  padding-top: 1.1rem;
}
.attachments h2 {
  font-size: 1rem;
  margin: 0 0 0.5rem;
}
.attachments li .link-btn {
  margin-inline-start: 0.6rem;
}
.attachments ul {
  list-style: none;
  padding: 0;
  margin: 0 0 0.5rem;
}

/* Phones: the tree and the page stack. With a page open, the page comes first. */
@media (max-width: 700px) {
  .wiki-layout {
    flex-direction: column;
    align-items: stretch;
    gap: 1rem;
  }
  .sidebar {
    box-sizing: border-box;
    width: 100%;
    border-inline-end: none;
    border-bottom: 1px solid var(--border);
    padding: 0.9rem;
  }
  .content {
    padding: 1rem 0.9rem;
  }
  .has-page .content {
    order: -1;
  }
  .has-page .sidebar {
    border-bottom: none;
    border-top: 1px solid var(--border);
  }
}
</style>

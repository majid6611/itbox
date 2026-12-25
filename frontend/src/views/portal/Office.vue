<script setup lang="ts">
// The document editor: ONLYOFFICE's own screen inside our page. The backend
// decides what may be opened and hands back a signed config.
import { nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import { api, errorText } from '../../api/client'
import { language, t } from '../../i18n'

type Editor = { destroyEditor(): void }
type EditorWindow = Window & { DocsAPI?: { DocEditor: new (id: string, config: object) => Editor } }

const route = useRoute()
const error = ref('')
let editor: Editor | undefined
let gone = false

function loadScript(src: string) {
  return new Promise<void>((resolve, reject) => {
    if ((window as EditorWindow).DocsAPI) return resolve()
    const s = document.createElement('script')
    s.src = src
    s.onload = () => resolve()
    s.onerror = () => {
      s.remove()
      reject(new Error(t('files.editorFailed')))
    }
    document.head.appendChild(s)
  })
}

onMounted(async () => {
  try {
    const path = String(route.query.path ?? '')
    const res = await api.get<{ script_url: string; config: object }>(
      `/portal/office/config?path=${encodeURIComponent(path)}&lang=${language()}`,
    )
    await loadScript(res.script_url)
    await nextTick()
    if (gone) return // they left while it was loading
    const DocsAPI = (window as EditorWindow).DocsAPI
    if (!DocsAPI) throw new Error(t('files.editorFailed'))
    editor = new DocsAPI.DocEditor('office-editor', {
      ...res.config,
      events: { onError: () => (error.value = t('files.editorFailed')) },
    })
  } catch (e) {
    error.value = errorText(e, t('files.editorFailed'))
  }
})

onBeforeUnmount(() => {
  gone = true
  editor?.destroyEditor()
})
</script>

<template>
  <div class="office">
    <header>
      <router-link :to="{ name: 'portal-files' }">{{ t('files.backToFiles') }}</router-link>
    </header>
    <p v-if="error" role="alert" class="error">{{ error }}</p>
    <div class="frame"><div id="office-editor"></div></div>
  </div>
</template>

<style scoped>
/* Over the whole window: a document needs the room. */
.office {
  position: fixed;
  inset: 0;
  z-index: 100;
  display: flex;
  flex-direction: column;
  background: var(--surface);
}
header {
  padding: 0.45rem 0.9rem;
  border-bottom: 1px solid var(--border);
}
.error {
  background: var(--danger-bg);
  color: var(--danger-text);
  padding: 0.6rem 0.85rem;
  margin: 0.6rem;
  border-radius: 8px;
}
.frame {
  flex: 1;
  min-height: 0;
}
</style>

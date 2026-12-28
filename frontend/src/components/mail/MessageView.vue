<script setup lang="ts">
// One message: its text, attachments, what can be done with it, and the AI.
import { computed, ref, watch } from 'vue'
import { api, ApiError, errorText } from '../../api/client'
import { formatDateTime, formatSize, t } from '../../i18n'
import { usePortalModulesStore } from '../../stores/portalModules'
import { addressList, editDraft, fetchBlob, forward, frameDocument, hasRemotePictures, reply, type Draft, type MailFile, type MailFolder, type MailMessage } from '../../mail'
import FilePicker from './FilePicker.vue'

const props = defineProps<{ message: MailMessage; me: string; folders: MailFolder[]; ai: boolean }>()
const emit = defineEmits<{ compose: [Draft]; changed: [gone: boolean]; back: [] }>()
const modules = usePortalModulesStore()

const problem = ref('')
const notice = ref('')
const pictures = ref(false)
const plain = ref(false)
const saving = ref<MailFile | null>(null)
const answer = ref<{ kind: string; text: string } | null>(null)
const thinking = ref('')

watch(() => props.message.id, () => {
  problem.value = notice.value = thinking.value = ''
  pictures.value = plain.value = false
  saving.value = null
  answer.value = null
})

const url = computed(() => `/portal/email/messages/${props.message.id}`)
const frame = computed(() => frameDocument(props.message.html, pictures.value))
const heading = () => t('mail.wrote', { date: formatDateTime(props.message.date), name: props.message.from.name || props.message.from.email })
const fileURL = (f: MailFile) => `/api${url.value}/files/${f.n}`

async function change(run: () => Promise<unknown>, gone: boolean) {
  problem.value = ''
  try {
    await run()
    emit('changed', gone)
  } catch (e) {
    problem.value = errorText(e, t('mail.failed'))
  }
}
const flag = () => change(() => api.patch(url.value, { flagged: !props.message.flagged }), false)
const unread = () => change(() => api.patch(url.value, { seen: false }), true)
const move = (e: Event) => {
  const folder = Number((e.target as HTMLSelectElement).value)
  if (folder) void change(() => api.post(`${url.value}/move`, { folder }), true)
}
function remove() {
  if (props.message.role !== 'trash' || confirm(t('mail.confirmDelete'))) void change(() => api.delete(url.value), true)
}

async function saveToFiles(folder: string) {
  const file = saving.value!
  saving.value = null
  problem.value = notice.value = ''
  try {
    const blob = await fetchBlob(fileURL(file))
    await api.putFile(folder, file.name, new File([blob], file.name))
    notice.value = t('mail.savedToFiles', { name: file.name })
  } catch (e) {
    problem.value = errorText(e, t('mail.filesFailed'))
  }
}

async function ask(kind: 'summary' | 'reply' | 'facts') {
  if (thinking.value) return
  const id = props.message.id
  thinking.value = kind
  answer.value = null
  problem.value = ''
  try {
    const res = await api.post<{ text: string }>('/portal/ai/email', { id, do: kind })
    if (props.message.id === id) answer.value = { kind, text: res.text }
  } catch (e) {
    if (props.message.id !== id) return
    const code = errorText(e, '')
    problem.value = code === 'not_ready' ? t('assistant.notReady') : e instanceof ApiError && e.status === 429 ? t('assistant.busy') : t('assistant.failed')
  } finally {
    if (props.message.id === id) thinking.value = ''
  }
}
// The suggestion goes into the writing window: the person reads it and sends.
function useReply() {
  const d = reply(props.message, props.me, false, heading())
  d.text = answer.value!.text + d.text
  emit('compose', d)
}
</script>

<template>
  <article class="card message">
    <button type="button" class="secondary back" @click="emit('back')">{{ t('mail.back') }}</button>
    <h2 dir="auto">{{ message.subject || t('mail.noSubject') }}</h2>
    <p class="who">
      <strong><bdi>{{ message.from.name || message.from.email }}</bdi></strong>
      <span v-if="message.from.name" class="dim" dir="ltr">&lt;{{ message.from.email }}&gt;</span>
      <span class="dim">{{ formatDateTime(message.date) }}</span>
    </p>
    <p class="dim small">{{ t('mail.to') }}: <bdi>{{ addressList(message.to_list) }}</bdi></p>
    <p v-if="message.cc_list?.length" class="dim small">{{ t('mail.cc') }}: <bdi>{{ addressList(message.cc_list) }}</bdi></p>

    <div class="actions">
      <button v-if="message.role === 'drafts'" type="button" @click="emit('compose', editDraft(message))">{{ t('mail.editDraft') }}</button>
      <template v-else>
        <button type="button" @click="emit('compose', reply(message, me, false, heading()))">{{ t('mail.reply') }}</button>
        <button type="button" class="secondary" @click="emit('compose', reply(message, me, true, heading()))">{{ t('mail.replyAll') }}</button>
        <button type="button" class="secondary" @click="emit('compose', forward(message, t('mail.forwarded')))">{{ t('mail.forward') }}</button>
      </template>
      <button type="button" class="secondary" :aria-pressed="message.flagged" @click="flag">{{ message.flagged ? t('mail.unflag') : t('mail.flag') }}</button>
      <button type="button" class="secondary" @click="unread">{{ t('mail.markUnread') }}</button>
      <select :aria-label="t('mail.moveTo')" value="" @change="move">
        <option value="">{{ t('mail.moveTo') }}</option>
        <option v-for="f in folders.filter((f) => f.id !== message.folder_id)" :key="f.id" :value="f.id">{{ f.role ? t(`mail.folder.${f.role}`) : f.name }}</option>
      </select>
      <button type="button" class="secondary" @click="remove">{{ t('mail.delete') }}</button>
    </div>

    <div v-if="ai" class="actions">
      <button type="button" class="secondary" :disabled="!!thinking" @click="ask('summary')">{{ t('mail.summarise') }}</button>
      <button type="button" class="secondary" :disabled="!!thinking" @click="ask('reply')">{{ t('mail.suggestReply') }}</button>
      <button type="button" class="secondary" :disabled="!!thinking" @click="ask('facts')">{{ t('mail.keyFacts') }}</button>
    </div>
    <p v-if="thinking" role="status">{{ t('assistant.working') }}</p>
    <div v-if="answer" class="ai" aria-live="polite">
      <p class="answer" dir="auto">{{ answer.text }}</p>
      <p class="dim small">{{ t('mail.aiCheck') }}</p>
      <button v-if="answer.kind === 'reply'" type="button" @click="useReply">{{ t('mail.useReply') }}</button>
    </div>

    <p v-if="problem" role="alert" class="error-message">{{ problem }}</p>
    <p v-if="notice" role="status">{{ notice }}</p>

    <ul v-if="message.files.length" class="files">
      <li v-for="f in message.files" :key="f.n">
        📎 <a :href="fileURL(f)" download><bdi>{{ f.name }}</bdi></a> <span class="dim">{{ formatSize(f.size) }}</span>
        <button v-if="modules.fileshareHostname" type="button" class="secondary" @click="saving = f">{{ t('mail.saveToFiles') }}</button>
      </li>
    </ul>
    <FilePicker v-if="saving" folder @pick="saveToFiles" @cancel="saving = null" />

    <template v-if="message.html">
      <p class="actions small">
        <button type="button" class="secondary" @click="plain = !plain">{{ plain ? t('mail.showFormatted') : t('mail.showPlain') }}</button>
        <button v-if="!plain && !pictures && hasRemotePictures(message.html)" type="button" class="secondary" @click="pictures = true">{{ t('mail.showPictures') }}</button>
      </p>
      <iframe v-if="!plain" :srcdoc="frame" sandbox="allow-popups allow-popups-to-escape-sandbox" :title="t('mail.text')"></iframe>
    </template>
    <p v-if="!message.html || plain" class="body" dir="auto">{{ message.text }}</p>
  </article>
</template>

<style scoped>
.message { padding: 1rem; min-width: 0; }
h2 { margin: 0 0 0.5rem; overflow-wrap: anywhere; }
.who { display: flex; flex-wrap: wrap; gap: 0.5rem; margin: 0; }
.dim { color: var(--text-dim); }
.small { font-size: 0.82rem; margin: 0.2rem 0; overflow-wrap: anywhere; }
.actions { display: flex; flex-wrap: wrap; gap: 0.4rem; margin: 0.6rem 0; }
.files { list-style: none; padding: 0; }
.files li { margin-bottom: 0.3rem; overflow-wrap: anywhere; }
.ai { background: var(--accent-soft); border-radius: 8px; padding: 0.75rem; margin: 0.5rem 0; }
.answer, .body { white-space: pre-wrap; overflow-wrap: anywhere; }
iframe { width: 100%; height: 60vh; border: 1px solid var(--border); border-radius: 8px; background: #fff; }
.back { display: none; }
@media (max-width: 900px) { .back { display: inline-block; margin-bottom: 0.5rem; } }
</style>

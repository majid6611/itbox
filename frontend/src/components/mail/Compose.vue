<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import { api, errorText } from '../../api/client'
import { t } from '../../i18n'
import { usePortalModulesStore } from '../../stores/portalModules'
import type { Contact } from '../../api/types'
import { fetchBlob, toBase64, type Draft, type MailAccount } from '../../mail'
import FilePicker from './FilePicker.vue'

const props = defineProps<{ start: Draft; accounts: MailAccount[] }>()
const emit = defineEmits<{ done: [notice: string]; cancel: [] }>()
const modules = usePortalModulesStore()

const d = reactive<Draft>({ ...props.start, kept: [...props.start.kept] })
const added = ref<{ name: string; type: string; data: string; size: number }[]>([])
const picking = ref(false)
const busy = ref(false)
const problem = ref('')
const showCopies = ref(!!(d.cc || d.bcc))
const LIMIT = 15 * 1024 * 1024
const size = computed(() => [...d.kept, ...added.value].reduce((n, f) => n + f.size, 0))

const contacts = ref<string[]>([])
if (modules.contactsAvailable) {
  api.get<{ contacts: Contact[] | null }>('/portal/contacts')
    .then((r) => (contacts.value = (r.contacts ?? []).flatMap((c) => c.emails.map((e) => e.value))))
    .catch(() => {})
}
// A list of addresses: suggest a contact for the one being typed.
function suggestions(value: string) {
  const at = Math.max(value.lastIndexOf(','), value.lastIndexOf(';')) + 1
  const before = value.slice(0, at)
  const typing = value.slice(at).trim().toLowerCase()
  if (!typing) return []
  return contacts.value.filter((c) => c.toLowerCase().includes(typing)).slice(0, 8).map((c) => `${before}${before ? ' ' : ''}${c}`)
}

async function add(name: string, blob: Blob) {
  if (size.value + blob.size > LIMIT) {
    problem.value = t('mail.tooBig')
    return
  }
  added.value.push({ name, type: blob.type, data: await toBase64(blob), size: blob.size })
}
async function chosen(e: Event) {
  const input = e.target as HTMLInputElement
  problem.value = ''
  for (const f of input.files ?? []) await add(f.name, f)
  input.value = ''
}
async function fromFiles(path: string, name: string) {
  picking.value = false
  problem.value = ''
  try {
    await add(name, await fetchBlob(`/api/portal/files/download?path=${encodeURIComponent(path)}`))
  } catch {
    problem.value = t('mail.filesFailed')
  }
}

async function submit(draft: boolean) {
  if (busy.value) return
  busy.value = true
  problem.value = ''
  try {
    const { kept, ...rest } = d
    const res = await api.post<{ warning?: string } | undefined>('/portal/email/send', {
      ...rest,
      keep: kept.map((f) => f.n),
      files: added.value.map(({ name, type, data }) => ({ name, type, data })),
      draft,
    })
    emit('done', draft ? t('mail.draftSaved') : res?.warning ? t('mail.sentNoCopy') : t('mail.sent'))
  } catch (e) {
    // Everything typed stays, to try again.
    problem.value = errorText(e, t('mail.sendFailed'))
  } finally {
    busy.value = false
  }
}
// Something typed or attached that closing this would lose.
const dirty = () =>
  added.value.length > 0 || d.kept.length !== props.start.kept.length ||
  (['to', 'cc', 'bcc', 'subject', 'text'] as const).some((k) => d[k] !== props.start[k])
const mayLeave = () => !dirty() || confirm(t('mail.discard'))
function discard() {
  if (mayLeave()) emit('cancel')
}
defineExpose({ mayLeave })
</script>

<template>
  <form class="card compose" @submit.prevent="submit(false)">
    <label v-if="accounts.length > 1">
      {{ t('mail.from') }}
      <select v-model="d.account" :disabled="!!(d.reply_to || d.forward_of || d.draft_id)">
        <option v-for="a in accounts" :key="a.id" :value="a.id">{{ a.address }}</option>
      </select>
    </label>
    <label>
      {{ t('mail.to') }}
      <input v-model="d.to" type="text" list="mail-to" autocomplete="off" dir="ltr" />
      <datalist id="mail-to"><option v-for="s in suggestions(d.to)" :key="s" :value="s" /></datalist>
    </label>
    <button v-if="!showCopies" type="button" class="secondary link" @click="showCopies = true">{{ t('mail.addCopies') }}</button>
    <template v-else>
      <label>{{ t('mail.cc') }}<input v-model="d.cc" type="text" list="mail-cc" autocomplete="off" dir="ltr" /></label>
      <datalist id="mail-cc"><option v-for="s in suggestions(d.cc)" :key="s" :value="s" /></datalist>
      <label>{{ t('mail.bcc') }}<input v-model="d.bcc" type="text" list="mail-bcc" autocomplete="off" dir="ltr" /></label>
      <datalist id="mail-bcc"><option v-for="s in suggestions(d.bcc)" :key="s" :value="s" /></datalist>
    </template>
    <label>{{ t('mail.subject') }}<input v-model="d.subject" type="text" maxlength="500" dir="auto" /></label>
    <textarea v-model="d.text" rows="14" :aria-label="t('mail.text')" dir="auto"></textarea>

    <ul v-if="d.kept.length || added.length" class="files">
      <li v-for="(f, i) in d.kept" :key="`k${f.n}`">📎 <bdi>{{ f.name }}</bdi> <button type="button" class="secondary" @click="d.kept.splice(i, 1)">{{ t('mail.removeFile') }}</button></li>
      <li v-for="(f, i) in added" :key="`a${i}`">📎 <bdi>{{ f.name }}</bdi> <button type="button" class="secondary" @click="added.splice(i, 1)">{{ t('mail.removeFile') }}</button></li>
    </ul>
    <p class="actions">
      <label class="attach">{{ t('mail.attach') }} <input type="file" multiple @change="chosen" /></label>
      <button v-if="modules.fileshareHostname" type="button" class="secondary" @click="picking = !picking">{{ t('mail.attachFromFiles') }}</button>
    </p>
    <FilePicker v-if="picking" @pick="fromFiles" @cancel="picking = false" />
    <p v-if="problem" role="alert" class="error-message">{{ problem }}</p>
    <p class="actions">
      <button type="submit" :disabled="busy">{{ t('mail.send') }}</button>
      <button type="button" class="secondary" :disabled="busy" @click="submit(true)">{{ t('mail.saveDraft') }}</button>
      <button type="button" class="secondary" :disabled="busy" @click="discard">{{ t('common.cancel') }}</button>
    </p>
  </form>
</template>

<style scoped>
.compose { padding: 1rem; display: flex; flex-direction: column; gap: 0.6rem; }
label { display: flex; flex-direction: column; gap: 0.25rem; font-size: 0.85rem; color: var(--text-dim); }
textarea { resize: vertical; }
.files { list-style: none; margin: 0; padding: 0; }
.actions { display: flex; flex-wrap: wrap; gap: 0.5rem; align-items: center; margin: 0; }
.link { align-self: flex-start; }
.attach input { color: var(--text); }
</style>

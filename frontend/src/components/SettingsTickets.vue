<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { api, errorText } from '../api/client'

type Message = { id: number; author: 'customer' | 'support'; body: string; at: string }
type Ticket = {
  id: number
  title: string
  severity: 'normal' | 'urgent'
  status: 'open' | 'closed'
  created_at: string
  updated_at: string
  waiting_on: '' | 'support' | 'customer'
  messages: Message[]
}
type TicketList = { available: boolean; tickets: Ticket[] }

const data = ref<TicketList | null>(null)
const loadFailed = ref(false)
const title = ref('')
const body = ref('')
const urgent = ref(false)
const attach = ref(true)
const sending = ref(false)
const message = ref('')
const failed = ref(false)
const openIds = ref<Set<number>>(new Set())
const replies = ref<Record<number, string>>({})
const replying = ref<number | null>(null)
let timer: ReturnType<typeof setInterval> | undefined

const when = (iso: string) => iso.replace('T', ' ').replace('Z', ' UTC')

async function load() {
  try {
    data.value = await api.get<TicketList>('/support/tickets')
    loadFailed.value = false
  } catch {
    if (!data.value) loadFailed.value = true
  }
}

async function send() {
  if (sending.value) return
  sending.value = true
  message.value = ''
  failed.value = false
  try {
    const { id } = await api.post<{ id: number }>('/support/tickets', {
      title: title.value,
      body: body.value,
      urgent: urgent.value,
      attach_file: attach.value,
    })
    title.value = ''
    body.value = ''
    urgent.value = false
    openIds.value.add(id)
    message.value = 'Sent. Support will answer here.'
    await load()
  } catch (e) {
    failed.value = true
    message.value = errorText(e, 'Could not send the ticket. Try again in a moment.')
  } finally {
    sending.value = false
  }
}

async function reply(t: Ticket) {
  const text = (replies.value[t.id] ?? '').trim()
  if (!text || replying.value !== null) return
  replying.value = t.id
  message.value = ''
  failed.value = false
  try {
    await api.post(`/support/tickets/${t.id}/messages`, { body: text })
    replies.value[t.id] = ''
    await load()
  } catch (e) {
    failed.value = true
    message.value = errorText(e, 'Could not send your message. Try again in a moment.')
  } finally {
    replying.value = null
  }
}

function toggle(id: number) {
  if (openIds.value.has(id)) openIds.value.delete(id)
  else openIds.value.add(id)
}

function state(t: Ticket) {
  if (t.status === 'closed') return 'Closed'
  return t.waiting_on === 'customer' ? 'Support answered' : 'Waiting for support'
}

onMounted(() => {
  void load()
  timer = setInterval(() => void load(), 30000)
  window.addEventListener('focus', load)
})
onUnmounted(() => {
  clearInterval(timer)
  window.removeEventListener('focus', load)
})
</script>

<template>
  <section class="card" aria-labelledby="tickets-title">
    <h2 id="tickets-title">Support tickets</h2>
    <p v-if="loadFailed && !data" class="hint">Could not load your tickets. They will appear here when the connection is back.</p>
    <p v-else-if="data && !data.available" class="hint">Support tickets need a licence key. Enter it in About first.</p>
    <template v-else-if="data">
      <form class="new" @submit.prevent="send">
        <label>
          Subject
          <input v-model="title" type="text" maxlength="120" required placeholder="What is the problem, in a few words?" />
        </label>
        <label>
          Details
          <textarea v-model="body" rows="4" maxlength="5000" required placeholder="What happened, what you expected, and since when." />
        </label>
        <label class="check"><input v-model="attach" type="checkbox" /> Include a diagnostic file about this server (recommended)</label>
        <label class="check"><input v-model="urgent" type="checkbox" /> This is urgent (the system is down or data is at risk)</label>
        <div class="actions">
          <button type="submit" :disabled="sending || !title.trim() || !body.trim()">{{ sending ? 'Sending…' : 'Send to support' }}</button>
        </div>
      </form>

      <p v-if="data.tickets.length === 0" class="hint">No tickets yet.</p>
      <ul v-else class="tickets">
        <li v-for="t in data.tickets" :key="t.id">
          <button type="button" class="head" :aria-expanded="openIds.has(t.id)" @click="toggle(t.id)">
            <span class="name">{{ t.title }}</span>
            <span v-if="t.severity === 'urgent'" class="pill urgent">urgent</span>
            <span class="pill" :class="t.status === 'closed' ? 'closed' : t.waiting_on === 'customer' ? 'answered' : 'open'">{{ state(t) }}</span>
          </button>
          <div v-if="openIds.has(t.id)" class="thread">
            <div v-for="m in t.messages" :key="m.id" class="msg" :class="m.author">
              <div class="hint">{{ m.author === 'support' ? 'Support' : 'You' }} · {{ when(m.at) }}</div>
              <p>{{ m.body }}</p>
            </div>
            <form class="replybox" @submit.prevent="reply(t)">
              <textarea
                v-model="replies[t.id]"
                rows="2"
                maxlength="5000"
                :aria-label="t.status === 'closed' ? 'Reply to reopen this ticket' : 'Reply'"
                :placeholder="t.status === 'closed' ? 'Reply to reopen this ticket' : 'Reply'"
              />
              <button type="submit" :disabled="replying !== null || !(replies[t.id] ?? '').trim()">
                {{ replying === t.id ? 'Sending…' : 'Send' }}
              </button>
            </form>
          </div>
        </li>
      </ul>
    </template>
    <p v-if="message" class="status" :class="{ failed }" :role="failed ? 'alert' : 'status'">{{ message }}</p>
  </section>
</template>

<style scoped>
.card {
  padding: clamp(1rem, 3vw, 1.5rem);
  border: 1px solid var(--border);
  border-radius: 14px;
  background: var(--surface);
  box-shadow: var(--shadow-card);
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
}
h2 {
  margin: 0;
  font-size: 1rem;
}
.hint {
  margin: 0;
  font-size: 0.8rem;
  color: var(--text-dim);
  line-height: 1.5;
}
.new {
  display: flex;
  flex-direction: column;
  gap: 0.6rem;
}
label {
  display: flex;
  flex-direction: column;
  gap: 0.25rem;
  font-size: 0.85rem;
}
label.check {
  flex-direction: row;
  align-items: center;
  gap: 0.5rem;
}
input[type='text'],
textarea {
  font: inherit;
  padding: 0.5rem 0.6rem;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--surface);
  color: inherit;
  width: 100%;
  box-sizing: border-box;
}
.tickets {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 0.4rem;
}
.head {
  width: 100%;
  display: flex;
  align-items: center;
  gap: 0.5rem;
  text-align: left;
  font: inherit;
  padding: 0.55rem 0.7rem;
  border: 1px solid var(--border);
  border-radius: 10px;
  background: transparent;
  color: inherit;
  cursor: pointer;
}
.name {
  flex: 1;
  font-weight: 600;
}
.pill {
  display: inline-block;
  padding: 0.05rem 0.55rem;
  border-radius: 99px;
  font-size: 0.75rem;
  font-weight: 600;
  border: 1px solid currentColor;
}
.pill.urgent {
  color: var(--danger-text);
}
.pill.answered {
  color: var(--success-text, #1a7f37);
}
.pill.open,
.pill.closed {
  color: var(--text-dim);
}
.thread {
  padding: 0.5rem 0.2rem 0.2rem;
  display: flex;
  flex-direction: column;
  gap: 0.5rem;
}
.msg {
  padding: 0.5rem 0.7rem;
  border: 1px solid var(--border);
  border-radius: 10px;
}
.msg.support {
  background: var(--bg, transparent);
}
.msg p {
  margin: 0.2rem 0 0;
  white-space: pre-wrap;
  word-break: break-word;
  font-size: 0.9rem;
}
.replybox {
  display: flex;
  gap: 0.5rem;
  align-items: flex-end;
}
.status {
  margin: 0;
  font-size: 0.85rem;
}
.status.failed {
  color: var(--danger-text);
}
</style>

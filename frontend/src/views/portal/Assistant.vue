<script setup lang="ts">
// Questions answered from the wiki pages this person may read.
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { api, ApiError, errorText } from '../../api/client'
import { t } from '../../i18n'
import PlanCard, { type Plan } from '../../components/PlanCard.vue'
import { today } from '../../tasks'
import ContactCard, { type Offer } from '../../components/ContactCard.vue'

interface Source { path: string; title: string }
interface Passage { page?: number; text: string }
interface Turn { question: string; answer?: string; sources?: Source[]; passages?: Passage[]; partial?: boolean; problem?: string; contact?: Offer; plan?: Plan; request?: string; closed?: boolean }

// Opened from the Files page, the questions are about that one file.
const route = useRoute()
const file = computed(() => (typeof route?.query.file === 'string' ? route.query.file : ''))
const fileName = computed(() => file.value.split('/').pop() ?? '')

const turns = ref<Turn[]>([])
const question = ref('')
const busy = ref(false)
const ready = ref<boolean | null>(null)
const canAddContacts = ref(false)
const canPlan = ref(false)
const log = ref<HTMLElement | null>(null)

// Another file is another conversation.
watch(file, () => (turns.value = []))

onMounted(async () => {
  try {
    const status = await api.get<{ ready: boolean; contacts?: boolean; calendar?: boolean; tasks?: boolean }>('/portal/ai/status')
    ready.value = status.ready
    canAddContacts.value = !!status.contacts
    canPlan.value = !!(status.calendar || status.tasks)
  } catch {
    ready.value = false
  }
})

function why(e: unknown): string {
  if (e instanceof ApiError) {
    const code = errorText(e, '')
    if (code === 'not_ready') return t('assistant.notReady')
    if (code === 'no_wiki') return t('assistant.noWiki')
    const about = { no_file: 'noFile', file_kind: 'fileKind', file_big: 'fileBig', no_text: 'noText', unreadable: 'unreadable' }[code]
    if (about) return t(`assistant.${about}`)
    if (e.status === 429) return t('assistant.busy')
  }
  return t('assistant.failed')
}

async function scroll() {
  await nextTick()
  log.value?.lastElementChild?.scrollIntoView?.({ block: 'nearest' })
}

async function ask() {
  const text = question.value.trim()
  if (!text || busy.value) return
  // The last two answers give a follow-up question its meaning.
  const history = turns.value
    .filter((x) => x.answer)
    .slice(-2)
    .map((x) => ({ question: x.question, answer: x.answer }))
  turns.value.push({ question: text })
  const turn = turns.value[turns.value.length - 1]
  question.value = ''
  busy.value = true
  scroll()
  try {
    if (file.value) {
      const res = await api.post<{ answer: string; passages: Passage[]; partial: boolean }>('/portal/ai/file-ask', { path: file.value, question: text, history })
      turn.answer = res.answer
      turn.passages = res.passages
      turn.partial = res.partial
    } else {
      // A contact still waiting for Save can be added to.
      const waiting = turns.value.slice(0, -1).reverse().find((x) => (x.contact || x.plan) && !x.closed && x.request)
      const res = await api.post<{ answer: string; sources: Source[]; contact?: Offer; plan?: Plan; request?: string }>('/portal/ai/ask', {
        question: text,
        today: today(),
        history,
        ...(waiting ? { pending: waiting.request } : {}),
      })
      if (res.contact || res.plan) {
        // The new card takes the place of the one it added to.
        if (waiting && res.request?.startsWith(`${waiting.request}\n`)) waiting.closed = true
        turn.contact = res.contact
        turn.plan = res.plan
        turn.request = res.request
      } else {
        turn.answer = res.answer
        turn.sources = res.sources
        if (!res.answer) turn.problem = t('assistant.nothingFound')
      }
    }
  } catch (e) {
    turn.problem = why(e)
    question.value ||= text
  } finally {
    busy.value = false
    scroll()
  }
}

const wikiPage = (path: string) => ({ name: 'portal-wiki', params: { pathMatch: path.split('/') } })
</script>

<template>
  <div>
    <h1>{{ t('assistant.title') }}</h1>
    <p v-if="file" class="about">
      {{ t('assistant.aboutFile') }} <strong><bdi>{{ fileName }}</bdi></strong>
      <router-link :to="{ name: 'portal-assistant' }">{{ t('assistant.askWiki') }}</router-link>
    </p>
    <p class="hint">{{ file ? t('assistant.fileIntro') : t('assistant.intro') }}</p>
    <p v-if="canAddContacts && !file" class="hint">{{ t('assistant.contactHint') }}</p>
    <p v-if="canPlan && !file" class="hint">{{ t('assistant.planHint') }}</p>
    <p v-if="ready === false" role="status">{{ t('assistant.notReady') }}</p>

    <div ref="log" class="log" aria-live="polite">
      <div v-for="(x, i) in turns" :key="i" class="turn">
        <p class="bubble mine" dir="auto">{{ x.question }}</p>
        <ContactCard v-if="x.contact && !x.closed" :offer="x.contact" class="bubble theirs" @cancel="x.closed = true" @saved="x.request = undefined" />
        <PlanCard v-else-if="x.plan && !x.closed" :offer="x.plan" :request="x.request ?? x.question" class="bubble theirs" @cancel="x.closed = true" @saved="x.request = undefined" />
        <div v-else-if="x.answer || x.problem || (busy && i === turns.length - 1)" class="bubble theirs">
          <p v-if="x.answer" class="answer" dir="auto">{{ x.answer }}</p>
          <p v-else-if="x.problem">{{ x.problem }}</p>
          <p v-else role="status">{{ file ? t('assistant.readingFile') : t('assistant.working') }}</p>
          <details v-if="x.passages?.length" class="passages">
            <summary>{{ t('assistant.fromFile') }}</summary>
            <p v-if="x.partial" class="note">{{ t('assistant.partial') }}</p>
            <blockquote v-for="(p, n) in x.passages" :key="n" dir="auto">
              <span v-if="p.page" class="note">{{ t('assistant.page', { page: p.page }) }}</span>
              {{ p.text }}
            </blockquote>
          </details>
          <p v-if="x.sources?.length" class="sources">
            {{ t('assistant.sources') }}
            <router-link v-for="s in x.sources" :key="s.path" :to="wikiPage(s.path)"><bdi>{{ s.title }}</bdi></router-link>
          </p>
        </div>
      </div>
    </div>

    <form class="ask" @submit.prevent="ask">
      <textarea
        v-model="question"
        rows="2"
        maxlength="1000"
        dir="auto"
        :aria-label="t('assistant.question')"
        :placeholder="t('assistant.question')"
        @keydown.enter.exact.prevent="ask"
      ></textarea>
      <button type="submit" :disabled="busy || !question.trim() || ready === false">{{ t('assistant.ask') }}</button>
    </form>
  </div>
</template>

<style scoped>
.log {
  display: flex;
  flex-direction: column;
  gap: 1rem;
  max-width: 48rem;
}
.turn {
  display: flex;
  flex-direction: column;
  gap: 0.5rem;
}
.bubble {
  margin: 0;
  padding: 0.6rem 0.9rem;
  border-radius: 12px;
  border: 1px solid var(--border);
  max-width: 85%;
}
.bubble p {
  margin: 0;
}
.mine {
  align-self: flex-end;
  white-space: pre-wrap;
}
.theirs {
  align-self: flex-start;
}
.answer {
  white-space: pre-wrap;
  line-height: 1.55;
}
.bubble .sources {
  display: flex;
  flex-wrap: wrap;
  gap: 0.25rem 0.75rem;
  margin-top: 0.5rem;
  font-size: 0.9rem;
  color: var(--text-dim);
}
.passages {
  margin-top: 0.5rem;
  font-size: 0.9rem;
}
.passages blockquote {
  margin: 0.5rem 0 0;
  padding-inline-start: 0.75rem;
  border-inline-start: 3px solid var(--border);
}
.passages .note {
  display: block;
  color: var(--text-dim);
}
.about {
  display: flex;
  flex-wrap: wrap;
  gap: 0.25rem 0.75rem;
}
.ask {
  display: flex;
  gap: 0.5rem;
  align-items: flex-end;
  max-width: 48rem;
  margin-top: 1rem;
}
.ask textarea {
  flex: 1;
}
.hint {
  color: var(--text-dim);
}
</style>

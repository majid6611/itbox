<script setup lang="ts">
import { computed, nextTick, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import ArchivedCards from '../../components/tasks/ArchivedCards.vue'
import BoardSettings from '../../components/tasks/BoardSettings.vue'
import CardDialog from '../../components/tasks/CardDialog.vue'
import Dialog from '../../components/tasks/Dialog.vue'
import { vSortable, type Drop, type SortableValue } from '../../components/tasks/sortable'
import { api } from '../../api/client'
import { formatDay, language, LANGUAGES, t } from '../../i18n'
import { usePortalStore } from '../../stores/portal'
import { TASKS, today, useBoard, type Column, type Face } from '../../tasks'

const route = useRoute()
const router = useRouter()
const portal = usePortalStore()
const id = computed(() => Number(route.params.id))
const back = () => void router.push('/portal/tasks')
const { board, problem, dragging, load, act } = useBoard(id, back)

const mine = ref(false)
const cardsOf = (c: Column) => (mine.value ? c.cards.filter((k) => k.assignee === portal.username) : c.cards)
const late = (k: Face) => !!k.due && k.due < today()
const base = () => `${TASKS}/boards/${id.value}`

const open = ref<number | null>(null)
// Letting go of a dragged card must not also count as clicking it.
let dropped = false
function openCard(card: number) {
  if (!dropped) open.value = card
}
function setDragging(on: boolean) {
  dragging.value = on
  if (!on) {
    dropped = true
    setTimeout(() => (dropped = false), 50)
  }
}

// Both show the move at once, then take the server's word for it.
function moveCard({ item, to, before }: Drop) {
  const from = board.value!.columns.find((c) => c.cards.some((k) => k.id === item))
  const target = board.value!.columns.find((c) => c.id === to)
  if (!from || !target) return
  const [card] = from.cards.splice(from.cards.findIndex((k) => k.id === item), 1)
  const at = target.cards.findIndex((k) => k.id === before)
  target.cards.splice(at < 0 ? target.cards.length : at, 0, card)
  void act(() => api.post(`${TASKS}/cards/${item}/move`, { column_id: to, before }))
}
function moveColumn({ item, before }: Drop) {
  const cols = board.value!.columns
  const [column] = cols.splice(cols.findIndex((c) => c.id === item), 1)
  const at = cols.findIndex((c) => c.id === before)
  cols.splice(at < 0 ? cols.length : at, 0, column)
  void act(() => api.post(`${base()}/columns/${item}/move`, { before }))
}
// No sliding animation for cards: the library forces a fresh layout for every
// card it slides, which stalls a long column for a quarter of a second or more.
const cardDrag: SortableValue = { options: { group: 'cards', draggable: 'li', animation: 0 }, dragging: setDragging, drop: moveCard }
// Sortable reads a sideways list as if it ran left to right: in Persian it
// takes every pointer position for "past the last column". Off-screen stops at
// both ends (see .stop) give it ends that the pointer is never past.
const rtl = computed(() => LANGUAGES.find((l) => l.code === language())?.dir === 'rtl')
const columnDrag = computed<SortableValue>(() => ({
  options: {
    draggable: 'section.column, i.stop',
    handle: 'section.column > header',
    filter: 'button, input',
    preventOnFilter: false,
    disabled: !board.value?.admin,
  },
  dragging: setDragging,
  drop: moveColumn,
}))
const showing = ref<'' | 'members' | 'archived'>('')

// Writing a new card or column, or renaming a column: one box at a time.
const writing = ref<{ kind: 'card' | 'column' | 'rename'; column?: number } | null>(null)
const text = ref('')
async function write(kind: 'card' | 'column' | 'rename', column?: number, start = '') {
  writing.value = { kind, column }
  text.value = start
  menu.value = null
  await nextTick()
  document.querySelector<HTMLInputElement>('.writer input')?.focus()
}
function submit() {
  const w = writing.value
  const value = text.value.trim()
  if (!w || !value) return
  if (w.kind === 'card') {
    // The box stays open: tasks tend to be typed several at a time.
    text.value = ''
    void act(() => api.post(`${base()}/cards`, { column_id: w.column, title: value }))
    return
  }
  writing.value = null
  void act(() => (w.kind === 'column' ? api.post(`${base()}/columns`, { name: value }) : api.patch(`${base()}/columns/${w.column}`, { name: value })))
}

const menu = ref<number | null>(null)
const removing = ref<Column | null>(null)
const target = ref(0)
function shift(column: Column, by: -1 | 1) {
  const cols = board.value!.columns
  const at = cols.indexOf(column)
  // In front of the one now before it, or of the one two further on.
  const before = by < 0 ? cols[at - 1]?.id : (cols[at + 2]?.id ?? null)
  menu.value = null
  if (before !== undefined) void act(() => api.post(`${base()}/columns/${column.id}/move`, { before }))
}
function askRemove(column: Column) {
  menu.value = null
  removing.value = column
  target.value = board.value!.columns.find((c) => c.id !== column.id)!.id
}
function remove() {
  const column = removing.value!
  removing.value = null
  void act(() => api.delete(`${base()}/columns/${column.id}?to=${target.value}`))
}
</script>

<template>
  <div class="board-page">
    <p v-if="problem" role="alert" class="error-message">{{ problem }}</p>
    <template v-if="board">
      <header class="top">
        <p class="crumb"><router-link to="/portal/tasks">{{ t('tasks.allBoards') }}</router-link></p>
        <h1 dir="auto">{{ board.name }}</h1>
        <label class="mine"><input v-model="mine" type="checkbox" /> {{ t('tasks.mine') }}</label>
        <button type="button" class="secondary small" @click="showing = 'members'">{{ t('tasks.members', { n: board.members.length }) }}</button>
        <button type="button" class="secondary small" @click="showing = 'archived'">{{ t('tasks.archived') }}</button>
      </header>

      <div v-sortable="columnDrag" class="columns">
        <i v-if="rtl" class="stop" aria-hidden="true"></i>
        <section v-for="(column, at) in board.columns" :key="column.id" class="column" :class="{ movable: board.admin }" :data-id="column.id">
          <header>
            <form v-if="writing?.kind === 'rename' && writing.column === column.id" class="writer" @submit.prevent="submit" @keydown.esc="writing = null">
              <input v-model="text" type="text" dir="auto" maxlength="60" :aria-label="t('tasks.columnName')" />
            </form>
            <h2 v-else dir="auto">{{ column.name }}</h2>
            <span class="count">{{ cardsOf(column).length }}</span>
            <div v-if="board.admin" class="menu" @keydown.esc="menu = null">
              <button type="button" class="plain" :aria-label="t('tasks.columnMenu', { name: column.name })" :aria-expanded="menu === column.id" @click="menu = menu === column.id ? null : column.id">⋯</button>
              <div v-if="menu === column.id" class="items card">
                <button type="button" class="plain" @click="write('rename', column.id, column.name)">{{ t('tasks.rename') }}</button>
                <button type="button" class="plain" :disabled="at === 0" @click="shift(column, -1)">{{ t('tasks.moveBack') }}</button>
                <button type="button" class="plain" :disabled="at === board.columns.length - 1" @click="shift(column, 1)">{{ t('tasks.moveForward') }}</button>
                <button type="button" class="plain" :disabled="board.columns.length === 1" @click="askRemove(column)">{{ t('tasks.removeColumn') }}</button>
              </div>
            </div>
          </header>

          <ul v-sortable="cardDrag" class="cards" :data-id="column.id">
            <li v-for="k in cardsOf(column)" :key="k.id" :data-id="k.id">
              <button type="button" class="task" @click="openCard(k.id)">
                <span class="name" dir="auto">{{ k.title }}</span>
                <span v-if="k.assignee || k.due || k.has_description" class="meta">
                  <bdi v-if="k.assignee" class="who">{{ k.assignee }}</bdi>
                  <span v-if="k.due" :class="{ late: late(k) }">{{ formatDay(k.due) }}<template v-if="late(k)"> <span class="flag">{{ t('tasks.overdue') }}</span></template></span>
                  <span v-if="k.has_description" class="more" :title="t('tasks.hasDescription')" :aria-label="t('tasks.hasDescription')">≡</span>
                </span>
              </button>
            </li>
          </ul>

          <form v-if="writing?.kind === 'card' && writing.column === column.id" class="writer" @submit.prevent="submit" @keydown.esc="writing = null">
            <input v-model="text" type="text" dir="auto" maxlength="200" :aria-label="t('tasks.cardTitle')" :placeholder="t('tasks.cardTitle')" />
          </form>
          <button v-else type="button" class="plain add" @click="write('card', column.id)">{{ t('tasks.addCard') }}</button>
        </section>

        <i v-if="rtl" class="stop" aria-hidden="true"></i>

        <div v-if="board.admin" class="new-column">
          <form v-if="writing?.kind === 'column'" class="writer" @submit.prevent="submit" @keydown.esc="writing = null">
            <input v-model="text" type="text" dir="auto" maxlength="60" :aria-label="t('tasks.columnName')" :placeholder="t('tasks.columnName')" />
          </form>
          <button v-else type="button" class="secondary" @click="write('column')">+ {{ t('tasks.addColumn') }}</button>
        </div>
      </div>

      <CardDialog v-if="open !== null" :id="open" :board="board" @close="open = null" @changed="load(true)" />
      <BoardSettings v-if="showing === 'members'" :board="board" :problem="problem" @close="showing = ''" @act="act" @deleted="back" />
      <ArchivedCards v-if="showing === 'archived'" :board="board" @close="showing = ''" @changed="load(true)" />
      <Dialog v-if="removing" :title="t('tasks.removeColumn')" @close="removing = null">
        <form @submit.prevent="remove">
          <p><bdi>{{ removing.name }}</bdi></p>
          <label class="target">
            {{ t('tasks.cardsGoTo') }}
            <select v-model="target">
              <option v-for="c in board.columns.filter((c) => c.id !== removing!.id)" :key="c.id" :value="c.id">{{ c.name }}</option>
            </select>
          </label>
          <button type="submit">{{ t('tasks.removeColumn') }}</button>
        </form>
      </Dialog>
    </template>
    <p v-else-if="!problem" role="status">{{ t('common.loading') }}</p>
  </div>
</template>

<style scoped>
.top {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.5rem 1rem;
  margin-bottom: 1rem;
}
.crumb {
  width: 100%;
  margin: 0;
}
h1 {
  margin: 0;
  margin-inline-end: auto;
  overflow-wrap: anywhere;
}
.columns {
  display: flex;
  align-items: flex-start;
  gap: 0.75rem;
  overflow-x: auto;
  padding-bottom: 0.75rem;
}
.column {
  flex: 0 0 17.5rem;
  display: flex;
  flex-direction: column;
  max-height: max(24rem, calc(100dvh - 13rem));
  background: color-mix(in srgb, var(--text) 5%, var(--bg));
  border-radius: 10px;
  padding: 0.5rem;
}
.column > header {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  padding: 0.15rem 0.35rem 0.5rem;
}
h2 {
  margin: 0;
  font-size: 0.95rem;
  overflow-wrap: anywhere;
}
.movable > header {
  cursor: grab;
  user-select: none;
}
.count {
  margin-inline-end: auto;
  color: var(--text-dim);
  font-variant-numeric: tabular-nums;
}
.cards {
  list-style: none;
  margin: 0;
  padding: 0;
  min-height: 2.5rem;
  overflow-y: auto;
  overscroll-behavior: contain;
}
.cards li {
  /* Cards out of view are not laid out or painted. */
  content-visibility: auto;
  contain-intrinsic-size: auto 3.75rem;
  margin-bottom: 0.45rem;
}
.task {
  display: grid;
  gap: 0.35rem;
  width: 100%;
  text-align: start;
  background: var(--surface);
  color: var(--text);
  font-weight: 500;
  border: 1px solid var(--border);
  padding: 0.55rem 0.7rem;
  user-select: none;
  -webkit-touch-callout: none;
}
.task:hover:not(:disabled) {
  background: var(--surface);
  border-color: var(--accent);
}
.name {
  overflow-wrap: anywhere;
}
.meta {
  display: flex;
  flex-wrap: wrap;
  gap: 0.25rem 0.6rem;
  font-size: 0.8rem;
  color: var(--text-dim);
}
.who {
  background: var(--accent-soft);
  color: var(--text);
  border-radius: 4px;
  padding: 0 0.35rem;
}
.late {
  color: var(--danger-text);
}
.flag {
  font-weight: 700;
}
.more {
  margin-inline-start: auto;
}
.plain {
  background: none;
  color: var(--text-dim);
}
.plain:hover:not(:disabled) {
  background: var(--surface-hover);
  color: var(--text);
}
.add {
  text-align: start;
}
.writer input {
  width: 100%;
}
.menu {
  position: relative;
}
.menu > .plain {
  padding: 0.15rem 0.6rem;
}
.items {
  position: absolute;
  inset-inline-end: 0;
  z-index: 5;
  display: grid;
  min-width: 11rem;
  padding: 0.3rem;
}
.items button {
  text-align: start;
}
.new-column {
  flex: 0 0 14rem;
}
.target {
  display: grid;
  gap: 0.25rem;
  margin-bottom: 1rem;
}
.stop {
  position: fixed;
  top: 200vh;
  left: 0;
  width: 0;
  height: 0;
}
/* Where a dragged card or column will land. */
.sortable-ghost {
  opacity: 0.35;
}
@media (max-width: 40rem) {
  .column {
    flex-basis: 82vw;
  }
}
</style>

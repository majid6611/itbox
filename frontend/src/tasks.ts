// The Tasks module's data as the pages see it, and keeping one board current.
import { onBeforeUnmount, ref, watch, type Ref } from 'vue'
import { api, ApiError, errorText } from './api/client'
import { t } from './i18n'

export const TASKS = '/portal/tasks'

export type Face = { id: number; title: string; assignee: string | null; due: string | null; has_description: boolean; rev: number }
export type Column = { id: number; name: string; cards: Face[] }
export type Member = { username: string; admin: boolean; disabled: boolean }
export type Board = { id: number; name: string; version: number; admin: boolean; members: Member[]; columns: Column[] }
export type Card = { id: number; column_id: number; title: string; description: string; assignee: string | null; due: string | null; rev: number }

// Said once on the board list after being sent back from a board.
export const notice = ref('')

export function today(): string {
  const d = new Date()
  const two = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${two(d.getMonth() + 1)}-${two(d.getDate())}`
}

const EVERY = 5000

// useBoard loads a board and asks again every few seconds; the server answers
// "nothing new" without sending the board. It waits while the tab is hidden or
// something is being dragged.
export function useBoard(id: Ref<number>, gone: () => void) {
  const board = ref<Board | null>(null)
  const problem = ref('')
  const dragging = ref(false)
  let asked = 0
  let timer: ReturnType<typeof setTimeout> | undefined
  // A change still on its way when the page is left must not start it again.
  let left = false

  async function load(fresh = false) {
    if (left) return
    clearTimeout(timer)
    const mine = ++asked
    const since = !fresh && board.value ? `?since=${board.value.version}` : ''
    try {
      const next = await api.get<Board | undefined>(`${TASKS}/boards/${id.value}${since}`)
      if (mine !== asked) return
      if (next && !dragging.value) board.value = next
    } catch (e) {
      if (mine !== asked) return
      if (e instanceof ApiError && e.status === 404) {
        notice.value = t('tasks.gone')
        gone()
        return
      }
      if (!board.value) problem.value = t('tasks.loadFailed')
    }
    schedule()
  }
  function schedule() {
    clearTimeout(timer)
    timer = setTimeout(() => (document.hidden || dragging.value ? schedule() : load()), EVERY)
  }

  // act makes one change and shows the board as the server now has it,
  // whether or not the change was accepted.
  async function act(change: () => Promise<unknown>) {
    problem.value = ''
    try {
      await change()
    } catch (e) {
      problem.value = errorText(e, t('tasks.failed'))
    }
    await load(true)
  }

  const shown = () => {
    if (!document.hidden && board.value) void load()
  }
  document.addEventListener('visibilitychange', shown)
  watch(
    id,
    () => {
      board.value = null
      problem.value = ''
      void load(true)
    },
    { immediate: true },
  )
  onBeforeUnmount(() => {
    left = true
    asked++
    clearTimeout(timer)
    document.removeEventListener('visibilitychange', shown)
  })
  return { board, problem, dragging, load, act }
}

import { t } from '../i18n'
import type { CalendarEvent, ChatCustomGroup } from '../api/types'
import type { TargetKind } from '../stores/chat'

export interface UnreadRow {
  key: string
  kind: TargetKind
  name: string | number
  label: string
  count: number
}

// Turns the chat store's unread counts (keyed "dm:bob", "group:sales",
// "custom:12") into rows a person can read: who or where, and how many.
export function unreadRows(unread: Record<string, number>, customGroups: ChatCustomGroup[]): UnreadRow[] {
  const rows: UnreadRow[] = []
  for (const [key, count] of Object.entries(unread)) {
    if (!(count > 0)) continue
    const i = key.indexOf(':')
    const kind = key.slice(0, i) as TargetKind
    const raw = key.slice(i + 1)
    if (kind === 'custom') {
      const id = Number(raw)
      rows.push({ key, kind, name: id, count, label: customGroups.find((g) => g.id === id)?.name ?? t('home.aGroupChat') })
    } else {
      rows.push({ key, kind, name: raw, count, label: raw })
    }
  }
  return rows.sort((a, b) => b.count - a.count)
}

// Local midnight to the next local midnight, as ISO strings for the API.
export function todayRange(now: Date): { start: string; end: string } {
  const start = new Date(now.getFullYear(), now.getMonth(), now.getDate())
  const end = new Date(now.getFullYear(), now.getMonth(), now.getDate() + 1)
  return { start: start.toISOString(), end: end.toISOString() }
}

// All-day events first, then by start time.
export function todayEvents(events: CalendarEvent[]): CalendarEvent[] {
  return [...events].sort((a, b) => Number(b.all_day) - Number(a.all_day) || a.start.localeCompare(b.start))
}

export function wikiPathParts(path: string): string[] {
  return path.split('/').filter(Boolean)
}

// The folder a file lives in, from its full path: "alice/docs/a.txt" -> "alice/docs".
export function fileFolder(path: string): string {
  const i = path.lastIndexOf('/')
  return i < 0 ? '' : path.slice(0, i)
}

import { describe, expect, it } from 'vitest'
import { fileFolder, todayEvents, todayRange, unreadRows, wikiPathParts } from '../../src/utils/home'

describe('unreadRows', () => {
  const groups = [{ id: 12, name: 'Launch team', created_by: 'a', members: [] }]
  it('names each thread, biggest first, skipping zeros', () => {
    const rows = unreadRows({ 'dm:bob': 1, 'group:sales': 4, 'custom:12': 2, 'dm:eve': 0 }, groups)
    expect(rows.map((r) => [r.label, r.count, r.kind, r.name])).toEqual([
      ['sales', 4, 'group', 'sales'],
      ['Launch team', 2, 'custom', 12],
      ['bob', 1, 'dm', 'bob'],
    ])
  })
  it('keeps a group name that contains a colon', () => {
    expect(unreadRows({ 'group:a:b': 1 }, [])[0].name).toBe('a:b')
  })
  it('does not show a custom group it cannot name as a bare number', () => {
    expect(unreadRows({ 'custom:99': 1 }, groups)[0].label).toBe('A group chat')
  })
})

describe('today', () => {
  it('covers local midnight to midnight', () => {
    const { start, end } = todayRange(new Date(2026, 11, 16, 15, 30))
    expect(new Date(start).getTime()).toBe(new Date(2026, 11, 16).getTime())
    expect(new Date(end).getTime()).toBe(new Date(2026, 11, 17).getTime())
  })
  it('lists all-day events first, then by start time', () => {
    const ev = (title: string, start: string, all_day = false) => ({ uid: title, calendar: 'company', title, description: '', start, end: start, all_day }) as never
    const out = todayEvents([ev('b', '2026-12-16T14:00:00'), ev('a', '2026-12-16T09:00:00'), ev('day', '2026-12-16', true)])
    expect(out.map((e) => e.title)).toEqual(['day', 'a', 'b'])
  })
})

describe('links', () => {
  it('splits a wiki path for the router', () => {
    expect(wikiPathParts('/guides/onboarding')).toEqual(['guides', 'onboarding'])
    expect(wikiPathParts('guides//x/')).toEqual(['guides', 'x'])
  })
  it('gives the folder holding a file', () => {
    expect(fileFolder('alice/docs/a.txt')).toBe('alice/docs')
    expect(fileFolder('alice/a.txt')).toBe('alice')
    expect(fileFolder('a.txt')).toBe('')
  })
})

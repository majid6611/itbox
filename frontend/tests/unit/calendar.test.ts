import { expect, it } from 'vitest'
import { spansMultipleDays } from '../../src/utils/calendarDays'

it('counts calendar dates across both New York clock changes', () => {
  const previous = process.env.TZ
  try {
    process.env.TZ = 'America/New_York'
    for (const [month, day, hours] of [[2, 8, 23], [10, 1, 25]]) {
      const start = new Date(2026, month, day)
      const end = new Date(2026, month, day + 1)
      expect(end.getTime() - start.getTime()).toBe(hours * 3600000)
      expect(spansMultipleDays(start, end)).toBe(false)
      expect(spansMultipleDays(start, new Date(2026, month, day + 2))).toBe(true)
    }
  } finally {
    if (previous === undefined) delete process.env.TZ
    else process.env.TZ = previous
  }
})

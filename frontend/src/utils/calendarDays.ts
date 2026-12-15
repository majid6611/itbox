// FullCalendar supplies an exclusive end at local midnight for all-day selections.
export function spansMultipleDays(start: Date, end: Date) {
  const tomorrow = new Date(start)
  tomorrow.setDate(tomorrow.getDate() + 1)
  return end > tomorrow
}

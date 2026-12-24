import { t, tn, formatDate } from '../i18n'
// "5 minutes ago", "yesterday", "3 days ago" — and a plain date after a month.
export function timeAgo(iso?: string): string {
  if (!iso) return t('time.never')
  const seconds = Math.max(0, (Date.now() - new Date(iso).getTime()) / 1000)
  if (seconds < 60) return t('time.justNow')
  const minutes = Math.floor(seconds / 60)
  if (minutes < 60) return tn('time.minutes', minutes)
  const hours = Math.floor(minutes / 60)
  if (hours < 24) return tn('time.hours', hours)
  const days = Math.floor(hours / 24)
  if (days === 1) return t('time.yesterday')
  if (days < 31) return tn('time.days', days)
  return formatDate(iso)
}

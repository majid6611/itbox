import { createI18n } from 'vue-i18n'
import en from '../locales/en.json'

// Adding a language: add it here, add locales/<code>.json, and add the code to
// the backend (internal/api/language.go) and install.sh.
export const LANGUAGES = [
  { code: 'en', name: 'English', dir: 'ltr' },
  { code: 'fr', name: 'Français', dir: 'ltr' },
  { code: 'es', name: 'Español', dir: 'ltr' },
  { code: 'fa', name: 'فارسی', dir: 'rtl' },
] as const

export type Language = (typeof LANGUAGES)[number]['code']

const loaders: Record<Exclude<Language, 'en'>, () => Promise<{ default: unknown }>> = {
  fr: () => import('../locales/fr.json'),
  es: () => import('../locales/es.json'),
  fa: () => Promise.all([import('../locales/fa.json'), import('@fontsource-variable/vazirmatn')]).then(([m]) => m),
}

export const isLanguage = (code: unknown): code is Language => LANGUAGES.some((l) => l.code === code)

export const i18n = createI18n({
  legacy: false,
  locale: 'en' as string,
  fallbackLocale: 'en',
  messages: { en } as Record<string, any>,
  // French counts 0 as singular, unlike the default rule.
  pluralRules: { fr: (n: number) => (n > 1 ? 1 : 0) },
  missingWarn: false,
  fallbackWarn: false,
})

const LAST_KEY = 'itbox:language'
function lastUsed(): Language | '' {
  try {
    const l = localStorage.getItem(LAST_KEY)
    return isLanguage(l) ? l : ''
  } catch {
    return ''
  }
}

let company: Language = 'en'
// null = nobody signed in; '' = signed in and following the company.
let personal: Language | '' | null = null
let wanted: Language = 'en'
let loading: Promise<void> = Promise.resolve()

// A signed-in person's choice wins over the company's. Sign-in pages use what
// this browser showed last.
function apply() {
  const next = personal === null ? lastUsed() || company : personal || company
  if (personal !== null) {
    try {
      localStorage.setItem(LAST_KEY, next)
    } catch {
      // Private browsing: the sign-in page just falls back to the company's.
    }
  }
  wanted = next
  if (next === 'en' || i18n.global.availableLocales.includes(next)) {
    show(next)
    loading = Promise.resolve()
    return loading
  }
  loading = loaders[next]().then((m) => {
    i18n.global.setLocaleMessage(next, m.default as any)
    if (wanted === next) show(next)
  }).catch(() => {
    // Offline or a stale build: stay in the language already showing.
  })
  return loading
}

function show(code: Language) {
  i18n.global.locale.value = code
  document.documentElement.lang = code
  document.documentElement.dir = LANGUAGES.find((l) => l.code === code)!.dir
}

export function setCompanyLanguage(code: unknown) {
  if (isLanguage(code)) company = code
  return apply()
}

/** undefined or null: nobody is signed in. '': follow the company. */
export function setPersonalLanguage(code: unknown) {
  personal = code === null || code === undefined ? null : isLanguage(code) ? code : ''
  return apply()
}

export const initLanguage = () => apply()
export const language = () => i18n.global.locale.value as Language

// The browser's own formats for English (as before); Persian gets the Persian
// calendar and digits from 'fa-IR'.
export function intlLocale(): string | undefined {
  const l = language()
  return l === 'en' ? undefined : l === 'fa' ? 'fa-IR' : l
}

type DateValue = string | number | Date

export const formatDate = (v: DateValue, o?: Intl.DateTimeFormatOptions) => new Date(v).toLocaleDateString(intlLocale(), o)
export const formatDateTime = (v: DateValue, o?: Intl.DateTimeFormatOptions) => new Date(v).toLocaleString(intlLocale(), o)
export const formatTime = (v: DateValue, o?: Intl.DateTimeFormatOptions) => new Date(v).toLocaleTimeString(intlLocale(), o)
/** A calendar day stored as YYYY-MM-DD: shown as stored in English. */
export const formatDay = (day: string) => (language() === 'en' ? day : formatDate(day, { timeZone: 'UTC' }))
export const formatNumber = (n: number, o?: Intl.NumberFormatOptions) => (language() === 'fa' || o ? n.toLocaleString(intlLocale(), o) : String(n))

type Params = Record<string, string | number>

// Numbers passed in are written in the reader's digits; pass identifiers that
// must stay as they are (ports, extensions) as strings.
function localise(params?: Params) {
  if (!params) return {}
  return Object.fromEntries(Object.entries(params).map(([k, v]) => [k, typeof v === 'number' ? formatNumber(v) : v]))
}

export const t = (key: string, params?: Params): string => i18n.global.t(key, localise(params))
/** Plural: the message is "one | many" and can use {n}. */
export const tn = (key: string, count: number, params?: Params): string =>
  i18n.global.t(key, localise({ n: count, ...params }), count)

/** "20 KB", with the reader's unit names and digits. Below 10 keeps one decimal. */
export function formatSize(bytes: number): string {
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let v = bytes
  let i = 0
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i++
  }
  const digits = i && v < 10 ? 1 : 0
  return `${language() === 'en' ? v.toFixed(digits) : formatNumber(Number(v.toFixed(digits)), { minimumFractionDigits: digits })} ${t(`common.units.${units[i]}`)}`
}

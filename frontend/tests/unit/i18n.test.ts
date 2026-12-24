import { beforeEach, expect, it } from 'vitest'
import { createI18n } from 'vue-i18n'
import { LANGUAGES, language, setCompanyLanguage, setPersonalLanguage, tn, formatNumber } from '../../src/i18n'
import en from '../../src/locales/en.json'
import fr from '../../src/locales/fr.json'
import es from '../../src/locales/es.json'
import fa from '../../src/locales/fa.json'

const files: Record<string, object> = { en, fr, es, fa }

function flat(o: object, prefix = ''): Record<string, string> {
  return Object.entries(o).reduce((all, [k, v]) => ({ ...all, ...(typeof v === 'string' ? { [prefix + k]: v } : flat(v, `${prefix}${k}.`)) }), {})
}
const placeholders = (s: string) => [...new Set(s.match(/\{[a-zA-Z]\w*\}/g) ?? [])].sort()

it('every language has the English keys, placeholders and plural forms', () => {
  const source = flat(en)
  for (const { code } of LANGUAGES) {
    const other = flat(files[code])
    expect(Object.keys(other).sort(), code).toEqual(Object.keys(source).sort())
    for (const [key, text] of Object.entries(source)) {
      expect(placeholders(other[key]), `${code} ${key}`).toEqual(placeholders(text))
      expect(other[key].includes(' | '), `${code} ${key} plural`).toBe(text.includes(' | '))
      expect(other[key].trim(), `${code} ${key}`).not.toBe('')
    }
  }
})

it('every message compiles', () => {
  for (const [code, messages] of Object.entries(files)) {
    const i = createI18n({ legacy: false, locale: code, messages: { [code]: messages as any } })
    for (const key of Object.keys(flat(messages))) expect(() => i.global.t(key), `${code} ${key}`).not.toThrow()
  }
})

beforeEach(async () => {
  localStorage.clear()
  await setPersonalLanguage(null)
  await setCompanyLanguage('en')
})

it('a personal choice beats the company language, and sets the direction', async () => {
  await setCompanyLanguage('fr')
  expect(language()).toBe('fr')
  await setPersonalLanguage('fa')
  expect([language(), document.documentElement.dir]).toEqual(['fa', 'rtl'])
  expect(formatNumber(12)).toBe('۱۲')
  await setPersonalLanguage('')
  expect([language(), document.documentElement.dir]).toEqual(['fr', 'ltr'])
})

it('sign-in pages keep the language this browser showed last', async () => {
  await setPersonalLanguage('es')
  await setPersonalLanguage(null)
  expect(language()).toBe('es')
})

it('an unsupported code is ignored', async () => {
  localStorage.setItem('itbox:language', 'xx')
  await setPersonalLanguage(null)
  await setCompanyLanguage('de')
  expect(language()).toBe('en')
})

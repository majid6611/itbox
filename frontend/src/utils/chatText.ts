// Text rules for chat that the page and the tests share.

const escape = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')

// "@name" as its own word, ignoring case: not inside an email address or a
// longer name ("@alice-smith" is not "@alice"); a full stop right after it
// still counts. The chat service uses the same rule to count unread mentions.
export function mentionsUser(content: string, username: string): boolean {
  return new RegExp(`(^|[^\\w.-])@${escape(username)}($|[^\\w-])`, 'i').test(content)
}

export interface TextPiece {
  text: string
  mention?: 'me' | 'other'
}

// Splits plain text so that @name of a real person can be highlighted.
export function mentionTokens(text: string, users: string[], me: string): TextPiece[] {
  const known = new Map(users.map((u) => [u.toLowerCase(), u]))
  const out: TextPiece[] = []
  let last = 0
  for (const m of text.matchAll(/(^|[^\w.-])@([\w.-]*[\w])/g)) {
    const name = known.get(m[2].toLowerCase())
    if (!name) continue
    const start = m.index! + m[1].length
    if (start > last) out.push({ text: text.slice(last, start) })
    out.push({ text: '@' + m[2], mention: name.toLowerCase() === me.toLowerCase() ? 'me' : 'other' })
    last = start + 1 + m[2].length
  }
  if (last < text.length) out.push({ text: text.slice(last) })
  return out.length ? out : [{ text }]
}

// The "@word" being typed right at the caret, if any: where it starts and
// what has been typed after the @.
export function mentionQuery(draft: string, caret: number): { start: number; query: string } | null {
  const m = /(^|[^\w.-])@([\w.-]*)$/.exec(draft.slice(0, caret))
  if (!m) return null
  return { start: m.index + m[1].length, query: m[2] }
}

// Puts the chosen person in place of what was typed, plus a space after.
export function applyMention(draft: string, start: number, caret: number, username: string): { text: string; caret: number } {
  const insert = '@' + username + ' '
  return { text: draft.slice(0, start) + insert + draft.slice(caret), caret: start + insert.length }
}

export function isImageName(filename: string): boolean {
  return /\.(png|jpe?g|gif|webp)$/i.test(filename)
}

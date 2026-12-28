// Types and helpers for the Email pages.
export interface Address { name?: string; email: string }
export interface MailAccount { id: number; username?: string; address: string; name: string; problem: string; synced_at: string | null }
export interface MailFolder { id: number; name: string; role: string; unread: number }
export interface MailSummary {
  id: number; account_id: number; folder_id: number; subject: string; from_name: string; from_addr: string
  to: string; date: string; seen: boolean; flagged: boolean; answered: boolean; has_files: boolean; snippet: string
}
export interface MailFile { n: number; name: string; type: string; size: number }
export interface MailMessage extends MailSummary {
  role: string; from: Address; to_list: Address[] | null; cc_list: Address[] | null; bcc_list: Address[] | null
  text: string; html: string; files: MailFile[]
}
// What the writing window starts with.
export interface Draft {
  account: number; to: string; cc: string; bcc: string; subject: string; text: string
  reply_to?: number; forward_of?: number; draft_id?: number
  // Attachments already on the server, from the draft or the forwarded message.
  kept: MailFile[]
}

export const addressText = (a: Address) => (a.name ? `"${a.name.replace(/["\\]/g, '')}" <${a.email}>` : a.email)
export const addressList = (list: Address[] | null | undefined) => (list ?? []).map(addressText).join(', ')

const prefixed = (prefix: string, subject: string) => (subject.toLowerCase().startsWith(prefix.toLowerCase()) ? subject : `${prefix} ${subject}`)

export const quoted = (heading: string, text: string) => `\n\n${heading}\n${text.split('\n').map((l) => `> ${l}`).join('\n')}`

export function reply(m: MailMessage, me: string, all: boolean, heading: string): Draft {
  // Answering my own sent message goes to the same people, not to me.
  const mine = m.from.email.toLowerCase() === me.toLowerCase()
  const others = (list: Address[] | null) => (list ?? []).filter((a) => a.email.toLowerCase() !== me.toLowerCase())
  const to = mine ? (m.to_list ?? []) : [m.from]
  const cc = all ? (mine ? (m.cc_list ?? []) : [...others(m.to_list), ...others(m.cc_list)]) : []
  return {
    account: m.account_id, to: addressList(to), cc: addressList(cc), bcc: '',
    subject: prefixed('Re:', m.subject), text: quoted(heading, m.text), reply_to: m.id, kept: [],
  }
}

export function forward(m: MailMessage, heading: string): Draft {
  return {
    account: m.account_id, to: '', cc: '', bcc: '', subject: prefixed('Fwd:', m.subject),
    text: `\n\n${heading}\n\n${m.text}`, forward_of: m.id, kept: [...m.files],
  }
}

export function editDraft(m: MailMessage): Draft {
  return {
    account: m.account_id, to: addressList(m.to_list), cc: addressList(m.cc_list), bcc: addressList(m.bcc_list),
    subject: m.subject, text: m.text, draft_id: m.id, kept: [...m.files],
  }
}

// frameDocument wraps a stranger's HTML for a sandboxed frame: the policy comes
// first, so nothing in the message can loosen it. Without scripts, forms or
// remote requests; pictures from the internet only when asked for, because
// loading one tells the sender the message was opened.
export function frameDocument(html: string, pictures: boolean): string {
  const images = pictures ? 'data: https:' : 'data:'
  return (
    '<!doctype html><meta charset="utf-8">' +
    `<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; img-src ${images}">` +
    '<meta name="referrer" content="no-referrer"><base target="_blank">' +
    '<style>body{margin:8px;background:#fff;color:#111;font:14px system-ui,sans-serif;overflow-wrap:anywhere}img{max-width:100%;height:auto}</style>' +
    html
  )
}

export const hasRemotePictures = (html: string) => /(src|background)\s*=\s*["']?\s*https?:|url\(\s*["']?https?:/i.test(html)

export function toBase64(file: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const r = new FileReader()
    r.onload = () => resolve(String(r.result).split(',', 2)[1] ?? '')
    r.onerror = () => reject(r.error)
    r.readAsDataURL(file)
  })
}

export async function fetchBlob(url: string): Promise<Blob> {
  const res = await fetch(url, { credentials: 'include' })
  if (!res.ok) throw new Error(String(res.status))
  return res.blob()
}

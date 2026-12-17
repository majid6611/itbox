// Pure helpers for the desktop app — no Electron in here, so they are unit tested.

const BAD_ADDRESS = 'That server address doesn’t look right. Use something like chat.company.com or http://192.168.1.10.'

// The server origins to try for what was typed. With a scheme, just that one;
// without, https first and then plain http (small offices often run http).
function serverCandidates(input) {
  const text = String(input || '').trim()
  if (!text) throw new Error(BAD_ADDRESS)
  const hasScheme = /^[a-z][a-z0-9+.-]*:\/\//i.test(text)
  if (!hasScheme && /^[a-z][a-z0-9+.-]*:(?!\d+(\/|$))/i.test(text)) throw new Error(BAD_ADDRESS) // javascript:, mailto: ...
  const tries = hasScheme ? [text] : ['https://' + text, 'http://' + text]
  const out = []
  for (const t of tries) {
    let u
    try {
      u = new URL(t)
    } catch {
      throw new Error(BAD_ADDRESS)
    }
    if ((u.protocol !== 'http:' && u.protocol !== 'https:') || !u.hostname || /\s/.test(text)) throw new Error(BAD_ADDRESS)
    out.push(u.origin)
  }
  return out
}

// The web app puts the unread count at the front of the page title: "(3) Name".
function unreadFromTitle(title) {
  const m = /^\((\d+)\+?\)\s/.exec(String(title || ''))
  return m ? Number(m[1]) : 0
}

function sameOrigin(url, origin) {
  try {
    return new URL(url).origin === new URL(origin).origin
  } catch {
    return false
  }
}

function isLoginUrl(url, origin) {
  try {
    const u = new URL(url)
    return u.origin === new URL(origin).origin && u.pathname.startsWith('/portal/login')
  } catch {
    return false
  }
}

function loginFailure(status) {
  if (status === 401) return 'Wrong username or password.'
  if (status === 429) return 'Too many attempts. Wait a minute and try again.'
  if (status >= 500) return 'The server is unavailable right now. Try again in a moment.'
  return 'That address doesn’t look like an ITBox server. Check the address and try again.'
}

module.exports = { serverCandidates, unreadFromTitle, sameOrigin, isLoginUrl, loginFailure }

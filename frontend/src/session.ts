function loginPath(employee: boolean) {
  return employee ? '/portal/login' : '/login'
}

function redirect(employee: boolean) {
  const path = window.location.pathname
  if (path.startsWith('/portal') === employee && path !== loginPath(employee)) {
    window.location.replace(loginPath(employee))
  }
}

export async function checkSession(path: string) {
  if (['/auth/login', '/portal/login', '/auth/me', '/portal/me', '/theme'].includes(path)) return
  // A module can reject its own credentials while the platform session remains valid.
  const employee = path.startsWith('/portal/')
  try {
    const response = await fetch(employee ? '/api/portal/me' : '/api/auth/me', {
      credentials: 'include', cache: 'no-store', signal: AbortSignal.timeout(15000),
    })
    if (response.status === 401) redirect(employee)
  } catch {
    // The original request reports the error. An outage cannot confirm expiry.
  }
}

const logoutKey = 'itbox:logout'
export function signedOut(employee: boolean) {
  try {
    localStorage.setItem(logoutKey, JSON.stringify({ employee, time: Date.now() }))
  } catch {
    // Storage may be disabled. Still clear this tab.
  }
  redirect(employee)
}

window.addEventListener('storage', event => {
  if (event.key !== logoutKey || !event.newValue) return
  try {
    const { employee } = JSON.parse(event.newValue)
    if (typeof employee === 'boolean') redirect(employee)
  } catch {
    // Ignore malformed events.
  }
})

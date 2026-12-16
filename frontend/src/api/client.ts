import { checkSession } from '../session'

export function loginError(e: unknown): string {
  if (e instanceof ApiError) {
    if (e.status === 401) return 'Incorrect account or password.'
    if (e.status === 429) return 'Too many login attempts. Try again later.'
    if (e.status === 400) return errorText(e, 'Check your login details.')
  }
  return 'Sign-in is temporarily unavailable. Check your connection and try again.'
}

const BASE = '/api'

export class ApiError extends Error {
  status: number
  constructor(status: number, message: string) {
    super(message)
    this.status = status
  }
}

// The API's error body is JSON ({"detail": "..."}); this returns just the
// sentence for showing to a person, or fallback when there isn't one.
export function errorText(e: unknown, fallback: string): string {
  if (e instanceof ApiError) {
    try {
      const detail = JSON.parse(e.message).detail
      if (typeof detail === 'string' && detail) return detail
    } catch {
      /* not JSON */
    }
  }
  return fallback
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await fetch(`${BASE}${path}`, {
    method,
    signal: path === '/auth/me' || path === '/portal/me' ? AbortSignal.timeout(15000) : undefined,
    credentials: 'include',
    headers: body !== undefined ? { 'Content-Type': 'application/json' } : {},
    body: body !== undefined ? JSON.stringify(body) : undefined,
  })

  if (!res.ok) {
    if (res.status === 401) void checkSession(path)
    const text = await res.text().catch(() => res.statusText)
    throw new ApiError(res.status, text || res.statusText)
  }

  if (res.status === 204) {
    return undefined as T
  }
  return (await res.json()) as T
}

async function upload<T>(path: string, form: FormData): Promise<T> {
  const res = await fetch(`${BASE}${path}`, {
    method: 'POST',
    credentials: 'include',
    body: form,
  })
  if (!res.ok) {
    if (res.status === 401) void checkSession(path)
    const text = await res.text().catch(() => res.statusText)
    throw new ApiError(res.status, text || res.statusText)
  }
  return (await res.json()) as T
}

// Sends one file to the web file browser as the raw request body, so a big
// file streams instead of being read into memory by the page or the server.
async function putFile(dir: string, name: string, file: File): Promise<{ name: string }> {
  const res = await fetch(`${BASE}/portal/files/upload?path=${encodeURIComponent(dir)}&name=${encodeURIComponent(name)}`, {
    method: 'PUT',
    credentials: 'include',
    body: file,
  })
  if (!res.ok) {
    if (res.status === 401) void checkSession('/portal/files/upload')
    const text = await res.text().catch(() => res.statusText)
    throw new ApiError(res.status, text || res.statusText)
  }
  return (await res.json()) as { name: string }
}

export const api = {
  get: <T>(path: string) => request<T>('GET', path),
  post: <T>(path: string, body?: unknown) => request<T>('POST', path, body ?? {}),
  put: <T>(path: string, body?: unknown) => request<T>('PUT', path, body ?? {}),
  patch: <T>(path: string, body?: unknown) => request<T>('PATCH', path, body ?? {}),
  delete: <T>(path: string) => request<T>('DELETE', path),
  upload: <T>(path: string, form: FormData) => upload<T>(path, form),
  putFile,
}

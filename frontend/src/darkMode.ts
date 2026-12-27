// Light or dark pages. The signed-in person's choice is saved with their
// account; this browser remembers the last one shown, for the sign-in pages.
const KEY = 'itbox:dark'

export function showDark(dark: boolean) {
  document.documentElement.dataset.mode = dark ? 'dark' : 'light'
  try {
    localStorage.setItem(KEY, dark ? '1' : '')
  } catch {
    // Private browsing: the sign-in page is just light.
  }
}

export function lastDark(): boolean {
  try {
    return localStorage.getItem(KEY) === '1'
  } catch {
    return false
  }
}

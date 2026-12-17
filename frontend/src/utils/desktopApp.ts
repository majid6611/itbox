export const RELEASES_PAGE = 'https://github.com/majid6611/itbox/releases?q=desktop-v&expanded=true'
export const RELEASES_API = 'https://api.github.com/repos/majid6611/itbox/releases?per_page=30'

export type DesktopOS = 'windows' | 'mac' | 'linux'

const EXT: Record<DesktopOS, string> = { windows: '.exe', mac: '.dmg', linux: '.appimage' }
export const OS_LABEL: Record<DesktopOS, string> = { windows: 'Windows', mac: 'macOS', linux: 'Linux' }

// Which desktop app build fits this computer. Phones and unknowns get null.
export function detectOS(userAgent: string): DesktopOS | null {
  if (/android|iphone|ipad|ipod/i.test(userAgent)) return null
  if (/windows/i.test(userAgent)) return 'windows'
  if (/mac/i.test(userAgent)) return 'mac'
  if (/linux|x11/i.test(userAgent)) return 'linux'
  return null
}

interface Release { tag_name: string; draft?: boolean; prerelease?: boolean; assets?: { name: string; browser_download_url: string }[] }

// The installer for this OS in the newest desktop release (tags "desktop-v…").
export function pickDownload(releases: Release[], os: DesktopOS): string | null {
  for (const r of releases) {
    if (!r.tag_name.startsWith('desktop-v') || r.draft || r.prerelease) continue
    const a = (r.assets ?? []).find(x => x.name.toLowerCase().endsWith(EXT[os]))
    if (a) return a.browser_download_url
  }
  return null
}

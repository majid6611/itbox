import { describe, it, expect } from 'vitest'
import { detectOS, pickDownload } from '../../src/utils/desktopApp'

const rel = (tag: string, names: string[], extra = {}) => ({ tag_name: tag, assets: names.map(n => ({ name: n, browser_download_url: `https://x/${tag}/${n}` })), ...extra })

describe('desktop app download', () => {
  it('recognises the computer from the browser', () => {
    expect(detectOS('Mozilla/5.0 (Windows NT 10.0; Win64; x64)')).toBe('windows')
    expect(detectOS('Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)')).toBe('mac')
    expect(detectOS('Mozilla/5.0 (X11; Linux x86_64)')).toBe('linux')
    expect(detectOS('Mozilla/5.0 (Linux; Android 14)')).toBeNull()
    expect(detectOS('Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X)')).toBeNull()
  })
  it('picks the installer from the newest desktop release, ignoring server releases', () => {
    const list = [
      rel('v1.0.2', ['server.tar.gz']),
      rel('desktop-v1.0.1', ['ITBox.Chat.Setup.1.0.1.exe', 'ITBox-Chat-1.0.1.dmg', 'ITBox-Chat-1.0.1.AppImage', 'itbox-chat_1.0.1_amd64.deb']),
      rel('desktop-v1.0.0', ['ITBox.Chat.Setup.1.0.0.exe']),
    ]
    expect(pickDownload(list, 'windows')).toBe('https://x/desktop-v1.0.1/ITBox.Chat.Setup.1.0.1.exe')
    expect(pickDownload(list, 'mac')).toBe('https://x/desktop-v1.0.1/ITBox-Chat-1.0.1.dmg')
    expect(pickDownload(list, 'linux')).toBe('https://x/desktop-v1.0.1/ITBox-Chat-1.0.1.AppImage')
  })
  it('skips drafts and releases without that installer; null when none', () => {
    const list = [rel('desktop-v2', ['a.exe'], { draft: true }), rel('desktop-v1', ['a.exe'])]
    expect(pickDownload(list, 'windows')).toBe('https://x/desktop-v1/a.exe')
    expect(pickDownload(list, 'mac')).toBeNull()
  })
})

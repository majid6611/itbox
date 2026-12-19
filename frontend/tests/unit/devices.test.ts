import { expect, it } from 'vitest'
import { ago, deviceTitle, matchesDevice } from '../../src/stores/devices'
import type { NetworkDevice } from '../../src/api/types'

const d: NetworkDevice = {
  id: 1, mac: 'aa:bb:cc:dd:ee:01', ip: '192.168.1.20', vendor: 'Apple', name: "Sara's phone",
  approved: true, online: true, private_mac: false, first_seen: '', last_seen: '',
}

it('finds devices by name, maker, address or MAC', () => {
  expect(matchesDevice(d, '')).toBe(true)
  expect(matchesDevice(d, 'sara')).toBe(true)
  expect(matchesDevice(d, 'apple')).toBe(true)
  expect(matchesDevice(d, '192.168.1.2')).toBe(true)
  expect(matchesDevice(d, 'DD:EE')).toBe(true)
  expect(matchesDevice(d, 'printer')).toBe(false)
})

it('titles a device by name, then maker, then a hint', () => {
  expect(deviceTitle(d)).toBe("Sara's phone")
  expect(deviceTitle({ ...d, name: '' })).toBe('Apple')
  expect(deviceTitle({ ...d, name: '', vendor: '', private_mac: true })).toMatch(/private address/)
  expect(deviceTitle({ ...d, name: '', vendor: '' })).toBe('Unknown device')
})

it('says how long ago in plain words', () => {
  const now = Date.parse('2026-12-19T12:00:00Z')
  expect(ago('2026-12-19T11:59:30Z', now)).toBe('just now')
  expect(ago('2026-12-19T11:40:00Z', now)).toBe('20 minutes ago')
  expect(ago('2026-12-19T09:00:00Z', now)).toBe('3 hours ago')
  expect(ago('2026-12-15T12:00:00Z', now)).toBe('4 days ago')
  expect(ago('nonsense', now)).toBe('—')
})

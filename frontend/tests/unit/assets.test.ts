import { expect, it } from 'vitest'
import { matchesAsset } from '../../src/stores/assets'
import type { Asset } from '../../src/api/types'

const laptop: Asset = {
  id: 1, name: 'Reception laptop', kind: 'laptop', assigned_to: 'Alice A', serial: 'SN-4821',
  purchased: '2024-01-10', warranty_ends: '2027-01-10', notes: 'Docking station in drawer', warranty: 'ok',
}

it('finds equipment by name, person, serial number or notes', () => {
  expect(matchesAsset(laptop, '')).toBe(true)
  expect(matchesAsset(laptop, 'reception')).toBe(true)
  expect(matchesAsset(laptop, 'alice')).toBe(true)
  expect(matchesAsset(laptop, 'sn-48')).toBe(true)
  expect(matchesAsset(laptop, 'docking')).toBe(true)
  expect(matchesAsset(laptop, 'printer')).toBe(false)
})

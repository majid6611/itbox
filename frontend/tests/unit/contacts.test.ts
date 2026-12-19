import { expect, it } from 'vitest'
import { matchesContact } from '../../src/stores/contacts'
import type { Contact } from '../../src/api/types'

const ann: Contact = {
  id: '1', book: 'company', name: 'Ann Lee', organization: 'Acme Ltd', title: 'Accountant',
  phones: [{ label: 'mobile', value: '(403) 555-0100' }], emails: [{ label: 'work', value: 'ann@acme.example' }],
}

it('finds a contact by name, company, email or part of a phone number', () => {
  expect(matchesContact(ann, '')).toBe(true)
  expect(matchesContact(ann, 'ann l')).toBe(true)
  expect(matchesContact(ann, 'ACME')).toBe(true)
  expect(matchesContact(ann, 'ann@acme')).toBe(true)
  expect(matchesContact(ann, '403 555')).toBe(true)
  expect(matchesContact(ann, '4035550100')).toBe(true)
  expect(matchesContact(ann, 'bob')).toBe(false)
  expect(matchesContact(ann, '99')).toBe(false)
})

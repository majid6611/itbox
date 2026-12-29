import { describe, expect, it } from 'vitest'
import { sipneticQr } from '../../src/sipneticQr'

describe('sipneticQr', () => {
  it('writes the account the way Sipnetic reads it', () => {
    expect(sipneticQr('10.0.0.5', '102', 'abc', 'Sam')).toBe(
      'd=10.0.0.5;u=102;p=abc;n=Sam;au=102;R=1;dt=0;op=10.0.0.5:5060;exp=120;vm=*97;',
    )
  })

  it('doubles a semicolon inside a value', () => {
    expect(sipneticQr('10.0.0.5', '102', 'a;b', 'Sam; desk')).toContain('p=a;;b;n=Sam;; desk;')
  })
})

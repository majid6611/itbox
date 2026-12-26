import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import GroupPicker from '../../src/components/GroupPicker.vue'

const all = ['partners', 'payroll', 'sales']
const boxes = (w: ReturnType<typeof mount>) => w.findAll<HTMLInputElement>('input[type=checkbox]')

describe('group picker', () => {
  it('ticks the person\'s groups and reports the whole new list', async () => {
    const w = mount(GroupPicker, { props: { groups: all, modelValue: ['partners'] } })
    expect(boxes(w).map((b) => b.element.checked)).toEqual([true, false, false])
    await boxes(w)[1].setValue(true)
    expect(w.emitted('update:modelValue')?.at(-1)).toEqual([['partners', 'payroll']])
  })

  it('will not untick the last group when one is required', () => {
    const w = mount(GroupPicker, { props: { groups: all, modelValue: ['partners'], keepOne: true } })
    expect(boxes(w).map((b) => b.element.disabled)).toEqual([true, false, false])
  })
})

// v-sortable: drag and drop for a list Vue renders. Sortable moves the element
// itself; on drop it is put back where it was and the data is changed instead,
// so the page and the data can't disagree.
import Sortable, { type Options } from 'sortablejs'
import type { Directive } from 'vue'

export type Drop = { item: number; to: number; before: number | null }
export type SortableValue = {
  options: Options
  dragging: (on: boolean) => void
  drop: (d: Drop) => void
}
type Host = HTMLElement & { sortable?: Sortable; value: SortableValue }

const idOf = (el: Element | null | undefined) => (el instanceof HTMLElement && el.dataset.id ? Number(el.dataset.id) : null)

export const vSortable: Directive<HTMLElement, SortableValue> = {
  mounted(el, binding) {
    const host = el as Host
    host.value = binding.value
    let next: ChildNode | null = null
    host.sortable = Sortable.create(el, {
      // The same drag on every browser and on touch screens.
      forceFallback: true,
      fallbackOnBody: true,
      fallbackTolerance: 4,
      // A finger has to rest a moment, so that swiping still scrolls.
      delay: 200,
      delayOnTouchOnly: true,
      touchStartThreshold: 5,
      scroll: true,
      forceAutoScrollFallback: true,
      bubbleScroll: true,
      scrollSensitivity: 60,
      scrollSpeed: 14,
      animation: 120,
      ...binding.value.options,
      onStart: (e) => {
        next = e.item.nextSibling
        host.value.dragging(true)
      },
      onEnd: (e) => {
        const to = idOf(e.to)
        const before = idOf(e.item.nextElementSibling)
        const moved = e.to !== e.from || e.newDraggableIndex !== e.oldDraggableIndex
        e.from.insertBefore(e.item, next)
        host.value.dragging(false)
        const item = idOf(e.item)
        if (moved && item !== null) host.value.drop({ item, to: to ?? 0, before })
      },
    })
  },
  updated(el, binding) {
    const host = el as Host
    host.value = binding.value
    host.sortable?.option('disabled', !!binding.value.options.disabled)
  },
  unmounted(el) {
    ;(el as Host).sortable?.destroy()
  },
}

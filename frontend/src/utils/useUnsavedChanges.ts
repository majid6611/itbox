import { t } from '../i18n'
import { watch, type Ref } from 'vue'
import { onBeforeRouteLeave } from 'vue-router'

export function useUnsavedChanges(dirty: Ref<boolean>, saving: Ref<boolean>) {
  const canLeave = () => !saving.value && (!dirty.value || window.confirm(t('common.discardChanges')))
  onBeforeRouteLeave(canLeave)
  watch([dirty, saving], ([changed, pending], _, cleanup) => {
    if (!changed && !pending) return
    function warn(event: BeforeUnloadEvent) {
      event.preventDefault()
      event.returnValue = true
    }
    window.addEventListener('beforeunload', warn)
    cleanup(() => window.removeEventListener('beforeunload', warn))
  })
  return canLeave
}

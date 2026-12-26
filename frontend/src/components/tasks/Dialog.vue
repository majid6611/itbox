<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, useId } from 'vue'
import { t } from '../../i18n'

defineProps<{ title: string }>()
const emit = defineEmits<{ close: [] }>()
const box = ref<HTMLElement>()
const heading = useId()
const before = document.activeElement as HTMLElement | null
const onKey = (e: KeyboardEvent) => {
  if (e.key === 'Escape') emit('close')
}
onMounted(() => {
  document.addEventListener('keydown', onKey)
  box.value?.focus()
})
onBeforeUnmount(() => {
  document.removeEventListener('keydown', onKey)
  before?.focus?.()
})
</script>

<template>
  <div class="backdrop" @mousedown.self="emit('close')">
    <div ref="box" class="box card" role="dialog" aria-modal="true" :aria-labelledby="heading" tabindex="-1">
      <header>
        <h2 :id="heading" dir="auto">{{ title }}</h2>
        <button type="button" class="secondary small" @click="emit('close')">{{ t('tasks.close') }}</button>
      </header>
      <slot />
    </div>
  </div>
</template>

<style scoped>
.backdrop {
  position: fixed;
  inset: 0;
  z-index: 50;
  display: grid;
  place-items: center;
  padding: 1rem;
  background: rgba(16, 24, 32, 0.45);
}
.box {
  width: min(34rem, 100%);
  max-height: 100%;
  overflow: auto;
  padding: 1.25rem;
}
header {
  display: flex;
  align-items: start;
  justify-content: space-between;
  gap: 1rem;
  margin-bottom: 0.75rem;
}
h2 {
  margin: 0;
  overflow-wrap: anywhere;
}
</style>

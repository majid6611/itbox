<script setup lang="ts">
import { computed } from 'vue'
import { t } from '../i18n'

// A translated sentence with **bold** terms and `code`. The text is split
// into elements here, never rendered as HTML.
const props = defineProps<{ k: string; params?: Record<string, string> }>()
const parts = computed(() =>
  t(props.k, props.params)
    .split(/(\*\*[^*]+\*\*|`[^`]+`)/)
    .filter(Boolean)
    .map((s) =>
      s.startsWith('**') ? { tag: 'strong', text: s.slice(2, -2) } : s.startsWith('`') ? { tag: 'code', text: s.slice(1, -1) } : { tag: 'span', text: s },
    ),
)
</script>

<template>
  <component :is="p.tag" v-for="(p, i) in parts" :key="i" :dir="p.tag === 'code' ? 'ltr' : undefined">{{ p.text }}</component>
</template>

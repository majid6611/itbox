<script setup lang="ts">
import { ref } from 'vue'
import { errorText } from '../api/client'
import { LANGUAGES, t } from '../i18n'

// A person's own language; the first option follows the company's.
const props = defineProps<{ current: string; save: (language: string) => Promise<void> }>()
const busy = ref(false)
const error = ref('')

async function choose(event: Event) {
  const select = event.target as HTMLSelectElement
  busy.value = true
  error.value = ''
  try {
    await props.save(select.value)
  } catch (e) {
    error.value = errorText(e, t('language.saveFailed'))
    select.value = props.current
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <section class="card language">
    <h2>{{ t('language.title') }}</h2>
    <p class="hint">{{ t('language.hint') }}</p>
    <select :value="current" :disabled="busy" :aria-label="t('language.title')" @change="choose">
      <option value="">{{ t('language.companyDefault') }}</option>
      <option v-for="l in LANGUAGES" :key="l.code" :value="l.code" :lang="l.code">{{ l.name }}</option>
    </select>
    <p v-if="error" role="alert" class="error">{{ error }}</p>
  </section>
</template>

<style scoped>
.language {
  padding: clamp(1rem, 3vw, 1.5rem);
  display: flex;
  flex-direction: column;
  gap: 0.6rem;
}
h2 {
  margin: 0;
  font-size: 1.05rem;
}
.hint {
  margin: 0;
  font-size: 0.85rem;
  color: var(--text-dim);
}
.error {
  margin: 0;
  color: var(--danger-text);
  font-size: 0.85rem;
}
select {
  max-width: 16rem;
}
</style>

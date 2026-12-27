<script setup lang="ts">
// A contact the assistant read out of a sentence. Nothing is stored until Save,
// which is the same request the Contacts page makes.
import { computed, onMounted, ref } from 'vue'
import { api } from '../api/client'
import type { Contact, ContactBook } from '../api/types'
import { t } from '../i18n'

export interface Offer { name: string; organization?: string; title?: string; phones: string[]; emails: string[]; book: ContactBook }

const props = defineProps<{ offer: Offer }>()
const emit = defineEmits<{ cancel: []; saved: [] }>()

const name = ref(props.offer.name)
const book = ref<ContactBook>(props.offer.book)
const state = ref<'new' | 'saving' | 'saved' | 'failed'>('new')
const existing = ref<Contact[]>([])

onMounted(async () => {
  try {
    existing.value = (await api.get<{ contacts: Contact[] }>('/portal/contacts')).contacts
  } catch {
    // Only the "you already have one" warning is lost.
  }
})

const digits = (s: string) => s.replace(/\D/g, '')
const twin = computed(() =>
  existing.value.find(
    (c) =>
      (name.value && c.name.toLowerCase() === name.value.trim().toLowerCase()) ||
      c.phones.some((p) => props.offer.phones.some((n) => digits(n) === digits(p.value))),
  ),
)

async function save() {
  state.value = 'saving'
  try {
    await api.post('/portal/contacts', {
      book: book.value,
      name: name.value.trim(),
      organization: props.offer.organization ?? '',
      title: props.offer.title ?? '',
      phones: props.offer.phones.map((value) => ({ label: 'mobile', value })),
      emails: props.offer.emails.map((value) => ({ label: 'work', value })),
      notes: '',
    })
    state.value = 'saved'
    emit('saved')
  } catch {
    state.value = 'failed'
  }
}
</script>

<template>
  <div class="contact">
    <template v-if="state === 'saved'">
      <p><strong><bdi>{{ name }}</bdi></strong></p>
      <p role="status">{{ t('contactCard.saved', { book: t(`contactCard.${book}`) }) }}</p>
    </template>
    <form v-else @submit.prevent="save">
      <p class="note">{{ t('contactCard.new') }}</p>
      <input v-if="!offer.name" v-model="name" type="text" dir="auto" maxlength="200" :aria-label="t('contactCard.name')" :placeholder="t('contactCard.name')" />
      <p v-else><strong><bdi>{{ name }}</bdi></strong></p>
      <p v-if="offer.title || offer.organization" dir="auto">{{ [offer.title, offer.organization].filter(Boolean).join(' · ') }}</p>
      <p v-for="p in offer.phones" :key="p"><bdi dir="ltr">{{ p }}</bdi></p>
      <p v-for="e in offer.emails" :key="e"><bdi dir="ltr">{{ e }}</bdi></p>
      <p v-if="twin" class="note">{{ t('contactCard.exists', { name: twin.name }) }}</p>
      <label class="where">
        {{ t('contactCard.where') }}
        <select v-model="book">
          <option value="personal">{{ t('contactCard.personal') }}</option>
          <option value="company">{{ t('contactCard.company') }}</option>
        </select>
      </label>
      <p class="actions">
        <button type="submit" :disabled="!name.trim() || state === 'saving'">{{ t('contactCard.save') }}</button>
        <button type="button" class="secondary" @click="emit('cancel')">{{ t('contactCard.cancel') }}</button>
      </p>
      <p v-if="state === 'failed'" role="alert" class="error-message">{{ t('contactCard.failed') }}</p>
    </form>
  </div>
</template>

<style scoped>
.contact {
  min-width: 16rem;
}
.contact p {
  margin: 0;
}
.contact form {
  display: flex;
  flex-direction: column;
  gap: 0.35rem;
}
.note {
  color: var(--text-dim);
  font-size: 0.9rem;
}
.where {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  font-size: 0.9rem;
}
.where select {
  width: auto;
}
.contact .actions {
  display: flex;
  gap: 0.5rem;
  margin-top: 0.25rem;
}
</style>

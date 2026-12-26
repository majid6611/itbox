<script setup lang="ts">
// A tick box per company group: a person can be in several.
const props = defineProps<{
  groups: string[]
  modelValue: string[]
  disabled?: boolean
  // For an existing person: the last tick can't be removed.
  keepOne?: boolean
}>()
const emit = defineEmits<{ 'update:modelValue': [string[]] }>()

function toggle(name: string, on: boolean) {
  emit('update:modelValue', on ? [...props.modelValue, name] : props.modelValue.filter((g) => g !== name))
}
</script>

<template>
  <div class="group-picker">
    <label v-for="g in groups" :key="g">
      <input
        type="checkbox"
        :checked="modelValue.includes(g)"
        :disabled="disabled || (keepOne && modelValue.length === 1 && modelValue[0] === g)"
        @change="toggle(g, ($event.target as HTMLInputElement).checked)"
      />
      <bdi>{{ g }}</bdi>
    </label>
  </div>
</template>

<style scoped>
.group-picker {
  display: flex;
  flex-wrap: wrap;
  gap: 0.35rem 1rem;
}
.group-picker label {
  display: flex;
  flex-direction: row;
  align-items: center;
  gap: 0.35rem;
  margin: 0;
  font-weight: 400;
}
.group-picker input {
  width: auto;
  min-height: 0;
  margin: 0;
}
</style>

<script setup lang="ts">
import { t } from '../i18n'
import { onMounted, reactive, ref } from 'vue'
import { useComputeMeshStore } from '../stores/computeMesh'

const mesh = useComputeMeshStore()
const busy = reactive<Record<number, boolean>>({})
const showAddForm = ref(false)
const form = reactive({ name: '', host: '', amtUsername: 'admin', amtPassword: '' })
const addError = ref('')
const adding = ref(false)

onMounted(() => {
  mesh.fetchAll()
})

async function addDevice() {
  adding.value = true
  addError.value = ''
  try {
    await mesh.addDevice(form.name, form.host, form.amtUsername, form.amtPassword)
    form.name = ''
    form.host = ''
    form.amtPassword = ''
    showAddForm.value = false
  } catch {
    addError.value = t('mesh.addFailed')
  } finally {
    adding.value = false
  }
}

async function removeDevice(id: number, name: string) {
  if (!confirm(t('mesh.removeConfirm', { name }))) return
  busy[id] = true
  try {
    await mesh.removeDevice(id)
  } finally {
    busy[id] = false
  }
}

async function power(id: number, action: 'on' | 'off' | 'cycle') {
  if (action === 'off' && !confirm(t('mesh.offConfirm'))) return
  if (action === 'cycle' && !confirm(t('mesh.restartConfirm'))) return
  busy[id] = true
  try {
    await mesh.power(id, action)
  } finally {
    busy[id] = false
  }
}
</script>

<template>
  <div>
    <h1>{{ t('mesh.title') }}</h1>
    <p class="subtitle">{{ t('mesh.lead') }}</p>

    <div v-if="!mesh.loading && !mesh.available" class="notice">
      {{ t('mesh.needModule') }} <router-link to="/modules">{{ t('mesh.store') }}</router-link>.
    </div>

    <template v-else>
      <p class="hint">{{ t('mesh.hint') }}</p>

      <button class="new-device-btn" @click="showAddForm = !showAddForm">{{ t('mesh.register') }}</button>
      <form v-if="showAddForm" class="add-form card" @submit.prevent="addDevice">
        <label>
          {{ t('common.name') }}
          <input v-model="form.name" type="text" :placeholder="t('mesh.namePlaceholder')" required />
        </label>
        <label>
          {{ t('mesh.address') }}
          <input v-model="form.host" type="text" dir="ltr" placeholder="192.168.1.50" required />
        </label>
        <label>
          {{ t('mesh.amtUser') }}
          <input v-model="form.amtUsername" type="text" required />
        </label>
        <label>
          {{ t('mesh.amtPassword') }}
          <input v-model="form.amtPassword" type="password" required />
        </label>
        <div class="add-form-actions">
          <button type="submit" :disabled="adding">{{ adding ? t('mesh.registering') : t('mesh.registerButton') }}</button>
          <button type="button" class="secondary" @click="showAddForm = false">{{ t('common.cancel') }}</button>
        </div>
        <p v-if="addError" class="error-message">{{ addError }}</p>
      </form>

      <table v-if="mesh.devices.length" class="devices-table">
        <thead>
          <tr>
            <th>{{ t('common.name') }}</th>
            <th></th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="d in mesh.devices" :key="d.id">
            <td><bdi>{{ d.name }}</bdi></td>
            <td class="row-actions">
              <button class="secondary" :disabled="busy[d.id]" @click="power(d.id, 'on')">{{ t('mesh.on') }}</button>
              <button class="secondary" :disabled="busy[d.id]" @click="power(d.id, 'off')">{{ t('mesh.off') }}</button>
              <button class="secondary" :disabled="busy[d.id]" @click="power(d.id, 'cycle')">{{ t('mesh.restart') }}</button>
              <button class="secondary" :disabled="busy[d.id]" @click="removeDevice(d.id, d.name)">{{ t('common.remove') }}</button>
            </td>
          </tr>
        </tbody>
      </table>
      <p v-else class="hint">{{ t('mesh.none') }}</p>
    </template>
  </div>
</template>

<style scoped>
h1 {
  margin-bottom: 0.35rem;
}
.subtitle {
  color: var(--text-dim);
  font-size: 0.92rem;
  margin: 0 0 1.75rem;
}
.hint {
  font-size: 0.9rem;
  color: var(--text-dim);
  max-width: 42rem;
  margin-bottom: 1.5rem;
  line-height: 1.55;
}
.notice {
  border: 1px solid var(--border);
  background: var(--surface);
  border-radius: 10px;
  padding: 1rem;
  max-width: 32rem;
  color: var(--text-dim);
  font-size: 0.9rem;
}
.new-device-btn {
  margin-bottom: 0.75rem;
}
.add-form {
  display: flex;
  flex-wrap: wrap;
  gap: 0.85rem;
  align-items: flex-end;
  margin-bottom: 1.5rem;
  padding: 1.1rem;
}
.add-form label {
  display: flex;
  flex-direction: column;
  gap: 0.3rem;
  font-size: 0.85rem;
  font-weight: 500;
}
.add-form-actions {
  display: flex;
  gap: 0.5rem;
}
.error-message {
  width: 100%;
  color: var(--danger-text);
  font-size: 0.85rem;
  margin: 0;
}
.devices-table {
  border-collapse: collapse;
  width: 100%;
}
.devices-table th {
  text-align: start;
  padding: 0.6rem 0.7rem;
  font-family: var(--font-ui);
  font-size: 0.72rem;
  text-transform: uppercase;
  letter-spacing: 0.05em;
  color: var(--text-faint);
  border-bottom: 1px solid var(--border);
}
.devices-table td {
  text-align: start;
  padding: 0.6rem 0.7rem;
  border-bottom: 1px solid var(--border);
}
.row-actions {
  display: flex;
  gap: 0.4rem;
  flex-wrap: wrap;
}
</style>

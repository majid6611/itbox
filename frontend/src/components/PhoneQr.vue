<script setup lang="ts">
// A QR code that sets up Sipnetic. It holds the password itself, so it is
// only drawn when asked for.
import QRCode from 'qrcode'
import { ref, watch } from 'vue'
import { t } from '../i18n'
import { sipneticQr } from '../sipneticQr'

const props = defineProps<{ server: string; number: string; password: string; name: string }>()
const image = ref('')

watch(
  () => [props.server, props.number, props.password],
  () => (image.value = ''),
)

async function toggle() {
  if (image.value) {
    image.value = ''
    return
  }
  const text = sipneticQr(props.server, props.number, props.password, props.name)
  image.value = await QRCode.toDataURL(text, { width: 220, margin: 2 })
}
</script>

<template>
  <div class="phone-qr">
    <template v-if="image">
      <img :src="image" :alt="t('phoneQr.alt')" width="220" height="220" />
      <p>{{ t('phoneQr.scan') }}</p>
    </template>
    <button type="button" class="secondary" @click="toggle">{{ image ? t('phoneQr.hide') : t('phoneQr.show') }}</button>
  </div>
</template>

<style scoped>
.phone-qr {
  margin-block: 1rem;
}
.phone-qr img {
  display: block;
  border-radius: 8px;
}
.phone-qr p {
  font-size: 0.85rem;
  margin: 0.5rem 0;
}
</style>

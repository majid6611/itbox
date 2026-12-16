<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { api, errorText } from '../api/client'

type Item = { description: string; qty: number; unit_cents: number }
type Invoice = {
  id: number
  number: string
  note: string
  items: Item[]
  subtotal_cents: number
  tax_cents: number
  total_cents: number
  currency: string
  status: 'open' | 'paid' | 'void'
  issued_at: string
  due_at: string
  paid_at: string | null
  overdue: boolean
  pay_online: boolean
}
type Billing = { available: boolean; invoices: Invoice[] }

const data = ref<Billing | null>(null)
const loadFailed = ref(false)
const paying = ref<number | null>(null)
const message = ref('')
const failed = ref(false)
const waiting = ref(false) // a payment page was opened: look again more often
let timer: ReturnType<typeof setInterval> | undefined

const money = (cents: number, cur: string) => `${cur.toUpperCase()} ${(cents / 100).toFixed(2)}`
const day = (iso: string) => iso.slice(0, 10)
const state = (i: Invoice) => (i.status === 'open' && i.overdue ? 'overdue' : i.status)

async function load() {
  try {
    data.value = await api.get<Billing>('/billing/invoices')
    loadFailed.value = false
    if (waiting.value && !data.value.invoices.some((i) => i.status === 'open')) waiting.value = false
  } catch {
    if (!data.value) loadFailed.value = true
  }
}

async function pay(i: Invoice) {
  if (paying.value !== null) return
  paying.value = i.id
  message.value = ''
  failed.value = false
  try {
    const { url } = await api.post<{ url: string }>(`/billing/invoices/${i.id}/pay`)
    window.open(url, '_blank', 'noopener')
    waiting.value = true
    message.value = 'The payment page opened in a new tab. When you have paid, this list updates by itself.'
  } catch (e) {
    failed.value = true
    message.value = errorText(e, 'Could not open the payment page. Try again in a moment.')
  } finally {
    paying.value = null
  }
}

onMounted(() => {
  void load()
  timer = setInterval(() => void load(), 15000)
  window.addEventListener('focus', load)
})
onUnmounted(() => {
  clearInterval(timer)
  window.removeEventListener('focus', load)
})
</script>

<template>
  <section class="card" aria-labelledby="billing-title">
    <h2 id="billing-title">Billing</h2>
    <p v-if="loadFailed && !data" class="hint">Could not load your invoices. They will appear here when the connection is back.</p>
    <p v-else-if="data && !data.available" class="hint">Invoices need a licence key. Enter it in About first.</p>
    <p v-else-if="data && data.invoices.length === 0" class="hint">No invoices yet.</p>
    <div v-else-if="data" class="wrap">
      <table>
        <thead>
          <tr><th>Invoice</th><th>Issued</th><th>Due</th><th class="num">Total</th><th>Status</th><th></th></tr>
        </thead>
        <tbody>
          <tr v-for="i in data.invoices" :key="i.id">
            <td>
              {{ i.number }}
              <div v-if="i.note" class="hint">{{ i.note }}</div>
              <div class="hint">
                <span v-for="(it, n) in i.items" :key="n">{{ n ? '; ' : '' }}{{ it.qty }} × {{ it.description }}</span>
                <span v-if="i.tax_cents"> (tax {{ money(i.tax_cents, i.currency) }} included)</span>
              </div>
            </td>
            <td>{{ day(i.issued_at) }}</td>
            <td>{{ i.due_at }}</td>
            <td class="num">{{ money(i.total_cents, i.currency) }}</td>
            <td><span class="pill" :class="state(i)">{{ state(i) }}</span><div v-if="i.paid_at" class="hint">{{ day(i.paid_at) }}</div></td>
            <td>
              <button v-if="i.status === 'open' && i.pay_online" type="button" :disabled="paying !== null" @click="pay(i)">
                {{ paying === i.id ? 'Opening…' : 'Pay now' }}
              </button>
              <span v-else-if="i.status === 'open'" class="hint">To pay, contact support@yycit.net</span>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <p v-if="message" class="status" :class="{ failed }" :role="failed ? 'alert' : 'status'">{{ message }}</p>
  </section>
</template>

<style scoped>
.card {
  padding: clamp(1rem, 3vw, 1.5rem);
  border: 1px solid var(--border);
  border-radius: 14px;
  background: var(--surface);
  box-shadow: var(--shadow-card);
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
}
h2 {
  margin: 0;
  font-size: 1rem;
}
.hint {
  margin: 0;
  font-size: 0.8rem;
  color: var(--text-dim);
  line-height: 1.5;
}
.wrap {
  overflow-x: auto;
}
table {
  width: 100%;
  border-collapse: collapse;
  font-size: 0.85rem;
}
th,
td {
  text-align: left;
  padding: 0.5rem 0.5rem;
  border-bottom: 1px solid var(--border);
  vertical-align: top;
}
.num {
  text-align: right;
  white-space: nowrap;
}
.pill {
  display: inline-block;
  padding: 0.05rem 0.55rem;
  border-radius: 99px;
  font-size: 0.75rem;
  font-weight: 600;
  border: 1px solid currentColor;
}
.pill.paid {
  color: var(--success-text, #1a7f37);
}
.pill.overdue {
  color: var(--danger-text);
}
.pill.open,
.pill.void {
  color: var(--text-dim);
}
.status {
  margin: 0;
  font-size: 0.85rem;
}
.status.failed {
  color: var(--danger-text);
}
</style>

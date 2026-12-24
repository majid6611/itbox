<script setup lang="ts">
import { t, tn, formatDateTime } from '../i18n'
import { computed, onMounted, ref } from 'vue'
import { api } from '../api/client'
import { useUsersStore } from '../stores/users'
import { timeAgo } from '../utils/time'
import { useModulesStore } from '../stores/modules'
import Icon from '../components/Icon.vue'
import { moduleDescription, moduleName, statusLabel } from '../i18n/modules'

const modules = useModulesStore()
const users = useUsersStore()

// Most recent sign-in first; people who never signed in go last.
const people = computed(() =>
  [...users.users]
    .filter((u) => !u.disabled)
    .sort((a, b) => (b.last_login ?? '').localeCompare(a.last_login ?? '') || a.username.localeCompare(b.username)),
)
const signedInCount = computed(() => people.value.filter((u) => u.signed_in).length)

interface HealthCheck {
  name: string
  status: 'ok' | 'warn' | 'bad'
  detail: string
}
const checks = ref<HealthCheck[] | null>(null)
const problems = computed(() => (checks.value ?? []).filter((c) => c.status !== 'ok'))

// Last 7 days of disk / memory / load, one point per 5 minutes.
interface Sample { t: string; disk: number; mem: number; load: number }
const samples = ref<Sample[]>([])
const trends = computed(() => {
  const last = samples.value[samples.value.length - 1]
  if (samples.value.length < 2 || !last) return []
  return [
    { name: t('dashboard.disk'), key: 'disk' as const, now: `${last.disk.toFixed(0)}%`, max: 100 },
    { name: t('dashboard.memory'), key: 'mem' as const, now: `${last.mem.toFixed(0)}%`, max: 100 },
    { name: t('dashboard.load'), key: 'load' as const, now: last.load.toFixed(2), max: Math.max(1, ...samples.value.map((x) => x.load)) },
  ].map((tr) => ({ ...tr, points: sparkPoints(tr.key, tr.max) }))
})
function sparkPoints(key: 'disk' | 'mem' | 'load', max: number) {
  const n = samples.value.length
  return samples.value.map((x, i) => `${((i / (n - 1)) * 100).toFixed(1)},${(30 - (x[key] / max) * 28).toFixed(1)}`).join(' ')
}

const query = ref('')
const moduleFilter = ref('all')
const peopleUnavailable = ref(false)
const historyUnavailable = ref(false)
const refreshing = ref(false)
const healthUnavailable = ref(false)
const visibleModules = computed(() => modules.catalog.filter(m =>
  (moduleFilter.value === 'all' || (moduleFilter.value === 'installed' ? statusFor(m.id) !== 'not_installed' : needsAttention(m.id))) &&
  `${moduleName(m)} ${moduleDescription(m)}`.toLowerCase().includes(query.value.toLowerCase().trim()),
))
async function refresh() {
  if (refreshing.value) return
  refreshing.value = true
  const results = await Promise.allSettled([
    modules.fetchAll(), users.fetchAll(),
    api.get<{ checks: HealthCheck[] }>('/health/report'),
    api.get<{ samples: Sample[] }>('/health/history'),
  ])
  peopleUnavailable.value = results[1].status === 'rejected'
  historyUnavailable.value = results[3].status === 'rejected'
  const health = results[2]
  checks.value = health.status === 'fulfilled' ? health.value.checks ?? [] : null
  healthUnavailable.value = health.status === 'rejected'
  samples.value = results[3].status === 'fulfilled' ? results[3].value.samples ?? [] : []
  refreshing.value = false
}
onMounted(refresh)

function statusFor(id: string) {
  return modules.statuses[id]?.status ?? 'not_installed'
}

// Disabled services are intentionally stopped. A running service may
// still fail a live health check or have a failed update.
function needsAttention(id: string) {
  return statusFor(id) === 'error' || modules.updates[id]?.status === 'failed' || serviceFault(id)
}

function serviceFault(id: string) {
  const name = modules.catalog.find(m => m.id === id)?.name
  return statusFor(id) === 'running' && problems.value.some(p => p.name === name && p.status === 'bad')
}

function serviceLabel(id: string) {
  if (serviceFault(id)) return t('dashboard.healthFailed')
  if (modules.updates[id]?.status === 'failed') return t('dashboard.updateFailed')
  if (statusFor(id) === 'stopped') return t('dashboard.disabled')
  return statusLabel(statusFor(id))
}

function pillClass(status: string) {
  if (status === 'running') return 'pill-good'
  if (status === 'installing') return 'pill-warn'
  if (status === 'error') return 'pill-bad'
  return 'pill-neutral'
}

// Only modules an admin has actually installed are worth summarizing —
// the rest of the catalog is "not yet part of this deployment," not a
// problem to flag alongside real running/stopped services.
const installed = computed(() => modules.catalog.filter((m) => statusFor(m.id) !== 'not_installed'))
const runningCount = computed(() => installed.value.filter((m) => statusFor(m.id) === 'running' && !serviceFault(m.id)).length)
const attentionCount = computed(() => modules.catalog.filter((m) => needsAttention(m.id)).length)
</script>

<template>
  <div>
    <div class="page-heading">
      <div><span class="eyebrow">{{ t('dashboard.eyebrow') }}</span><h1>{{ t('nav.overview') }}</h1>
      <p class="subtitle">{{ t('dashboard.subtitle') }}</p></div>
      <button class="secondary refresh" :disabled="refreshing" @click="refresh">{{ refreshing ? t('dashboard.refreshing') : t('dashboard.refresh') }}</button>
    </div>
    <p v-if="healthUnavailable" class="notice" role="alert">{{ t('dashboard.healthUnavailable') }}</p>
    <p v-if="historyUnavailable" class="hint" role="status">{{ t('dashboard.historyUnavailable') }}</p>

    <div v-if="checks" class="card health" :class="{ 'health-bad': problems.some((p) => p.status === 'bad') }">
      <p v-if="checks.length > 0 && problems.length === 0" class="health-ok"><span class="pill pill-good">{{ t('dashboard.healthy') }}</span><strong>{{ t('dashboard.allPassed') }}</strong></p>
      <p v-else-if="checks.length === 0" class="hint">{{ t('dashboard.noChecks') }}</p>
      <template v-else>
        <p class="health-title">{{ t('dashboard.attention') }}</p>
        <p v-for="p in problems" :key="p.name" class="health-row">
          <span class="pill" :class="p.status === 'bad' ? 'pill-bad' : 'pill-warn'">{{ p.name }}</span>
          <bdi>{{ p.detail }}</bdi>
          <router-link v-if="p.name === 'Backup'" to="/backup">{{ t('dashboard.reviewBackups') }}</router-link>
          <router-link v-else-if="modules.catalog.some(m => m.name === p.name)" to="/modules">{{ t('dashboard.reviewService') }}</router-link>
        </p>
      </template>
      <div v-if="trends.length" class="trends" :aria-label="t('dashboard.last7')">
        <div v-for="tr in trends" :key="tr.name" class="trend">
          <span class="trend-name">{{ tr.name }} <strong>{{ tr.now }}</strong></span>
          <svg viewBox="0 0 100 32" preserveAspectRatio="none" role="img" :aria-label="`${tr.name}, ${t('dashboard.last7')}`"><polyline :points="tr.points" fill="none" stroke="currentColor" stroke-width="1.5" vector-effect="non-scaling-stroke" /></svg>
        </div>
        <span class="hint trend-note">{{ t('dashboard.last7') }}</span>
      </div>
    </div>

    <p v-if="modules.loading" role="status" class="hint">{{ t('dashboard.loadingServices') }}</p>
    <p v-else-if="modules.loadFailed" class="notice" role="alert">{{ t('dashboard.servicesFailed') }}</p>
    <template v-else>
      <div class="stats">
        <div class="stat card">
          <span class="stat-number">{{ installed.length }}</span>
          <span class="stat-label">{{ t('dashboard.installedServices') }}</span>
        </div>
        <div class="stat card">
          <span class="stat-number good">{{ runningCount }}</span>
          <span class="stat-label">{{ t('dashboard.running') }}</span>
        </div>
        <div class="stat card" :class="{ warn: attentionCount > 0 }">
          <span class="stat-number" :class="{ warn: attentionCount > 0 }">{{ attentionCount }}</span>
          <span class="stat-label">{{ t('dashboard.attention') }}</span>
        </div>
      </div>

      <section class="services-section">
      <div class="section-heading"><div><h2>{{ t('dashboard.services') }}</h2><p class="hint">{{ t('dashboard.servicesHint') }}</p></div><router-link to="/modules" class="section-link">{{ t('nav.moduleStore') }} <Icon name="arrow" :size="15" /></router-link></div>
      <div class="service-toolbar">
        <div class="filter-tabs" role="group" :aria-label="t('dashboard.filter')"><button v-for="filter in [{ id: 'all', label: t('dashboard.all') }, { id: 'installed', label: t('dashboard.installed') }, { id: 'attention', label: t('dashboard.attention') }]" :key="filter.id" :aria-pressed="moduleFilter === filter.id" @click="moduleFilter = filter.id">{{ filter.label }}</button></div>
        <label class="service-search"><Icon name="search" :size="16" /><input v-model="query" type="search" :aria-label="t('dashboard.search')" :placeholder="t('dashboard.search')" /></label>
      </div>
      <div class="card list" :aria-busy="refreshing">
        <router-link
          v-for="m in visibleModules"
          :key="m.id"
          :to="!needsAttention(m.id) && statusFor(m.id) === 'running' && m.internal_panel ? m.internal_panel : '/modules'"
          class="row"
        >
          <span class="service-icon"><Icon name="modules" :size="20" /></span><span class="service-copy"><span class="row-name">{{ moduleName(m) }}</span><span class="service-description">{{ moduleDescription(m) }}</span></span>
          <span class="pill" :class="pillClass(needsAttention(m.id) ? 'error' : statusFor(m.id))">{{ serviceLabel(m.id) }}</span>
        </router-link>
      </div>
      <p v-if="!visibleModules.length" class="empty-state">{{ t(query.trim() ? 'dashboard.noMatch' : moduleFilter === 'attention' ? 'dashboard.noneAttention' : moduleFilter === 'installed' ? 'dashboard.noneInstalled' : 'dashboard.noneCatalog') }} <router-link v-if="!modules.catalog.length" to="/modules">{{ t('dashboard.browse') }}</router-link></p>
      </section>
      <router-link to="/modules" class="manage-link"><Icon name="modules" :size="15" /> {{ t('dashboard.manage') }}</router-link>
    </template>
    <p v-if="peopleUnavailable" role="alert" class="notice">{{ t('dashboard.peopleFailed') }}</p>
    <div v-else-if="!users.loading && users.available && people.length" class="card people">
      <div class="people-head">
        <h2>{{ t('dashboard.people') }}</h2>
        <span class="hint">{{ tn('dashboard.signedInCount', signedInCount) }} · <router-link to="/users">{{ t('dashboard.manageUsers') }}</router-link></span>
      </div>
      <table class="people-table">
        <thead>
          <tr><th>{{ t('dashboard.person') }}</th><th>{{ t('dashboard.group') }}</th><th>{{ t('dashboard.lastSignIn') }}</th></tr>
        </thead>
        <tbody>
          <tr v-for="u in people" :key="u.username">
            <td>
              <strong>{{ u.name || u.username }}</strong> <span class="uname" dir="ltr">{{ u.username }}</span>
              <span v-if="u.signed_in" class="pill pill-good">{{ t('dashboard.signedIn') }}</span>
            </td>
            <td>{{ u.group || '—' }}</td>
            <td :title="u.last_login ? formatDateTime(u.last_login) + (u.last_login_ip ? ' ' + t('dashboard.fromIp', { ip: u.last_login_ip }) : '') : ''">
              {{ (u.last_login || !u.signed_in ? timeAgo(u.last_login) : t('dashboard.beforeTracking')) }}
            </td>
          </tr>
        </tbody>
      </table>
      <p class="hint small">
        {{ t('dashboard.signInNote') }}
      </p>
    </div>
  </div>
</template>

<style scoped>
.people {
  padding: 1rem 1.2rem;
  margin: 1.25rem 0;
  max-width: 44rem;
}
.people-head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 1rem;
}
.people-head h2 {
  margin: 0 0 0.5rem;
  font-size: 1rem;
}
.people-table {
  width: 100%;
  border-collapse: collapse;
  font-size: 0.9rem;
}
.people-table th {
  text-align: start;
  font-size: 0.72rem;
  text-transform: uppercase;
  letter-spacing: 0.05em;
  color: var(--text-faint);
  padding-block: 0.3rem; padding-inline: 0 0.5rem;
}
.people-table td {
  padding-block: 0.4rem; padding-inline: 0 0.5rem;
  border-top: 1px solid var(--border);
}
.uname {
  color: var(--text-faint);
  font-size: 0.82rem;
  margin: 0 0.4rem;
}
.hint.small {
  font-size: 0.78rem;
  margin: 0.6rem 0 0;
}
.health {
  padding: 0.9rem 1.1rem;
  margin-bottom: 1.25rem;
}
.health-title {
  font-weight: 600;
  margin: 0 0 0.5rem;
}
.health-row {
  margin: 0.3rem 0;
  font-size: 0.9rem;
  color: var(--text-dim);
}
.health-ok {
  margin: 0;
}
.trends {
  display: flex;
  gap: 1.25rem;
  align-items: flex-end;
  flex-wrap: wrap;
  margin-top: 0.9rem;
  padding-top: 0.8rem;
  border-top: 1px solid var(--border, rgba(128, 128, 128, 0.25));
  color: var(--text-dim);
}
.trend { flex: 1 1 8rem; min-width: 7rem; }
.trend-name { display: block; font-size: 0.78rem; margin-bottom: 0.2rem; }
.trend-name strong { color: var(--text, inherit); margin-inline-start: 0.3rem; }
.trend svg { width: 100%; height: 32px; display: block; }
.trend-note { font-size: 0.72rem; }
h1 {
  margin-bottom: 0.35rem;
}
.subtitle {
  color: var(--text-dim);
  font-size: 0.92rem;
  margin: 0 0 1.75rem;
}
.hint {
  color: var(--text-dim);
  font-size: 0.9rem;
}

.stats {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 10rem));
  gap: 0.85rem;
  margin-bottom: 1.75rem;
}
.stat {
  padding: 1rem 1.2rem;
  display: flex;
  flex-direction: column;
  gap: 0.15rem;
}
.stat.warn {
  border-color: var(--warning-text);
}
.stat-number {
  font-family: var(--font-ui);
  font-size: 1.9rem;
  font-weight: 800;
  line-height: 1.1;
}
.stat-number.good {
  color: var(--success-text);
}
.stat-number.warn {
  color: var(--warning-text);
}
.stat-label {
  font-size: 0.78rem;
  color: var(--text-dim);
  font-weight: 500;
}

.list {
  max-width: 34rem;
  padding: 0.4rem;
}
.row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 1rem;
  padding: 0.65rem 0.8rem;
  border-radius: 8px;
  color: var(--text);
}
.row:hover {
  background: var(--surface-hover);
}
.row-name {
  font-size: 0.9rem;
  font-weight: 500;
}
.manage-link {
  display: inline-flex;
  align-items: center;
  gap: 0.4rem;
  margin-top: 1rem;
  font-size: 0.88rem;
  font-weight: 600;
}
</style>

<style scoped>
.eyebrow { font-size: .65rem; font-weight: 700; letter-spacing: .14em; color: var(--accent); }
.page-heading { display: flex; justify-content: space-between; align-items: center; gap: 1rem; margin-bottom: 1.8rem; }
h1 { font-size: 2rem; letter-spacing: -.045em; margin-top: .35rem; }
.page-heading .subtitle { margin: .4rem 0 0; }
.refresh { white-space: nowrap; }
.notice { background: var(--danger-bg); color: var(--danger-text); padding: 1rem; border-radius: 10px; }
.health { background: var(--surface); padding: 1rem 1.25rem; }
.health-ok { display: flex; align-items: center; gap: .9rem; font-size: .85rem; flex-wrap: wrap; }
.health-ok .hint { margin-inline-start: auto; font-size: .8rem; }
.stats { grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 1rem; margin: 1.5rem 0 2.25rem; }
.stat { flex-direction: column-reverse; padding: 1.4rem 1.5rem; gap: .7rem; }
.stat-number { font-size: 2.2rem; letter-spacing: -.04em; }
.stat-label { font-size: .8rem; }
.section-heading { display: flex; justify-content: space-between; align-items: center; gap: 1rem; margin-bottom: 1.25rem; }
.section-heading h2 { font-size: 1.1rem; margin: 0; }
.section-heading .hint { margin: .25rem 0 0; font-size: .8rem; }
.section-link { display: inline-flex; gap: .5rem; align-items: center; font-size: .8rem; font-weight: 600; white-space: nowrap; }
.service-toolbar { display: flex; justify-content: space-between; gap: 1rem; margin-bottom: 1rem; flex-wrap: wrap; }
.filter-tabs { display: flex; background: var(--surface-hover); padding: .25rem; border-radius: 9px; gap: .15rem; }
.filter-tabs button { background: transparent; color: var(--text-dim); font-size: .75rem; padding: .45rem .75rem; }
.filter-tabs button[aria-pressed='true'] { background: var(--surface); color: var(--text); box-shadow: var(--shadow-card); }
.service-search { display: flex; align-items: center; gap: .5rem; background: var(--surface); border: 1px solid var(--border-strong); border-radius: 8px; padding: 0 .75rem; color: var(--text-dim); }
.service-search input { border: 0; background: transparent; width: 190px; font-size: .8rem; }
.list { max-width: none; padding: .35rem 1rem; }
.row { padding: 1rem .25rem; border-radius: 0; gap: .9rem; }
.row + .row { border-top: 1px solid var(--border); }
.service-icon { display: flex; padding: .7rem; border-radius: 10px; color: var(--accent); background: var(--accent-soft); }
.service-copy { flex: 1; min-width: 0; display: flex; flex-direction: column; gap: .2rem; }
.row-name { font-weight: 650; }
.service-description { font-size: .78rem; color: var(--text-dim); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.empty-state { text-align: center; color: var(--text-dim); padding: 2rem; font-size: .9rem; }
.people { max-width: none; margin-top: 2rem; overflow-x: auto; padding: 1.25rem; }
.people-head { margin-bottom: .75rem; }
.people-table td { padding-block: .85rem; padding-inline: 0 .5rem; }
@media (max-width: 700px) { .page-heading { align-items: flex-start; flex-direction: column; } .stats { gap: .5rem; } .stat { padding: 1rem .75rem; } .stat-number { font-size: 1.8rem; } .stat-label { font-size: .7rem; } .health-ok .hint { margin-inline-start: 0; } .section-heading { align-items: flex-start; } .section-heading .hint { max-width: 200px; } .service-search { width: 100%; } .service-search input { width: 100%; } .filter-tabs { width: 100%; } .filter-tabs button { flex: 1; padding: .45rem; } .people-head { flex-wrap: wrap; } }
.page-heading {
  min-height: 9.5rem;
  padding: clamp(1.2rem, 3.2vw, 2rem);
  border-radius: 16px;
  background:
    radial-gradient(ellipse at top right, var(--admin-nav-active-bg), transparent 66%),
    var(--admin-nav-bg);
  color: var(--admin-nav-text);
}
.page-heading h1 {
  font-size: clamp(1.9rem, 4vw, 2.8rem);
  line-height: 1.1;
}
.page-heading .eyebrow, .page-heading .subtitle { color: var(--admin-nav-text-dim); }
.refresh {
  background: var(--admin-nav-active-bg);
  color: var(--admin-nav-text);
  border-color: var(--admin-nav-text-dim);
}
.refresh:hover:not(:disabled) {
  background: var(--admin-nav-bg);
  color: var(--admin-nav-text);
}
.refresh:focus-visible { outline-color: var(--admin-nav-text); }
.health { border-inline-start: 3px solid var(--border-strong); }
.health:has(.health-ok) { border-inline-start-color: var(--success-text); }
.health:has(.health-row) { border-inline-start-color: var(--warning-text); }
.health.health-bad { border-inline-start-color: var(--danger-text); }
.trend {
  padding: .65rem .8rem;
  border-radius: 8px;
  background: var(--surface-hover);
}
.trend svg { color: var(--accent); }
.stat { border-top: 3px solid var(--border-strong); }
.stat:has(.good) { border-top-color: var(--success-text); }
.stat.warn { border-color: var(--border); border-top-color: var(--warning-text); }
.stat-number { font-variant-numeric: tabular-nums; }
.services-section {
  padding: clamp(.85rem, 2vw, 1.4rem);
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: 14px;
  box-shadow: var(--shadow-card);
}
.service-toolbar { gap: .65rem; }
.filter-tabs button:hover:not(:disabled) { background: var(--accent-soft); }
.filter-tabs button[aria-pressed='true'] { color: var(--accent); }
.service-search:focus-within { outline: 2px solid var(--accent); outline-offset: 2px; }
.service-search input:focus-visible { outline: none; }
.list.card { padding: 0; box-shadow: none; border: 0; border-radius: 0; }
.row { padding-inline: .55rem; }
.row:first-child { border-top: 1px solid var(--border); }
.row:focus-visible { position: relative; z-index: 1; }
.row-name { font-size: .94rem; }
.service-description { white-space: normal; overflow-wrap: anywhere; }
@media (max-width: 540px) {
  .trends { gap: .45rem; }
  .trend { flex-basis: 0; min-width: 0; padding: .45rem .5rem; }
  .trend-name strong { display: block; margin-inline-start: 0; }
  .trend-note { flex-basis: 100%; }
}
@media (max-width: 420px) {
  .health-ok, .row { gap: .55rem; }
  .service-icon { padding: .45rem; }
  .stat-label { overflow-wrap: anywhere; }
  .row .pill { padding-inline: .38rem; }
}
</style>

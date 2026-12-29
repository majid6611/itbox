<script setup lang="ts">
import { t, formatDateTime, language } from '../../i18n'
import { spansMultipleDays } from '../../utils/calendarDays'
import { computed, onMounted, reactive, ref } from 'vue'
import { useRoute } from 'vue-router'
import FullCalendar from '@fullcalendar/vue3'
import frLocale from '@fullcalendar/core/locales/fr'
import esLocale from '@fullcalendar/core/locales/es'
import faLocale from '@fullcalendar/core/locales/fa'
import dayGridPlugin from '@fullcalendar/daygrid'
import timeGridPlugin from '@fullcalendar/timegrid'
import interactionPlugin from '@fullcalendar/interaction'
import type {
  DateSelectArg,
  EventClickArg,
  EventDropArg,
  EventInput as FCEventInput,
  LocaleInput,
} from '@fullcalendar/core'
import type { EventResizeDoneArg } from '@fullcalendar/interaction'
import { useCalendarStore } from '../../stores/calendar'
import { usePortalModulesStore } from '../../stores/portalModules'
import { usePortalStore } from '../../stores/portal'
import type { CalendarEvent, CalendarKind } from '../../api/types'

const calendar = useCalendarStore()
const portalModules = usePortalModulesStore()
const portal = usePortalStore()

const showSubscribeInfo = ref(false)

// Search covers every date, so it asks the server rather than filtering what
// the grid happens to show.
const fullCalendar = ref<InstanceType<typeof FullCalendar>>()
const query = ref('')
const results = ref<CalendarEvent[] | null>(null)
const searchFailed = ref(false)
let searchTimer: ReturnType<typeof setTimeout> | undefined
function onSearchInput() {
  clearTimeout(searchTimer)
  searchFailed.value = false
  results.value = null
  const q = query.value.trim()
  if (!q) return
  searchTimer = setTimeout(async () => {
    try {
      const found = await calendar.search(q)
      if (q === query.value.trim()) results.value = found // a later keystroke wins
    } catch {
      searchFailed.value = true
    }
  }, 300)
}
// An all-day event is a calendar date: read it without a time zone.
function dayOf(e: CalendarEvent) {
  return e.all_day ? fromDateLocal(e.start.slice(0, 10)) : new Date(e.start)
}
function resultWhen(e: CalendarEvent) {
  return formatDateTime(dayOf(e), e.all_day ? { dateStyle: 'medium' } : { dateStyle: 'medium', timeStyle: 'short' })
}
function showResult(e: CalendarEvent) {
  fullCalendar.value?.getApi().changeView('dayGridMonth', dayOf(e))
  query.value = ''
  results.value = null
}

// Same path convention as the backend's own radicalefs.CompanyCalendarPath
// / PersonalCalendarPath — these are the exact URLs a phone or desktop
// calendar app subscribes to directly (bypassing this platform's own API
// entirely), using the employee's own portal username and password same
// as logging in here.
const companyCalDAVURL = computed(() => portalModules.calendarCalDAVBaseURL + '/company/calendar/')
const personalCalDAVURL = computed(() =>
  portal.username ? `${portalModules.calendarCalDAVBaseURL}/${portal.username}/personal/` : '',
)

const showForm = ref(false)
const saving = ref(false)
const error = ref('')
const editingUID = ref<string | null>(null)
const editingCalendar = ref<CalendarKind>('company')
// Who set up the event being looked at. Someone else's event can't be
// changed from here: on the company calendar only its creator can, and one
// you were invited to is a copy of theirs — you can only remove it.
const editingOrganizer = ref('')
const isInvitation = computed(
  () => !!editingUID.value && editingCalendar.value === 'personal' && !!editingOrganizer.value && editingOrganizer.value !== portal.username,
)
const isOthersCompanyEvent = computed(
  () => !!editingUID.value && editingCalendar.value === 'company' && !!editingOrganizer.value && editingOrganizer.value !== portal.username,
)
// One date changed on its own in another app: saving the form would write it
// over every date of the series.
const isChangedDate = ref(false)
const readOnly = computed(() => isInvitation.value || isOthersCompanyEvent.value || isChangedDate.value)
const form = reactive({
  calendar: 'company' as CalendarKind,
  title: '',
  description: '',
  start: '',
  end: '',
  allDay: false,
  attendees: [] as string[],
  declined: [] as string[],
  videoCallURL: '',
  repeat: '' as '' | 'daily' | 'weekly' | 'monthly' | 'custom',
})

// Same unguessable-room-id approach as Chat's own "Start call" — a fresh
// random room per event, not tied to anything guessable about the event
// itself.
function randomRoomId() {
  const bytes = new Uint8Array(8)
  crypto.getRandomValues(bytes)
  return Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('')
}
function addVideoCall() {
  if (!portalModules.videoCallBaseURL) return
  form.videoCallURL = `${portalModules.videoCallBaseURL}/${randomRoomId()}`
}

// Personal events are always teal (it's always "you"). A company event
// shows in whoever created it's own color instead — set per employee on
// the admin's Calendar Settings page — falling back to amber for one
// with no known creator (a native CalDAV client created it, or it
// predates this platform tracking that at all).
const PERSONAL_COLOR = '#0f766e'
const FALLBACK_COMPANY_COLOR = '#b8860b'

function colorFor(kind: CalendarKind, createdBy?: string) {
  if (kind === 'personal') return PERSONAL_COLOR
  if (createdBy && calendar.settings?.member_colors[createdBy]) {
    return calendar.settings.member_colors[createdBy]
  }
  return FALLBACK_COMPANY_COLOR
}

const fcEvents = computed<FCEventInput[]>(() =>
  calendar.events.map((e) => ({
    // A repeating event is one stored event listed once per date; each date needs its own id.
    id: e.repeat || e.changed_date ? `${e.calendar}:${e.uid}:${e.start}` : `${e.calendar}:${e.uid}`,
    title: e.title,
    // An all-day event is a calendar date. The server sends it as
    // midnight UTC ("2026-12-04T00:00:00Z"); handed over like that,
    // FullCalendar converts it to the browser's timezone and anyone west
    // of UTC sees it on the day before. Date-only strings have no zone.
    start: e.all_day ? e.start.slice(0, 10) : e.start,
    end: e.all_day ? e.end.slice(0, 10) : e.end,
    allDay: e.all_day,
    backgroundColor: colorFor(e.calendar, e.created_by),
    borderColor: colorFor(e.calendar, e.created_by),
    // Not draggable or resizable when it isn't yours to change.
    // (A repeating event is changed through its form, as a whole — dragging one date would move the lot.)
    editable: !e.repeat && !e.changed_date && (!e.created_by || e.created_by === portal.username),
    extendedProps: {
      createdBy: e.created_by ?? '',
      calendar: e.calendar,
      uid: e.uid,
      repeat: e.repeat ?? '',
      changedDate: !!e.changed_date,
      seriesStart: e.series_start ?? '',
      seriesEnd: e.series_end ?? '',
      description: e.description,
      attendees: e.attendees ?? [],
      declined: e.declined ?? [],
      videoCallURL: e.video_call_url ?? '',
    },
  })),
)

function pad(n: number) {
  return String(n).padStart(2, '0')
}
// Local wall-clock formatting, not toISOString's UTC — a picker showing
// UTC time to someone in another timezone would silently save the wrong
// hour from their point of view.
function toDateLocal(d: Date) {
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`
}
function toDateTimeLocal(d: Date) {
  return `${toDateLocal(d)}T${pad(d.getHours())}:${pad(d.getMinutes())}`
}
// The inverse of toDateLocal — new Date("YYYY-MM-DD") parses as UTC
// midnight per spec, which would shift an all-day event to the wrong
// date for anyone west of UTC, so this builds the local-midnight Date
// directly from the parts instead of trusting the string constructor.
function fromDateLocal(s: string) {
  const [y, m, d] = s.split('-').map(Number)
  return new Date(y, m - 1, d)
}
function addDays(d: Date, n: number) {
  const copy = new Date(d)
  copy.setDate(copy.getDate() + n)
  return copy
}

function resetForm(kind: CalendarKind, start: Date, end: Date, allDay: boolean) {
  isChangedDate.value = false
  editingOrganizer.value = ''
  form.calendar = kind
  form.title = ''
  form.description = ''
  form.allDay = allDay
  form.repeat = ''
  form.start = allDay ? toDateLocal(start) : toDateTimeLocal(start)
  form.end = allDay ? toDateLocal(end) : toDateTimeLocal(end)
  form.attendees = []
  form.declined = []
  form.videoCallURL = ''
}

// Toggling "All day" needs the existing picked moment reformatted to the
// other input's shape, not reset to nothing.
function onAllDayToggle() {
  const start = form.allDay ? fromDateLocal(form.start.slice(0, 10)) : new Date(form.start)
  const end = form.allDay ? fromDateLocal(form.end.slice(0, 10)) : new Date(form.end)
  form.start = form.allDay ? toDateLocal(start) : toDateTimeLocal(start)
  form.end = form.allDay ? toDateLocal(end) : toDateTimeLocal(end)
}

function openCreateForm(start: Date, end: Date, allDay: boolean) {
  editingUID.value = null
  error.value = ''
  resetForm('company', start, end, allDay)
  showForm.value = true
}

function handleSelect(arg: DateSelectArg) {
  // Clicking a single day in month view is reported as an all-day
  // selection no matter what — that's just how day-grid clicks work, not
  // a signal the event itself should be all-day. Defaulting to a timed
  // 9-10am event there (with "All day" still available to check) is what
  // most clicks actually mean; only a genuine multi-day drag defaults to
  // all-day. Week/day view selections already carry a real time range,
  // so those pass through untouched.
  if (arg.allDay && !spansMultipleDays(arg.start, arg.end)) {
    const start = new Date(arg.start)
    start.setHours(9, 0, 0, 0)
    const end = new Date(arg.start)
    end.setHours(10, 0, 0, 0)
    openCreateForm(start, end, false)
  } else {
    // FullCalendar's own all-day selections use an exclusive end (the day
    // after the last one picked) — the form shows/sends the last picked
    // day itself, so that has to come off here before it reaches it.
    const formEnd = arg.allDay ? addDays(arg.end, -1) : arg.end
    openCreateForm(arg.start, formEnd, arg.allDay)
  }
}

function handleEventClick(arg: EventClickArg) {
  const kind = arg.event.extendedProps.calendar as CalendarKind
  const uid = arg.event.extendedProps.uid as string
  editingUID.value = uid
  editingCalendar.value = kind
  editingOrganizer.value = (arg.event.extendedProps.createdBy as string) ?? ''
  error.value = ''
  let start = arg.event.start ?? new Date()
  // Same exclusive-end correction as handleSelect — a stored all-day
  // event's end date is one day past the last real day of the event.
  let rawEnd = arg.event.end ?? start
  // A repeating event is edited as a whole, so the form shows the series'
  // own first start and end, not the date that was clicked.
  const repeat = (arg.event.extendedProps.repeat as string) ?? ''
  const seriesStart = (arg.event.extendedProps.seriesStart as string) ?? ''
  const seriesEnd = (arg.event.extendedProps.seriesEnd as string) ?? ''
  if (repeat && seriesStart && seriesEnd) {
    start = arg.event.allDay ? fromDateLocal(seriesStart.slice(0, 10)) : new Date(seriesStart)
    rawEnd = arg.event.allDay ? fromDateLocal(seriesEnd.slice(0, 10)) : new Date(seriesEnd)
  }
  const end = arg.event.allDay ? addDays(rawEnd, -1) : rawEnd
  resetForm(kind, start, end, arg.event.allDay)
  form.repeat = repeat as typeof form.repeat
  isChangedDate.value = !!arg.event.extendedProps.changedDate
  form.title = arg.event.title
  form.description = (arg.event.extendedProps.description as string) ?? ''
  form.attendees = [...((arg.event.extendedProps.attendees as string[]) ?? [])]
  form.declined = [...((arg.event.extendedProps.declined as string[]) ?? [])]
  form.videoCallURL = (arg.event.extendedProps.videoCallURL as string) ?? ''
  showForm.value = true
}

// An all-day event is a calendar date, not a moment in time — sending it
// through Date/toISOString() would convert local midnight to UTC and
// silently roll it onto the wrong day for anyone not exactly at UTC
// (confirmed live: any positive-offset timezone shifts it back a day).
// Building the "Z" string directly from the typed digits, with no real
// timezone conversion involved, keeps the calendar date exactly what was
// picked no matter where the browser is.
function toISO(value: string, allDay: boolean) {
  if (allDay) return `${value}T00:00:00.000Z`
  return new Date(value).toISOString()
}

// The form's End field is the last day the event actually covers (a
// single-day event has the same date in both fields) — but CalDAV/
// FullCalendar both expect an all-day DTEND one day past that (confirmed
// live: sending them equal stores a zero-duration event Radicale's own
// day-view query then never matches, even though month/week view still
// drew a bar for it). This is the one place that exclusive day gets
// added back in before the value leaves the browser.
function toEndISO(value: string, allDay: boolean) {
  if (!allDay) return new Date(value).toISOString()
  return `${toDateLocal(addDays(fromDateLocal(value), 1))}T00:00:00.000Z`
}

async function submitForm() {
  if (!form.title.trim()) {
    error.value = t('calendar.titleRequired')
    return
  }
  saving.value = true
  error.value = ''
  try {
    const input = {
      calendar: form.calendar,
      title: form.title.trim(),
      description: form.description.trim(),
      start: toISO(form.start, form.allDay),
      end: toEndISO(form.end, form.allDay),
      all_day: form.allDay,
      attendees: form.attendees,
      video_call_url: form.videoCallURL,
      repeat: form.repeat,
      time_zone: Intl.DateTimeFormat().resolvedOptions().timeZone,
    }
    if (editingUID.value) {
      await calendar.updateEvent(editingCalendar.value, editingUID.value, input)
    } else {
      await calendar.createEvent(input)
    }
    showForm.value = false
    await refetchCurrentRange()
  } catch {
    error.value = t('calendar.saveFailed')
  } finally {
    saving.value = false
  }
}

// Drag-to-move and drag-to-resize both land here: confirm the change
// against the same event's title, apply it if accepted, or hand the
// event back to its pre-drag position/size (arg.revert()) if declined or
// if the save fails — FullCalendar already moved/resized it optimistically
// by the time either handler runs, so silence on the decline path would
// otherwise leave a change on screen nothing agreed to.
async function applyDragChange(arg: EventDropArg | EventResizeDoneArg, confirmMessage: string) {
  if (!confirm(confirmMessage)) {
    arg.revert()
    return
  }
  const kind = arg.event.extendedProps.calendar as CalendarKind
  const uid = arg.event.extendedProps.uid as string
  const start = arg.event.start ?? new Date()
  // Dropping an all-day event onto a time slot gives it a start but no end
  // (the calendar only draws it as one hour long); saving start == end is
  // refused by the server, which put the event back as all-day. Give it
  // the one hour it's shown with.
  const end = arg.event.end ?? (arg.event.allDay ? start : new Date(start.getTime() + 60 * 60 * 1000))
  // Same floating-date handling as toISO: dragging an all-day event to a
  // new day still just picks a calendar date, not a real moment, so this
  // has to avoid toISOString()'s real timezone conversion the same way.
  const toPayloadISO = (d: Date) => (arg.event.allDay ? `${toDateLocal(d)}T00:00:00.000Z` : d.toISOString())
  try {
    await calendar.updateEvent(kind, uid, {
      calendar: kind,
      title: arg.event.title,
      description: (arg.event.extendedProps.description as string) ?? '',
      start: toPayloadISO(start),
      end: toPayloadISO(end),
      all_day: arg.event.allDay,
      attendees: (arg.event.extendedProps.attendees as string[]) ?? [],
      video_call_url: (arg.event.extendedProps.videoCallURL as string) ?? '',
    })
    await refetchCurrentRange()
  } catch {
    arg.revert()
  }
}

function handleEventDrop(arg: EventDropArg) {
  applyDragChange(arg, t('calendar.confirmMove', { title: arg.event.title, when: arg.event.start ? formatDateTime(arg.event.start) : '' }))
}

function handleEventResize(arg: EventResizeDoneArg) {
  applyDragChange(arg, t('calendar.confirmResize', { title: arg.event.title }))
}

async function deleteEvent() {
  if (!editingUID.value) return
  const prompt = isInvitation.value
    ? t('calendar.confirmRemove', { title: form.title })
    : form.repeat
      ? t('calendar.confirmDeleteSeries', { title: form.title })
      : t('calendar.confirmDelete', { title: form.title })
  if (!confirm(prompt)) return
  saving.value = true
  try {
    await calendar.deleteEvent(editingCalendar.value, editingUID.value)
    showForm.value = false
    await refetchCurrentRange()
  } catch {
    error.value = t('calendar.deleteFailed')
  } finally {
    saving.value = false
  }
}

let currentRange: { start: string; end: string } | null = null
async function refetchCurrentRange() {
  if (currentRange) await calendar.fetchRange(currentRange.start, currentRange.end)
}

function handleDatesSet(arg: { startStr: string; endStr: string }) {
  currentRange = { start: arg.startStr, end: arg.endStr }
  calendar.fetchRange(arg.startStr, arg.endStr)
}

// Home links here with ?view=day to show today's events.
const openDay = useRoute().query.view === 'day'
const VIEW_NAME = { month: 'dayGridMonth', week: 'timeGridWeek', day: 'timeGridDay' } as const

// Persian keeps the Gregorian grid, so its titles are Gregorian too.
const FC_LOCALES: Record<string, LocaleInput> = { fr: frLocale, es: esLocale, fa: { ...faLocale, code: 'fa-u-ca-gregory' } }

const calendarOptions = computed(() => ({
  ...(FC_LOCALES[language()] ? { locale: FC_LOCALES[language()], direction: language() === 'fa' ? ('rtl' as const) : ('ltr' as const) } : {}),
  plugins: [dayGridPlugin, timeGridPlugin, interactionPlugin],
  // FullCalendar only reads initialView once, at mount — changing it
  // later on an already-mounted calendar has no effect, so the whole
  // <FullCalendar> element is kept out of the template (see the v-if
  // below) until settings have actually loaded, rather than mounting it
  // early with a guess and hoping this prop updates it later.
  initialView: openDay ? VIEW_NAME.day : VIEW_NAME[calendar.settings?.default_view ?? 'month'],
  headerToolbar: { left: 'prev,next today', center: 'title', right: 'dayGridMonth,timeGridWeek,timeGridDay' },
  // Fills the screen below the page title; a phone just gets the whole grid.
  height: window.innerWidth > 700 ? 'max(36rem, calc(100vh - 17rem))' : 'auto',
  selectable: true,
  editable: true,
  slotMinTime: (calendar.settings?.start_time ?? '07:00') + ':00',
  slotMaxTime: (calendar.settings?.end_time ?? '20:00') + ':00',
  slotDuration: `00:${String(calendar.settings?.slot_duration_minutes ?? 30).padStart(2, '0')}:00`,
  select: handleSelect,
  eventClick: handleEventClick,
  eventDrop: handleEventDrop,
  eventResize: handleEventResize,
  datesSet: handleDatesSet,
  events: fcEvents.value,
}))

onMounted(() => {
  calendar.fetchSettings()
  calendar.fetchDirectoryUsers()
})

function toggleAttendee(username: string) {
  const i = form.attendees.indexOf(username)
  if (i === -1) form.attendees.push(username)
  else form.attendees.splice(i, 1)
}
</script>

<template>
  <div>
    <h1>{{ t('nav.calendar') }}</h1>
    <p class="subtitle">{{ t('calendar.subtitle') }}</p>

    <div v-if="!calendar.available" class="notice">
      {{ t('calendar.unavailable') }}
    </div>

    <template v-else>
      <div class="legend">
        <span class="legend-item"><span class="dot" :style="{ background: PERSONAL_COLOR }"></span> {{ t('calendar.personal') }}</span>
        <span
          v-for="(color, username) in calendar.settings?.member_colors"
          :key="username"
          class="legend-item"
        >
          <span class="dot" :style="{ background: color }"></span> {{ username }}
        </span>
        <button
          v-if="portalModules.calendarCalDAVBaseURL"
          type="button"
          class="secondary subscribe-toggle"
          @click="showSubscribeInfo = !showSubscribeInfo"
        >
          📱 {{ t('calendar.subscribe') }}
        </button>
      </div>

      <div class="search">
        <input
          v-model="query"
          type="search"
          dir="auto"
          :placeholder="t('calendar.search')"
          :aria-label="t('calendar.search')"
          @input="onSearchInput"
          @keydown.esc="query = ''; onSearchInput()"
        />
        <p v-if="searchFailed" class="error-message">{{ t('calendar.searchFailed') }}</p>
        <p v-else-if="results && !results.length" class="hint">{{ t('calendar.noResults') }}</p>
        <ul v-else-if="results" class="card results">
          <li v-for="e in results" :key="`${e.calendar}:${e.uid}:${e.start}`">
            <button type="button" @click="showResult(e)">
              <span class="dot" :style="{ background: colorFor(e.calendar, e.created_by) }"></span>
              <span class="when">{{ resultWhen(e) }}</span>
              <span dir="auto">{{ e.title }}</span>
            </button>
          </li>
        </ul>
      </div>

      <div v-if="showSubscribeInfo" class="card subscribe-card">
        <i18n-t keypath="calendar.subscribeHint" tag="p" class="hint">
          <template #username><strong dir="ltr">{{ portal.username }}</strong></template>
        </i18n-t>
        <label class="subscribe-field">
          {{ t('calendar.companyCalendar') }}
          <input :value="companyCalDAVURL" dir="ltr" type="text" readonly @focus="($event.target as HTMLInputElement).select()" />
        </label>
        <label class="subscribe-field">
          {{ t('calendar.personalCalendar') }}
          <input :value="personalCalDAVURL" dir="ltr" type="text" readonly @focus="($event.target as HTMLInputElement).select()" />
        </label>
        <p class="hint">
          {{ t('contacts.httpsHint') }}
        </p>
      </div>

      <div class="card calendar-card">
        <FullCalendar v-if="calendar.settings" ref="fullCalendar" :options="calendarOptions" />
        <p v-else class="hint">{{ t('common.loading') }}</p>
      </div>

      <div v-if="showForm" class="modal-backdrop" @click.self="showForm = false">
        <form class="modal card" @submit.prevent="submitForm">
          <h2>{{ readOnly ? t('calendar.event') : editingUID ? t('calendar.editEvent') : t('calendar.newEvent') }}</h2>
          <p v-if="isChangedDate" class="hint">{{ t('calendar.changedDate') }}</p>
          <p v-else-if="isInvitation" class="hint">
            {{ t('calendar.invitedBy', { name: editingOrganizer }) }}
          </p>
          <p v-else-if="isOthersCompanyEvent" class="hint">{{ t('calendar.createdBy', { name: editingOrganizer }) }}</p>
          <fieldset class="form-fields" :disabled="readOnly">
          <label>
            {{ t('nav.calendar') }}
            <select v-model="form.calendar">
              <option value="company">{{ t('contacts.bookCompany') }}</option>
              <option value="personal">{{ t('contacts.bookPersonal') }}</option>
            </select>
          </label>
          <label>
            {{ t('calendar.title') }}
            <input v-model="form.title" dir="auto" type="text" required autofocus />
          </label>
          <label>
            {{ t('calendar.description') }}
            <textarea v-model="form.description" dir="auto" rows="2"></textarea>
          </label>
          <label class="checkbox">
            <input v-model="form.allDay" type="checkbox" @change="onAllDayToggle" /> {{ t('home.allDay') }}
          </label>
          <label>
            {{ t('calendar.start') }}
            <input v-model="form.start" :type="form.allDay ? 'date' : 'datetime-local'" required />
          </label>
          <label>
            {{ t('calendar.end') }}
            <input v-model="form.end" :type="form.allDay ? 'date' : 'datetime-local'" required />
          </label>
          <label>
            {{ t('calendar.repeat') }}
            <select v-model="form.repeat">
              <option value="">{{ t('calendar.noRepeat') }}</option>
              <option value="daily">{{ t('calendar.daily') }}</option>
              <option value="weekly">{{ t('calendar.weekly') }}</option>
              <option value="monthly">{{ t('calendar.monthly') }}</option>
              <option v-if="form.repeat === 'custom'" value="custom">{{ t('calendar.custom') }}</option>
            </select>
          </label>
          <p v-if="form.repeat && editingUID" class="hint">{{ t('calendar.seriesHint') }}</p>
          <div v-if="calendar.directoryUsers.length" class="attendees-field">
            <span class="attendees-label">{{ t('calendar.attendees') }}</span>
            <div class="attendees-list">
              <label v-for="u in calendar.directoryUsers" :key="u.username" class="attendee-option">
                <input
                  type="checkbox"
                  :checked="form.attendees.includes(u.username)"
                  @change="toggleAttendee(u.username)"
                />
                {{ u.name || u.username }}
                <span v-if="form.declined.includes(u.username) && form.attendees.includes(u.username)" class="declined-tag">{{ t('calendar.declined') }}</span>
              </label>
            </div>
          </div>
          <div v-if="portalModules.videoCallBaseURL" class="video-call-field">
            <span class="attendees-label">{{ t('calendar.videoCall') }}</span>
            <div v-if="form.videoCallURL" class="video-call-set">
              <a :href="form.videoCallURL" target="_blank" rel="noopener" dir="ltr">{{ form.videoCallURL }}</a>
              <button type="button" class="secondary" @click="form.videoCallURL = ''">{{ t('common.remove') }}</button>
            </div>
            <button v-else type="button" class="secondary" @click="addVideoCall">📹 {{ t('calendar.addVideoCall') }}</button>
          </div>
          </fieldset>
          <p v-if="error" class="error-message">{{ error }}</p>
          <div class="modal-actions">
            <button v-if="!readOnly" type="submit" :disabled="saving">{{ saving ? t('common.saving') : t('common.save') }}</button>
            <button type="button" class="secondary" @click="showForm = false">{{ readOnly ? t('common.close') : t('common.cancel') }}</button>
            <button v-if="editingUID && !isOthersCompanyEvent && !isChangedDate" type="button" class="danger" :disabled="saving" @click="deleteEvent">
              {{ isInvitation ? t('calendar.removeMine') : t('common.delete') }}
            </button>
          </div>
        </form>
      </div>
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
  margin: 0 0 1.25rem;
}
.hint {
  font-size: 0.85rem;
  color: var(--text-dim);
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
.legend {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.5rem 1.25rem;
  margin-bottom: 0.85rem;
  font-size: 0.85rem;
  color: var(--text-dim);
}
.legend-item {
  display: inline-flex;
  align-items: center;
  gap: 0.4rem;
}
.dot {
  width: 9px;
  height: 9px;
  border-radius: 50%;
  display: inline-block;
}
.subscribe-toggle + .subscribe-toggle {
  margin-inline-start: 0;
}
.subscribe-toggle {
  margin-inline-start: auto;
  white-space: normal;
  font-size: 0.82rem;
}
.subscribe-card {
  padding: 1rem 1.2rem;
  margin-bottom: 0.85rem;
  display: flex;
  flex-direction: column;
  gap: 0.6rem;
  max-width: 34rem;
}
.subscribe-field {
  display: flex;
  flex-direction: column;
  gap: 0.3rem;
  font-size: 0.85rem;
  font-weight: 500;
}
.subscribe-field input {
  font-family: var(--font-mono, monospace);
  font-size: 0.82rem;
}
.calendar-card {
  padding: 1.1rem;
}
.search {
  margin-bottom: 0.85rem;
  max-width: 34rem;
}
.search input {
  width: 100%;
}
.results {
  list-style: none;
  margin: 0.35rem 0 0;
  padding: 0.3rem;
  max-height: 18rem;
  overflow-y: auto;
}
.results button {
  display: flex;
  align-items: center;
  gap: 0.6rem;
  width: 100%;
  text-align: start;
  background: transparent;
  border: 0;
  color: inherit;
  padding: 0.4rem 0.5rem;
}
.results button:hover,
.results button:focus-visible {
  background: var(--border);
}
.results .when {
  color: var(--text-dim);
  font-size: 0.82rem;
  white-space: nowrap;
}
.modal-backdrop {
  position: fixed;
  inset: 0;
  background: rgba(0, 0, 0, 0.45);
  display: flex;
  align-items: center;
  justify-content: center;
  z-index: 50;
}
.modal {
  width: 100%;
  max-width: 26rem;
  padding: 1.25rem 1.4rem;
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
}
.modal h2 {
  font-size: 1.05rem;
  margin: 0 0 0.25rem;
}
.modal label {
  display: flex;
  flex-direction: column;
  gap: 0.3rem;
  font-size: 0.85rem;
  font-weight: 500;
}
.modal .checkbox {
  flex-direction: row;
  align-items: center;
  gap: 0.5rem;
}
.form-fields {
  border: 0;
  padding: 0;
  margin: 0;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
}
.attendees-field {
  display: flex;
  flex-direction: column;
  gap: 0.35rem;
}
.attendees-label {
  font-size: 0.85rem;
  font-weight: 500;
}
.attendees-list {
  display: flex;
  flex-direction: column;
  gap: 0.3rem;
  max-height: 8rem;
  overflow-y: auto;
  border: 1px solid var(--border);
  border-radius: 8px;
  padding: 0.5rem 0.65rem;
}
.attendees-list .attendee-option {
  display: flex;
  flex-direction: row;
  align-items: center;
  gap: 0.5rem;
  font-size: 0.85rem;
  font-weight: 400;
}
.declined-tag {
  font-size: 0.75rem;
  color: var(--danger-text);
  background: var(--danger-bg);
  border-radius: 999px;
  padding: 0 0.5rem;
}
.video-call-field {
  display: flex;
  flex-direction: column;
  gap: 0.35rem;
}
.video-call-set {
  display: flex;
  align-items: center;
  gap: 0.6rem;
  font-size: 0.85rem;
}
.video-call-set a {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.modal-actions {
  display: flex;
  gap: 0.5rem;
  margin-top: 0.4rem;
}
.error-message {
  color: var(--danger-text);
  font-size: 0.85rem;
  margin: 0;
}
button.danger {
  margin-inline-start: auto;
  color: var(--danger-text);
  border-color: var(--danger-text);
  background: transparent;
}
</style>

<style>
/* Not scoped: these style FullCalendar's own elements. */
/* On a phone the month title and the view buttons don't fit on one line. */
@media (max-width: 700px) {
  .fc .fc-header-toolbar { flex-wrap: wrap; gap: .5rem; }
  .fc .fc-toolbar-title { font-size: 1.2rem; }
}
</style>

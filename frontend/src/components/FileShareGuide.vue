<script setup lang="ts">
import { t } from '../i18n'
import { computed, ref } from 'vue'
import Rich from './Rich.vue'

const props = defineProps<{
  // Host name of the file server, e.g. "fileshare-webdav.example.com".
  hostname: string
  // The signed-in employee's username, when known (employee page).
  username?: string
}>()

// The address is built with the port this site was opened on, the same way
// the Module Store builds its links.
const port = computed(() => (window.location.port ? `:${window.location.port}` : ''))
const address = computed(() => `${window.location.protocol}//${props.hostname}${port.value}/`)
const davAddress = computed(() => `${window.location.protocol === 'https:' ? 'davs' : 'dav'}://${props.hostname}${port.value}/`)

const copied = ref('')
async function copy(text: string, what: string) {
  try {
    await navigator.clipboard.writeText(text)
    copied.value = what
    setTimeout(() => (copied.value = ''), 2000)
  } catch {
    // Clipboard blocked (plain http page, old browser): the text is
    // selectable on its own, so nothing to do.
  }
}

// Open on the tab that matches the computer being used.
function guessTab(): 'windows' | 'mac' | 'linux' | 'phone' {
  const ua = navigator.userAgent
  if (/iPhone|iPad|Android/i.test(ua)) return 'phone'
  if (/Windows/i.test(ua)) return 'windows'
  if (/Mac/i.test(ua)) return 'mac'
  return 'linux'
}
const tab = ref<'windows' | 'mac' | 'linux' | 'phone'>(guessTab())

// What to type depends on the program: Linux file browsers want dav://.
const shownAddress = computed(() => (tab.value === 'linux' ? davAddress.value : address.value))
const portNumber = computed(() => window.location.port || (window.location.protocol === 'https:' ? '443' : '80'))
const linuxType = computed(() => (window.location.protocol === 'https:' ? 'Secure WebDAV (HTTPS)' : 'WebDAV (HTTP)'))
</script>

<template>
  <div class="guide cols">
    <div>
    <div class="card address-card">
      <div class="row">
        <span class="label">{{ t('guide.address') }}</span>
        <code dir="ltr">{{ shownAddress }}</code>
        <button type="button" class="secondary small" @click="copy(shownAddress, 'address')">
          {{ copied === 'address' ? t('common.copied') : t('common.copy') }}
        </button>
      </div>
      <div class="row">
        <span class="label">{{ t('common.username') }}</span>
        <code v-if="username" dir="ltr">{{ username }}</code>
        <span v-else>{{ t('guide.yourUsername') }}</span>
      </div>
      <div class="row">
        <span class="label">{{ t('common.password') }}</span>
        <span>{{ t('guide.yourPassword') }}</span>
      </div>
    </div>

    <p class="hint"><Rich k="guide.intro" /></p>

    </div>
    <div>
    <div class="tabs">
      <button type="button" :class="{ active: tab === 'windows' }" @click="tab = 'windows'">Windows</button>
      <button type="button" :class="{ active: tab === 'mac' }" @click="tab = 'mac'">Mac</button>
      <button type="button" :class="{ active: tab === 'linux' }" @click="tab = 'linux'">Linux</button>
      <button type="button" :class="{ active: tab === 'phone' }" @click="tab = 'phone'">{{ t('guide.phoneTab') }}</button>
    </div>

    <div class="card steps" v-if="tab === 'windows'">
      <ol>
        <li><Rich k="guide.win1" /></li>
        <li>
          <Rich k="guide.win2" /> <code dir="ltr">{{ address }}</code>
          <button type="button" class="secondary small" @click="copy(address, 'win')">{{ copied === 'win' ? t('common.copied') : t('common.copy') }}</button>
        </li>
        <li><Rich k="guide.win3" /></li>
        <li>{{ t('guide.win4') }}</li>
      </ol>
      <p class="hint small"><Rich k="guide.winNote" /></p>
    </div>

    <div class="card steps" v-else-if="tab === 'mac'">
      <ol>
        <li><Rich k="guide.mac1" /> <kbd>⌘</kbd> <kbd>K</kbd></li>
        <li>
          {{ t('guide.paste') }} <code dir="ltr">{{ address }}</code>
          <button type="button" class="secondary small" @click="copy(address, 'mac')">{{ copied === 'mac' ? t('common.copied') : t('common.copy') }}</button>
          <Rich k="guide.mac2" />
        </li>
        <li><Rich k="guide.mac3" /></li>
        <li>{{ t('guide.mac4') }}</li>
      </ol>
      <p class="hint small">{{ t('guide.macNote') }}</p>
    </div>

    <div class="card steps" v-else-if="tab === 'linux'">
      <p class="how-title">{{ t('guide.mint') }}</p>
      <ol>
        <li><Rich k="guide.lin1" /></li>
        <li><Rich k="guide.lin2" /></li>
      </ol>
      <div class="fields">
        <span>{{ t('guide.type') }}</span><code dir="ltr">{{ linuxType }}</code>
        <span>{{ t('phone.server') }}</span><code dir="ltr">{{ hostname }}</code>
        <span>{{ t('guide.port') }}</span><code dir="ltr">{{ portNumber }}</code>
        <span>{{ t('files.folder') }}</span><code dir="ltr">/</code>
        <span>{{ t('common.username') }}</span><code>{{ username || t('guide.yourUsername') }}</code>
      </div>
      <ol start="3">
        <li><Rich k="guide.lin3" /></li>
      </ol>
      <p class="how-title">{{ t('guide.otherDesktops') }}</p>
      <ol>
        <li>
          <Rich k="guide.other1" /> <kbd>Ctrl</kbd> <kbd>L</kbd>: <code dir="ltr">{{ davAddress }}</code>
          <button type="button" class="secondary small" @click="copy(davAddress, 'linux')">{{ copied === 'linux' ? t('common.copied') : t('common.copy') }}</button>
          <Rich k="guide.other2" />
        </li>
        <li>{{ t('guide.enterCreds') }}</li>
      </ol>
    </div>

    <div class="card steps" v-else>
      <ol>
        <li><Rich k="guide.mob1" /></li>
        <li><Rich k="guide.mob2" /> <code dir="ltr">{{ address }}</code></li>
        <li>{{ t('guide.enterCreds') }}</li>
      </ol>
      <p class="hint small">{{ t('guide.mobNote') }}</p>
    </div>
    </div>
  </div>
</template>

<style scoped>
.guide {
}
.address-card {
  padding: 1rem 1.2rem;
  display: flex;
  flex-direction: column;
  gap: 0.55rem;
  margin-bottom: 1rem;
}
.row {
  display: flex;
  align-items: center;
  gap: 0.75rem;
  flex-wrap: wrap;
  font-size: 0.92rem;
}
.label {
  width: 9.5rem;
  font-size: 0.72rem;
  font-weight: 700;
  text-transform: uppercase;
  letter-spacing: 0.05em;
  color: var(--text-faint);
}
code {
  user-select: all;
  word-break: break-all;
}
.hint {
  font-size: 0.9rem;
  color: var(--text-dim);
  line-height: 1.55;
  margin: 0 0 1rem;
}
.hint.small {
  font-size: 0.82rem;
  margin: 0.75rem 0 0;
}
.tabs {
  display: flex;
  gap: 0.4rem;
  flex-wrap: wrap;
  margin-bottom: 0.75rem;
}
.tabs button {
  background: none;
  border: 1px solid var(--border);
  color: var(--text-dim);
  padding: 0.4rem 0.9rem;
  border-radius: 7px;
  cursor: pointer;
  font-weight: 500;
}
.tabs button.active {
  background: var(--accent-soft);
  color: var(--accent);
  border-color: var(--accent);
}
.steps {
  padding: 1rem 1.2rem;
}
.steps ol {
  margin: 0;
  padding-inline-start: 1.2rem;
  display: flex;
  flex-direction: column;
  gap: 0.6rem;
  font-size: 0.92rem;
  line-height: 1.5;
}
.how-title {
  margin: 0 0 0.5rem;
  font-weight: 700;
  font-size: 0.92rem;
}
.how-title:not(:first-child) {
  margin-top: 1rem;
}
.fields {
  display: grid;
  grid-template-columns: 8rem 1fr;
  gap: 0.35rem 0.75rem;
  margin-block: 0.5rem; margin-inline: 1.2rem 0;
  font-size: 0.9rem;
  align-items: center;
}
.fields span {
  color: var(--text-dim);
}
.small {
  font-size: 0.78rem;
  padding: 0.15rem 0.55rem;
  margin-inline-start: 0.4rem;
}
kbd {
  border: 1px solid var(--border-strong);
  border-radius: 4px;
  padding: 0 0.35rem;
  font-size: 0.8rem;
}
@media (max-width: 700px) {
  .label {
    width: 100%;
  }
}
</style>

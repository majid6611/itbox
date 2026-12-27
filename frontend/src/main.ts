import { createApp } from 'vue'
import { createPinia } from 'pinia'
import App from './App.vue'
import router from './router'
import { useThemeStore } from './stores/theme'
import '@fontsource-variable/manrope'
import '@fontsource-variable/outfit'
import '@fontsource-variable/public-sans'
import '@fontsource/ibm-plex-mono/400.css'
import '@fontsource/ibm-plex-mono/500.css'
import './theme.css'
import { lastDark, showDark } from './darkMode'
import { i18n, initLanguage } from './i18n'

const app = createApp(App)
app.use(createPinia())
app.use(router)
app.use(i18n)
// The language last used here loads before the first paint.
initLanguage().finally(() => app.mount('#app'))

showDark(lastDark())
useThemeStore().fetch()

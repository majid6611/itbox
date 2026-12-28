import Transcripts from '../views/Transcripts.vue'
import { ref } from 'vue'
import { setPersonalLanguage } from '../i18n'
import { createRouter, createWebHistory } from 'vue-router'
import { usePortalModulesStore } from '../stores/portalModules'
import { useAuthStore } from '../stores/auth'
import { usePortalStore } from '../stores/portal'
const Login = () => import('../views/Login.vue')
const Dashboard = () => import('../views/Dashboard.vue')
const ModuleStore = () => import('../views/ModuleStore.vue')
const Users = () => import('../views/Users.vue')
const Servers = () => import('../views/Servers.vue')
const Logs = () => import('../views/Logs.vue')
const Vpn = () => import('../views/Vpn.vue')
const Settings = () => import('../views/Settings.vue')
const About = () => import('../views/About.vue')
const Backup = () => import('../views/Backup.vue')
const WikiPermissions = () => import('../views/WikiPermissions.vue')
const ComputeMesh = () => import('../views/ComputeMesh.vue')
const CalendarSettings = () => import('../views/CalendarSettings.vue')
const Assets = () => import('../views/Assets.vue')
const EmailAdmin = () => import('../views/EmailAdmin.vue')
const Mail = () => import('../views/portal/Mail.vue')
const TasksAdmin = () => import('../views/TasksAdmin.vue')
const Devices = () => import('../views/Devices.vue')
const Voip = () => import('../views/Voip.vue')
const PortalLogin = () => import('../views/portal/PortalLogin.vue')
const Wiki = () => import('../views/portal/Wiki.vue')
const Chat = () => import('../views/portal/Chat.vue')
const Calendar = () => import('../views/portal/Calendar.vue')
const Contacts = () => import('../views/portal/Contacts.vue')
const Phone = () => import('../views/portal/Phone.vue')
const Files = () => import('../views/portal/Files.vue')
const Office = () => import('../views/portal/Office.vue')
const Home = () => import('../views/portal/Home.vue')
const Account = () => import('../views/portal/Account.vue')
const TaskBoards = () => import('../views/portal/TaskBoards.vue')
const TaskBoard = () => import('../views/portal/TaskBoard.vue')
const FileShare = () => import('../views/FileShare.vue')
const AiAssistant = () => import('../views/AiAssistant.vue')
const Assistant = () => import('../views/portal/Assistant.vue')

const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/login', name: 'login', component: Login },
    { path: '/', name: 'dashboard', component: Dashboard },
    { path: '/modules', name: 'modules', component: ModuleStore },
    { path: '/users', name: 'users', component: Users },
    { path: '/servers', name: 'servers', component: Servers },
    { path: '/logs', name: 'logs', component: Logs },
    { path: '/vpn', name: 'vpn', component: Vpn },
    { path: '/settings', name: 'settings', component: Settings },
    { path: '/about', name: 'about', component: About },
    { path: '/backup', name: 'backup', component: Backup },
    { path: '/ai', name: 'ai', component: AiAssistant },
    { path: '/wiki-permissions', name: 'wiki-permissions', component: WikiPermissions },
    { path: '/compute-mesh', name: 'compute-mesh', component: ComputeMesh },
    { path: '/calendar-settings', name: 'calendar-settings', component: CalendarSettings },
    { path: '/assets', name: 'assets', component: Assets },
    { path: '/email-admin', name: 'email-admin', component: EmailAdmin },
    { path: '/tasks-admin', name: 'tasks-admin', component: TasksAdmin },
    { path: '/devices', name: 'devices', component: Devices },
    { path: '/voip', name: 'voip', component: Voip },
    { path: '/transcripts/:id?', name: 'transcripts', component: Transcripts, props: (to) => ({ id: to.params.id || undefined, admin: true }) },
    { path: '/portal/transcripts/:id?', name: 'portal-transcripts', meta: { module: 'meeting-transcripts' }, component: Transcripts, props: (to) => ({ id: to.params.id || undefined }) },
    { path: '/portal/mail', name: 'portal-mail', meta: { module: 'email' }, component: Mail },
    { path: '/portal/tasks', name: 'portal-tasks', meta: { module: 'tasks' }, component: TaskBoards },
    { path: '/portal/tasks/:id(\\d+)', name: 'portal-task-board', meta: { module: 'tasks' }, component: TaskBoard },
    { path: '/portal/login', name: 'portal-login', component: PortalLogin },
    { path: '/portal', name: 'portal-home', component: Home },
    { path: '/portal/assistant', name: 'portal-assistant', meta: { module: 'ai-assistant' }, component: Assistant },
    { path: '/portal/wiki/:pathMatch(.*)*', name: 'portal-wiki', meta: { module: 'wiki' }, component: Wiki },
    { path: '/portal/chat', name: 'portal-chat', meta: { module: 'chat' }, component: Chat },
    { path: '/portal/calendar', name: 'portal-calendar', meta: { module: 'calendar-radicale' }, component: Calendar },
    { path: '/portal/contacts', name: 'portal-contacts', meta: { module: 'contacts-radicale' }, component: Contacts },
    { path: '/portal/phone', name: 'portal-phone', component: Phone },
    { path: '/portal/files', name: 'portal-files', meta: { module: 'fileshare-webdav' }, component: Files },
    { path: '/portal/office', name: 'portal-office', meta: { module: 'fileshare-webdav' }, component: Office },
    { path: '/portal/account', name: 'portal-account', component: Account },
    { path: '/file-share', name: 'file-share', component: FileShare },
  ],
})

// The employee portal has its own login and session, entirely separate
// from the admin's — so it gets its own guard, scoped to /portal/*, that
// never touches or is touched by the admin auth store.
export const sessionRetry = ref('')
router.beforeEach(async (to) => {
  sessionRetry.value = ''
  const session = to.path.startsWith('/portal') ? usePortalStore() : useAuthStore()
  if (!session.checked) {
    try {
      await session.fetchMe()
    } catch {
      sessionRetry.value = to.fullPath
      return false
    }
  }
  if (to.path.startsWith('/portal')) {
    const portal = usePortalStore()

    if (to.name !== 'portal-login' && !portal.username) {
      return { name: 'portal-login' }
    }
    if (to.name === 'portal-login' && portal.username) {
      return { name: 'portal-home' }
    }
    return true
  }

  const auth = useAuthStore()

  if (to.name !== 'login' && !auth.email) {
    return { name: 'login' }
  }
  if (to.name === 'login' && auth.email) {
    return { name: 'dashboard' }
  }
  return true
})

// Whose language applies depends on which side of the app is showing.
router.afterEach((to) => {
  const portal = to.path.startsWith('/portal')
  const signedIn = portal ? usePortalStore().username : useAuthStore().email
  // What a person may use can change while they are signed in.
  if (portal && signedIn) void usePortalModulesStore().fetchAll()
  void setPersonalLanguage(signedIn ? (portal ? usePortalStore().language : useAuthStore().language) : null)
})

export default router

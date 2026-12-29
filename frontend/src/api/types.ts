export interface ConfigField {
  key: string
  label: string
  type: string
  default: string
  hidden?: boolean
}

export interface ModuleLink {
  name: string
  hostname: string
}

export interface SoftDependency {
  id: string
  integration: string
}

export interface ModuleRoute {
  name?: string
  service: string
  port: number
}

export interface Manifest {
  id: string
  name: string
  description: string
  category: string
  version: string
  available: boolean
  config_schema: ConfigField[]
  soft_dependencies: SoftDependency[]
  routes?: ModuleRoute[]
  internal_panel?: string
  connect_note?: string
  address_kind?: string
  needs_tls?: boolean
  // May be installed on a second server.
  remote?: boolean
}

export type ModuleStatusValue = 'not_installed' | 'installing' | 'running' | 'stopped' | 'error'

export interface ModuleStatus {
  module_id: string
  status: ModuleStatusValue
  config: Record<string, string>
  installed_at?: string
  error_message?: string
  visibility: 'public' | 'private'
  private_port?: number
  // The second server it runs on; absent on the main one.
  server?: string
  server_offline?: boolean
}

export interface SecondServer {
  id: number
  name: string
  address: string
  status: 'waiting' | 'online' | 'offline'
  modules: string[]
  free_disk_gb: number
}

export interface JoinCommand {
  id: number
  command: string
  minutes: number
}

export type UpdateSeverity = 'security' | 'recommended' | 'optional'

export interface ModuleUpdate {
  module_id: string
  name: string
  current_version: string
  latest_version: string
  severity: UpdateSeverity
  changelog: string
  new: boolean
  status?: 'updating' | 'failed'
  message?: string
}

// Whether this server has room for a module right now.
export interface ModuleFit {
  needs_mb: number
  level: 'ok' | 'warn' | 'block'
  message?: string
}

export interface ModulesResponse {
  catalog: Manifest[]
  statuses: ModuleStatus[]
  links: Record<string, ModuleLink[]>
  updates: Record<string, ModuleUpdate>
  fit: Record<string, ModuleFit>
}

export interface CheckUpdatesResponse {
  updates: ModuleUpdate[]
}

export interface CompanyUser {
  username: string
  email: string
  name: string
  groups: string[]
  disabled: boolean
  last_login?: string
  last_login_ip?: string
  signed_in: boolean
}

export interface UsersResponse {
  available: boolean
  users: CompanyUser[]
}

export interface CompanyGroup {
  name: string
  members: string[]
}

export interface GroupsResponse {
  available: boolean
  groups: CompanyGroup[]
}

export interface CreateUserResponse {
  success: boolean
  password: string
}

export interface ResetPasswordResponse {
  success: boolean
  password: string
}

export interface VpnUser {
  username: string
  name: string
  has_access: boolean
  key_expires_at: string
  login: boolean
}

export interface VpnDevice {
  id: string
  groups: { id: string; name: string }[]
  name: string
  ip: string
  connected: boolean
  last_seen: string
  os: string
}

export interface VpnUsersResponse {
  available: boolean
  domain_configured: boolean
  users: VpnUser[]
  devices: VpnDevice[]
}

export interface EnableVpnResponse {
  success: boolean
  setup_key: string
  login_email: string
  login_password: string
}

export type ThemeName = 'slate' | 'stone'

export interface SettingsResponse {
  language: string
  base_domain: string
  theme: ThemeName
  platform_version: string
  time_zone: string
  server_time: string
  https: boolean
  alert_webhook: string
  brand_name: string
  cert_mode: CertMode
  cert?: CertInfo
  lets_encrypt?: LetsEncryptStatus
  dns_providers: DnsProvider[]
}

export type CertMode = 'local' | 'upload' | 'acme-dns' | 'acme-http'

export interface CertInfo {
  names: string[]
  issuer: string
  not_after: string
}

export interface LetsEncryptStatus {
  email: string
  challenge: 'dns' | 'http'
  dns_provider: string
  saved_fields: string[]
  last_error?: string
  last_attempt?: string
}

export interface DnsProvider {
  id: string
  label: string
  fields: { key: string; label: string; optional?: boolean }[]
}

export interface ThemeResponse {
  language: string
  theme: ThemeName
  name?: string
}

export interface MeshDevice {
  id: number
  name: string
}

export interface MeshDevicesResponse {
  available: boolean
  devices: MeshDevice[]
}

export interface BackupConfig {
  destination: 'local' | 'aws' | 'sftp'
  aws_access_key_id: string
  aws_secret_access_key: string
  aws_bucket: string
  aws_region: string
  sftp_host: string
  sftp_port: number
  sftp_user: string
  sftp_password: string
  sftp_path: string
  sftp_fingerprint: string
  schedule: 'off' | 'daily' | 'weekly'
}

/** `key` is sent only until the admin confirms having saved it. */
export interface BackupKey {
  saved: boolean
  key?: string
}

export interface BackupRun {
  kind: 'backup' | 'restore' | 'restore-platform'
  started_at: string
  finished_at?: string
  status: 'running' | 'success' | 'error'
  error_message?: string
}

export interface PortalMe {
  dark?: boolean
  language: string
  username: string
  groups: string[]
}

export interface WikiPageSummary {
  id: number
  path: string
  title: string
  // Search results only: matching text with the matched words in << >>.
  snippet?: string
}

export interface WikiRecent {
  id: number
  path: string
  title: string
  author: string
  updated_at: string
}

export interface WikiPage {
  id: number
  path: string
  title: string
  content: string
  can_write: boolean
  updated_at: string
  updated_by: string
  revision_id: number
}

export interface WikiRevision {
  id: number
  author: string
  created_at: string
}

export interface WikiAttachment {
  id: number
  filename: string
  size_bytes: number
}

export interface WikiPermissionRule {
  group: string
  access: 'read' | 'write'
}

export interface ChatAttachment {
  id: number
  filename: string
  size_bytes: number
}

export interface ChatMessage {
  id: number
  sender_username: string
  group_name?: string
  recipient_username?: string
  custom_group_id?: number
  content: string
  created_at: string
  edited_at?: string
  deleted_at?: string
  attachment?: ChatAttachment
  reply_to?: ChatReply
  reactions?: ChatReaction[]
}

export interface ChatReaction {
  emoji: string
  users: string[]
}

export interface ChatReply {
  id: number
  sender_username: string
  content: string
  deleted?: boolean
}

export interface ChatUser {
  username: string
  online: boolean
}

export interface ChatCustomGroup {
  id: number
  name: string
  created_by: string
  members: string[]
}

export type CalendarKind = 'company' | 'personal'

export interface CalendarEvent {
  uid: string
  calendar: CalendarKind
  title: string
  description: string
  start: string
  end: string
  all_day: boolean
  created_by?: string
  attendees?: string[]
  // Invited colleagues who removed it from their own calendar (shown to the organizer only).
  declined?: string[]
  video_call_url?: string
  // '' / undefined = once; custom = set up in another calendar app.
  repeat?: '' | 'daily' | 'weekly' | 'monthly' | 'custom'
  // For one occurrence of a repeating event: the whole series' own start/end.
  series_start?: string
  series_end?: string
  // One date of a repeating event changed on its own in another app (read-only here).
  changed_date?: boolean
}

export interface DirectoryUser {
  username: string
  name: string
}

export interface CalendarEventsResponse {
  available: boolean
  events: CalendarEvent[]
}

export type CalendarDefaultView = 'month' | 'week' | 'day'

export interface CalendarSettings {
  start_time: string
  end_time: string
  slot_duration_minutes: number
  default_view: CalendarDefaultView
  member_colors: Record<string, string>
}

export interface ChatEvent {
  type: 'message' | 'message_updated' | 'presence' | 'group_invite' | 'group_changed' | 'typing'
  typing?: { username: string; group_name?: string; recipient_username?: string; custom_group_id?: number }
  message?: ChatMessage
  presence?: { username: string; online: boolean }
  group?: { id: number; name: string }
}

export type PhoneState = 'online' | 'in_call' | 'offline' | 'unknown'

export interface PhoneExtension {
  number: string
  name: string
  username: string | null
  password: string
  in_main_group: boolean
  dnd: boolean
  forward_to: string
  state: PhoneState
}

export interface PhoneSettings {
  trunk_enabled: boolean
  trunk_host: string
  trunk_username: string
  trunk_password_set: boolean
  trunk_caller_id: string
  allow_international: boolean
  trunk_status: 'off' | 'connected' | 'not_connected'
}

export interface PhoneCall {
  from: string
  to: string
  start: string
  talk_seconds: number
  result: 'answered' | 'voicemail' | 'missed' | 'busy' | 'failed'
}

export interface MyPhone {
  number: string
  name: string
  password: string
  dnd: boolean
  forward_to: string
}

export interface VoicemailMessage {
  id: string
  from: string
  date: string
  seconds: number
  new: boolean
}

export interface MyCall {
  from: string
  to: string
  start: string
  talk_seconds: number
  result: string
  direction?: 'in' | 'out'
}

export interface PhoneDirectoryEntry {
  number: string
  name: string
}

export interface PhoneMenuKey {
  digit: string
  label: string
  targets: string[]
}

export interface PhoneMenu {
  enabled: boolean
  recorder: string
  record_code: string
  has_greeting: boolean
  greeting_updated_at?: string
  options: PhoneMenuKey[]
}

export type ContactBook = 'company' | 'personal'

export interface ContactField {
  label: string
  value: string
}

export interface Contact {
  id: string
  book: ContactBook
  name: string
  organization?: string
  title?: string
  phones: ContactField[]
  emails: ContactField[]
  notes?: string
  created_by?: string
}

export interface ContactsResponse {
  available: boolean
  contacts: Contact[]
}

export type AssetKind = 'laptop' | 'desktop' | 'phone' | 'tablet' | 'printer' | 'network' | 'other'

export interface Asset {
  id: number
  name: string
  kind: AssetKind
  assigned_to: string
  serial: string
  purchased: string
  warranty_ends: string
  notes: string
  // expired | soon (ends within two months) | ok | '' (no end date)
  warranty: 'expired' | 'soon' | 'ok' | ''
}

export interface NetworkDevice {
  id: number
  mac: string
  ip: string
  vendor: string
  name: string
  approved: boolean
  online: boolean
  // The address is a randomised one (a phone's "private Wi-Fi address").
  private_mac: boolean
  first_seen: string
  last_seen: string
}

export interface DeviceScanner {
  ok: boolean
  at: string
  subnet: string
}

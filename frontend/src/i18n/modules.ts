import { i18n, language, t } from './index'
import type { ConfigField, Manifest } from '../api/types'

// Module texts come from each module's manifest, in English. Other languages
// translate them by module id and fall back to the manifest, so a module that
// arrives from the Module Store still shows something.
function translated(key: string, original: string): string {
  return language() !== 'en' && (i18n.global.te as (k: string) => boolean)(key) ? t(key) : original
}

export const moduleName = (m: Pick<Manifest, 'id' | 'name'>) => translated(`modules.${m.id}.name`, m.name)
export const moduleDescription = (m: Pick<Manifest, 'id' | 'description'>) => translated(`modules.${m.id}.description`, m.description)
export const moduleNote = (m: Pick<Manifest, 'id' | 'connect_note'>) => translated(`modules.${m.id}.note`, m.connect_note ?? '')
export const fieldLabel = (module: string, f: Pick<ConfigField, 'key' | 'label'>) => translated(`modules.${module}.fields.${f.key}`, f.label)

export const categoryLabel = (category: string) => translated(`modules.category.${category}`, category)

const STATUSES = ['not_installed', 'installing', 'running', 'stopped', 'error', 'updating']
export const statusLabel = (status: string) => (STATUSES.includes(status) ? t(`status.${status}`) : status.replaceAll('_', ' '))

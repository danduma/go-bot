import type { AppRoute, SettingsTab } from '../navigation/routes.ts'

/** A page of the settings. Memory and plugins have addresses of their own. */
export type SettingsPage = SettingsTab | 'memory' | 'plugins'
export type SettingsGroup = { id: string; label: string; pages: { id: SettingsPage; label: string }[] }

export const settingsGroups: SettingsGroup[] = [
  { id: 'kami', label: 'Assistant', pages: [{ id: 'companion', label: 'Name and look' }, { id: 'personality', label: 'Personality' }, { id: 'proactive', label: 'Proactive assistance' }] },
  { id: 'memory', label: 'Memory', pages: [{ id: 'memory', label: 'Memory' }] },
  { id: 'accounts', label: 'Accounts', pages: [{ id: 'connections', label: 'Connections' }, { id: 'channels', label: 'Channels' }, { id: 'plugins', label: 'Plugins' }] },
  { id: 'ai', label: 'AI', pages: [{ id: 'models', label: 'Models' }, { id: 'agents', label: 'Agents' }, { id: 'web-search', label: 'Web search' }, { id: 'image-generation', label: 'Image generation' }, { id: 'speech', label: 'Speech' }] },
  // One page holds both, and each address leads to its part.
  { id: 'general', label: 'General', pages: [{ id: 'language', label: 'General' }, { id: 'phone', label: 'Connect phone' }] },
]
export const groupOf = (page: SettingsPage) => settingsGroups.find(group => group.pages.some(item => item.id === page))!

/** The page of the settings that an address shows, if it is one. */
export function settingsPage(route: AppRoute): SettingsPage | undefined {
  return route.section === 'settings' ? route.tab : route.section === 'memory' || route.section === 'plugins' ? route.section : undefined
}

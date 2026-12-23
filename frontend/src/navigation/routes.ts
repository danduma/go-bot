import type { BoardPage } from '../board/board'

export type SettingsTab = 'personality' | 'models' | 'web-search' | 'image-generation' | 'proactive' | 'companion' | 'connections' | 'channels'

// Only the settings section has a settings tab. Workspace IDs and chat IDs
// belong to their own sections, so navigation cannot mistake them for settings.
export type AppRoute =
  | { section: 'chats'; id?: string }
  | { section: 'teams'; id?: string }
  | { section: 'spaces'; id?: string }
  | { section: 'board'; page: BoardPage }
  | { section: 'tasks' }
  | { section: 'plugins' }
  | { section: 'settings'; tab: SettingsTab }

const settingsTabs: readonly string[] = ['models', 'web-search', 'image-generation', 'proactive', 'companion', 'personality', 'connections', 'channels']
const boardPages: readonly string[] = ['feed', 'ideas', 'goals', 'library']
const workspacePath = /^\/(chat|teams|spaces)(?:\/([\da-f]{8}-(?:[\da-f]{4}-){3}[\da-f]{12}))?$/i

export function parseRoute(path: string, imageGenerationEnabled = true): AppRoute {
  const tab = path.startsWith('/settings/') ? path.slice('/settings/'.length) : ''
  if (settingsTabs.includes(tab)) {
    return { section: 'settings', tab: tab === 'image-generation' && !imageGenerationEnabled ? 'models' : tab as SettingsTab }
  }
  if (boardPages.includes(path.slice(1))) return { section: 'board', page: path.slice(1) as BoardPage }
  if (path === '/plugins') return { section: 'plugins' }
  if (path === '/tasks') return { section: 'tasks' }
  const match = workspacePath.exec(path)
  if (match) {
    const section = match[1].toLowerCase()
    if (section === 'teams' || section === 'spaces') return { section, id: match[2] }
    if (match[2]) return { section: 'chats', id: match[2] }
  }
  return { section: 'chats' }
}

export function routePath(route: AppRoute): string {
  if (route.section === 'settings') return '/settings/' + route.tab
  if (route.section === 'board') return '/' + route.page
  if (route.section === 'chats') return route.id ? '/chat/' + route.id : '/'
  if (route.section === 'teams' || route.section === 'spaces') return '/' + route.section + (route.id ? '/' + route.id : '')
  return '/' + route.section
}

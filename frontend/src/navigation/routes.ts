import type { BoardPage } from '../board/board'

export type SettingsTab = 'speech' | 'personality' | 'models' | 'web-search' | 'image-generation' | 'proactive' | 'companion' | 'connections' | 'channels' | 'agents' | 'phone' | 'language'

// Only the settings section has a settings tab. Workspace IDs and chat IDs
// belong to their own sections, so navigation cannot mistake them for settings.
export type AppRoute =
  | { section: 'chats'; id?: string }
  | { section: 'apps'; id?: string }
  /** Goals and tasks can show those of one topic. */
  | { section: 'board'; page: BoardPage; topic?: string }
  | { section: 'tasks'; topic?: string }
  /** `note` is the path of the open note. */
  | { section: 'memory'; note?: string }
  | { section: 'plugins' }
  /** `mail` shows only the connections that have a mailbox. */
  | { section: 'settings'; tab: SettingsTab; mail?: true }

const settingsTabs: readonly string[] = ['speech', 'models', 'web-search', 'image-generation', 'proactive', 'companion', 'personality', 'connections', 'channels', 'agents', 'phone', 'language']
const boardPages: readonly string[] = ['feed', 'ideas', 'goals', 'library']
const workspacePath = /^\/(chat|apps)(?:\/([\da-f]{8}-(?:[\da-f]{4}-){3}[\da-f]{12}))?$/i

export function parseRoute(address: string, imageGenerationEnabled = true): AppRoute {
  const [path, query] = address.split('?')
  const topic = new URLSearchParams(query).get('topic'), note = new URLSearchParams(query).get('note')
  const tab = path.startsWith('/settings/') ? path.slice('/settings/'.length) : ''
  if (settingsTabs.includes(tab)) {
    return { section: 'settings', tab: tab === 'image-generation' && !imageGenerationEnabled ? 'models' : tab as SettingsTab,
      ...(tab === 'connections' && new URLSearchParams(query).get('for') === 'mail' && { mail: true as const }) }
  }
  // Ideas are part of Today, which has the address of the feed.
  if (path === '/ideas') return { section: 'board', page: 'feed' }
  if (boardPages.includes(path.slice(1))) return { section: 'board', page: path.slice(1) as BoardPage, ...(topic && path === '/goals' && { topic }) }
  if (path === '/memory') return { section: 'memory', ...(note && { note }) }
  if (path === '/plugins') return { section: 'plugins' }
  if (path === '/tasks') return { section: 'tasks', ...(topic && { topic }) }
  const match = workspacePath.exec(path)
  if (match) {
    const section = match[1].toLowerCase()
    if (section === 'apps') return { section, id: match[2] }
    if (match[2]) return { section: 'chats', id: match[2] }
  }
  return { section: 'chats' }
}

export function routePath(route: AppRoute): string {
  if (route.section === 'settings') return '/settings/' + route.tab + (route.mail ? '?for=mail' : '')
  if (route.section === 'memory') return '/memory' + (route.note ? '?' + new URLSearchParams({ note: route.note }) : '')
  const query = 'topic' in route && route.topic ? '?' + new URLSearchParams({ topic: route.topic }) : ''
  if (route.section === 'board') return '/' + route.page + query
  if (route.section === 'chats') return route.id ? '/chat/' + route.id : '/'
  if (route.section === 'apps') return '/' + route.section + (route.id ? '/' + route.id : '')
  return '/' + route.section + query
}

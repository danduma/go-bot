// The pages Kami keeps for its user, shared by the web and mobile apps.
export type Goal = { id: string; title: string; category: string; /** Slug of its topic. */ topic?: string; detail?: string; progress?: string; due?: string; done: boolean; createdAt: number; updatedAt: number; completedAt?: number }
export type Idea = { id: string; title: string; detail: string; category: string; emoji?: string; prompt: string; createdAt: number }
export type Post = { id: string; title: string; body: string; topic?: string; emoji?: string; sources?: { title: string; url: string }[]; feedback?: 'up' | 'down'; createdAt: number }
export type Media = { id: string; prompt: string; width: number; height: number; createdAt: number }
export type CheckIns = 'fewer' | 'normal' | 'more'
export type Board = { goals: Goal[]; ideas: Idea[]; feed: Post[]; media: Media[]; feedBrief: string; personality: string; checkIns: CheckIns; running: boolean }
/** What the user chose for the assistant. An empty name or look is the default. */
export type AssistantSettings = { name: string; look: string; shifts?: boolean; introduced: boolean; personality: string }
/** `revision` identifies the text that was read, so a save cannot replace newer memories. */
export type Memory = { user: string; notes: string; revision?: string }
export type GoalInput = Partial<Pick<Goal, 'title' | 'category' | 'topic' | 'detail' | 'due' | 'done'>>
export type BoardPage = 'feed' | 'ideas' | 'goals' | 'library'
type Request = <T>(path: string, init?: RequestInit) => Promise<T>

export const goalCategories = [
  { id: 'health', label: 'Health' }, { id: 'relationships', label: 'Relationships' }, { id: 'finance', label: 'Finance' },
  { id: 'career', label: 'Career' }, { id: 'interests', label: 'Interests' }, { id: 'productivity', label: 'Productivity' }, { id: 'other', label: 'Other' },
] as const
export const checkInLabels = { fewer: 'Fewer', normal: 'Normal', more: 'More' } as const

export function boardApi(request: Request) {
  const send = <T,>(method: string, path: string, body?: unknown) => request<T>('/v1/board' + path, {
    method, ...(body !== undefined && { headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) }),
  })
  const at = (kind: string, id: string) => '/' + kind + '/' + encodeURIComponent(id)
  return {
    load: (signal?: AbortSignal) => request<Board>('/v1/board', { signal }),
    refresh: () => send<void>('POST', '/refresh'),
    createGoal: (goal: GoalInput) => send<Goal>('POST', '/goals', goal),
    updateGoal: (id: string, goal: GoalInput) => send<Goal>('PATCH', at('goals', id), goal),
    remove: (kind: 'goals' | 'ideas' | 'feed', id: string) => send<void>('DELETE', at(kind, id)),
    rate: (id: string, feedback: '' | 'up' | 'down') => send<void>('PATCH', at('feed', id), { feedback }),
    settings: () => request<AssistantSettings>('/v1/board/settings'),
    configure: (settings: Partial<Pick<Board, 'feedBrief' | 'personality' | 'checkIns'> & AssistantSettings>) => send<void>('PATCH', '/settings', settings),
    memory: () => request<Memory>('/v1/board/memory'),
    saveMemory: (memory: Partial<Memory>) => send<Memory | undefined>('PATCH', '/memory', memory),
    latestNotice: () => request<{ latest: number }>('/v1/board/notices'),
  }
}

export function ideaSections(ideas: Idea[]) {
  const sections = new Map<string, Idea[]>()
  for (const idea of ideas) sections.set(idea.category, [...sections.get(idea.category) ?? [], idea])
  return [...sections].map(([title, items]) => ({ title, items }))
}

export function postMessage(post: Post) {
  return 'About your feed post “' + post.title + '”:\n\n' + post.body.trim().replace(/^/gm, '> ') + '\n\n'
}
export function goalMessage(goal: Goal) {
  return 'Let’s work on my goal “' + goal.title + '”.' + (goal.progress ? ' Last status: ' + goal.progress : '')
}
export const mediaPath = (id: string, thumbnail = false) => '/v1/board/media/' + encodeURIComponent(id) + (thumbnail ? '?size=thumb' : '')
export const boardTitles = { feed: 'Feed', ideas: 'Ideas', goals: 'Goals', library: 'Library' } as const

export function validDue(value: string) {
  if (!value) return true
  const date = new Date(value + 'T00:00:00Z')
  return /^\d{4}-\d{2}-\d{2}$/.test(value) && !Number.isNaN(date.getTime()) && date.toISOString().startsWith(value)
}

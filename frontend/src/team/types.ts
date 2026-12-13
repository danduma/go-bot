export type Team = { id: string; name: string; createdAt: string; archived: boolean; instructions: string; originDefinitionId?: string; deleting?: boolean; unavailable?: boolean }
export type Bot = { id: string; name: string; title: string; avatarId?: string; originDefinitionId?: string; identity: string; engineRef: string; revision: string; active: boolean }
export type Conversation = { id: string; kind: 'direct' | 'group'; name: string; botId?: string; botIds?: string[] }
export type Resource = {handle:string;name:string;mediaType:string;size:number;sha256?:string}
export type Content = { type: 'text' | 'image' | 'file'; text?: string; resource?: Resource;  }
export type Message = { id: string; seq: string; at: string; sender: { kind: 'user' | 'bot' | 'coordinator'; id: string; name: string; title?: string }; content: Content[]; targets: string[]; replyTo?: string[] }
export type EngineFailure = { code: string; message: string; retryable?: boolean; action?: string; rejected?: boolean }
export type Run = { id: string; botId: string; conversationId: string; status: string; error?: string; failure?: EngineFailure; failureStage?: string; triggers: string[]; supersededBy?: string; cancelRequested: boolean }
export type TeamQuestion = { publicMessageId?: string; id: string; conversationId: string; text: string; options?: string[]; state: 'pending' | 'answered' | 'cancelled'; answer?: string; reason?: string }
export type TeamFlow = { id: string; conversationId: string; from: string; to: string; kind: 'input' | 'send' | 'ask' | 'reply' | 'post' | 'handoff' | 'status'; state: string; questionState?: string; at: string }
export type TeamView = { flow?: TeamFlow[]; questions: TeamQuestion[]; team: Team; txSeq: string; bots: Bot[]; conversations: Conversation[]; runs: Run[]; bindings: { id: string; botId: string; conversationId: string; epoch: string; resetAllowed: boolean }[] }
export type Engine = { id: string; name: string; kind: string }
export type MessagePage = { messages: Message[]; before: string }
export type Interaction = { id: string; kind: 'question' | 'approval'; title: string; detail?: string; questions: { id: string; header?: string; text: string; multiple?: boolean; options?: { label: string; description?: string }[] }[] }
export type TeamEvent = { type: 'changed' | 'deleted' | 'resync' | 'live' | 'presentation' | 'execution.notice'; botId?: string; status?: string; failure?: EngineFailure; teamId?: string; sessionId?:string; txSeq?: string; runId?: string; conversationId?: string; live?: { type: string; text?: string; label?: string } }
export type TeamRequest = <T>(path: string, options?: RequestInit) => Promise<T>
export type TeamWatch = (id: string, signal: AbortSignal, onEvent: (event: TeamEvent) => void) => Promise<void>
export const write = (method: string, body: unknown): RequestInit => ({ method, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) })
export const teamPath = (id: string) => '/v1/teams/' + encodeURIComponent(id)
export function terminal(run: Run) { return Boolean(run.supersededBy) || ['completed', 'failed', 'cancelled'].includes(run.status) }
export function mergeMessages(before: Message[], incoming: Message[]) {
  const rows = new Map(before.map(row => [row.id, row]))
  for (const row of incoming) rows.set(row.id, row)
  return [...rows.values()].sort((a, b) => BigInt(a.seq) < BigInt(b.seq) ? -1 : BigInt(a.seq) > BigInt(b.seq) ? 1 : 0)
}

// Reconnects may miss more than one page. Fetch backwards until the new page
// touches the previously contiguous prefix, including gaps from a fast POST.
export async function loadMessagePage(request: TeamRequest, path: string, previous: Message[], before = ''): Promise<MessagePage> {
  let page = await request<MessagePage>(path + (before ? '?before=' + encodeURIComponent(before) : ''))
  if (before || !previous.length) return page
  let through = BigInt(previous[0].seq)
  for (const row of previous.slice(1)) { const seq = BigInt(row.seq); if (seq > through + 1n) break; through = seq }
  let rows = page.messages
  while (page.before && rows.length && BigInt(rows[0].seq) > through + 1n) {
    const earlier = await request<MessagePage>(path + '?before=' + encodeURIComponent(page.before))
    if (!earlier.messages.length || BigInt(earlier.messages[0].seq) >= BigInt(rows[0].seq)) throw new Error('Message pagination did not advance')
    rows = mergeMessages(earlier.messages, rows); page = earlier
  }
  return { messages: rows, before: page.before }
}
export const runLabels: Record<string, string> = { queued: 'Queued', preparing: 'Preparing', submitting: 'Sending', admitted: 'Queued', running: 'Working', blocked: 'Blocked', waiting_input: 'Waiting for your answer', unknown: 'Execution unconfirmed', completed: 'Completed', failed: 'Failed', cancelled: 'Cancelled' }

// Older Hosts may still return a diagnostic placeholder for unreadable Team files.
export const availableTeams = (teams: Team[]) => teams.filter(team => !team.unavailable)

// Shared with the mobile app, which sends requests in its own way.
type Send = <T>(path: string, options?: RequestInit) => Promise<T>

export type AgentCLIId = 'codex' | 'claude' | 'agy' | 'opencode'
/** Orders the answers of the Host about one thing. A new bootId means that it has started again. */
export type AgentsVersion = { bootId: string; revision: number }
export type AgentCLI = { id: AgentCLIId; name: string; version?: string; previous?: string; installing: boolean; channels: boolean }
export type AgentModel = { id: string; name: string; description?: string; efforts?: string[]; default?: boolean }
export type AgentWindow = { name: string; usedPercent: number; resetsAt?: string }
export type AgentQuota = { known: boolean; plan?: string; windows?: AgentWindow[]; blocked: boolean; checkedAt?: string }
export type AgentSignIn = {
  id: string; cli: AgentCLIId; accountId: string; state: 'installing' | 'waiting' | 'checking' | 'done' | 'failed' | 'expired'
  /** `userCode` is typed on the page at `url`; with `needsCode` that page gives a code to bring back. */
  url?: string; userCode?: string; needsCode: boolean; error?: string; reason?: string; sameAs?: string
  /** Another try by the owner keeps the time of the one that did not work. */
  askedAt: string
}
export type AgentAccount = {
  account: {
    id: string; cli: AgentCLIId; name: string; note?: string; enabled: boolean; source: 'signed-in' | (string & {})
    forChannels?: boolean; createdAt?: string; login?: { name?: string; plan?: string; out?: boolean }
  }
  signedIn: boolean; quota: AgentQuota; quotaError?: string; models: AgentModel[]; signIn?: AgentSignIn
}
export type AgentsSnapshot = AgentsVersion & { clis: AgentCLI[]; accounts: AgentAccount[] }

export type AgentWorker = { cli: AgentCLIId; account: string; name: string; model?: string; effort?: string }
export type AgentTaskState = 'queued' | 'running' | 'waiting' | 'completed' | 'failed' | 'cancelled'
export type AgentTask = {
  task: {
    id: string; job: string; description: string; workspace: string; createdAt: string
    /** The chat that hears of it, and others that gave it work. */
    parent?: string; askers?: string[]
    lead?: string; name?: string; channel?: string; place?: { topic?: string; app?: string }; worktree?: { path: string; branch: string }
    /** A step of a workflow, which reports there. With `stepRuns` its chat went on with it. */
    oneOff?: boolean; stepRuns?: string[]
  }
  agent?: AgentWorker; state: AgentTaskState; step?: string; since?: string; background?: number
  questions?: { id: string; kind: string; title: string; detail?: string }[]
  failure?: { code: string; message: string; resetsAt?: string }; helpers?: AgentTask[]
}
export type AgentTaskList = AgentsVersion & { tasks: AgentTask[] }
export type AgentTalk = { at: string; kind: 'start' | 'message' | 'result'; from: string; fromName: string; to: string; toName: string; text: string; state: 'sent' | 'delivered' | 'failed' }
export type AgentTaskDetail = AgentsVersion & AgentTask & {
  messages?: string[]; result?: { id: string; content: { type: string; text?: string }[] }; changed?: string[]; changedError?: string; talk?: AgentTalk[]
}
/** Only OpenCode needs these, because it signs in to many services. */
export type AgentLogin = { service?: string; method?: string; apiKey?: string; answer?: Record<string, unknown> }
export type AgentAccountInput = AgentLogin & { cli: AgentCLIId; name?: string; note?: string; forChannels?: boolean }

const body = (method: string, value?: unknown): RequestInit => ({ method, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(value ?? {}) })
const root = '/v1/agents'
const at = (list: 'accounts' | 'sign-ins' | 'tasks', id: string) => `${root}/${list}/${encodeURIComponent(id)}`

export const agentCalls = (send: Send) => ({
  snapshot: (signal?: AbortSignal) => send<AgentsSnapshot>(root, { signal }),
  add: (input: AgentAccountInput) => send<AgentSignIn>(root + '/accounts', body('POST', input)),
  edit: (id: string, input: { name?: string; note?: string; enabled?: boolean }) => send<AgentAccount>(at('accounts', id), body('PATCH', input)),
  /** Without `stopActivity` the Host refuses with account_in_use while tasks work on the account. */
  remove: (id: string, stopActivity = false) => send<void>(at('accounts', id) + (stopActivity ? '?stopActivity=true' : ''), { method: 'DELETE' }),
  order: (accounts: string[]) => send<void>(root + '/order', body('PUT', { accounts })),
  signIn: (id: string, login: AgentLogin = {}) => send<AgentSignIn>(at('accounts', id) + '/sign-in', body('POST', login)),
  refresh: (id: string) => send<AgentAccount>(at('accounts', id) + '/refresh', body('POST')),
  code: (id: string, code: string) => send<AgentSignIn>(at('sign-ins', id) + '/code', body('POST', { code })),
  cancel: (id: string) => send<void>(at('sign-ins', id), { method: 'DELETE' }),
  tasks: (signal?: AbortSignal) => send<AgentTaskList>(root + '/tasks', { signal }),
  task: (id: string, signal?: AbortSignal) => send<AgentTaskDetail>(at('tasks', id), { signal }),
  stop: (id: string) => send<void>(at('tasks', id) + '/stop', body('POST')),
})
export type AgentCalls = ReturnType<typeof agentCalls>

// Shared with the mobile app, which sends requests in its own way.
type Send = <T>(path: string, options?: RequestInit) => Promise<T>

export type ConnectionField = { id: string; label: string; secret?: boolean; optional?: boolean; default?: string; placeholder?: string }
/** One part of an account: what the owner chose in Kami, and what the service allows. */
export type Permission = { id: string; name: string; chosen: boolean; allowed: boolean; changes: boolean; missing?: boolean }
export type ConnectionMethod = 'signin' | 'app' | 'token'
export type ConnectionService = { id: string; name: string; category: string; about: string; fields?: ConnectionField[]; steps?: string[]; help?: string; sources?: { id: string; name: string }[]; methods: ConnectionMethod[]
  /** The parts that can be allowed by themselves. */
  permissions?: Permission[]
  /** The service can only be read, so there is no access to choose. */
  readOnly?: boolean }
export type ConnectionAccess = 'read' | 'ask' | 'write'
export type Connection = {
  id: string; service: string; method: ConnectionMethod; name: string; account?: string; url?: string; values?: Record<string, string>
  access: ConnectionAccess; index: string[]; shell: boolean; error?: string; status: 'connected' | 'connecting' | 'signin' | 'failed'
  permissions?: Permission[]
  syncing?: boolean; tools?: number; indexed?: { source: string; items: number; at?: string; error?: string }[]
}
export type Connections = { services: ConnectionService[]; redirect: string; connections: Connection[] }
export type ConnectionInput = Partial<Pick<Connection, 'service' | 'method' | 'name' | 'url' | 'values' | 'access' | 'index' | 'shell'>> & { parts?: string[] }

export type ChannelService = { id: string; name: string; tokens: { id: string; label: string; placeholder: string }[]; steps: string[]; help: string }
export type ChannelConnection = {
  id: string; service: string; name: string; persona: string; enabled: boolean; guests: boolean; ownerId?: string; ownerName?: string; pairCode?: string
  status: string; error?: string; username?: string; warning?: string
}
export type ChannelGrants = { memory: boolean; computer: boolean; connectors: string[] | null }
export type Channel = {
  id: string; connectionId: string; kind: 'private' | 'group'; name: string; about?: string; topic?: string; owner?: boolean; status: 'pending' | 'active' | 'muted'
  instructions: string; reply: 'mentions' | 'all' | 'owner'; grants: ChannelGrants; lastAt?: string
}
export type Channels = { services: ChannelService[]; connections: ChannelConnection[]; channels: Channel[] }
export type ChannelMessage = { seq: number; at: string; senderName: string; role: string; text: string }

const body = (method: string, value?: unknown): RequestInit => ({ method, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(value ?? {}) })
const connectors = '/v1/connectors', channels = '/v1/channels'

export const connectionCalls = (send: Send) => ({
  list: (signal?: AbortSignal) => send<Connections>(connectors, { signal }),
  add: (input: ConnectionInput) => send<Connection>(connectors, body('POST', input)),
  update: (id: string, input: ConnectionInput) => send<Connection>(`${connectors}/${encodeURIComponent(id)}`, body('PATCH', input)),
  remove: (id: string) => send<void>(`${connectors}/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  sync: (id: string) => send<unknown>(`${connectors}/${encodeURIComponent(id)}/sync`, body('POST')),
})

export const channelCalls = (send: Send) => ({
  list: (signal?: AbortSignal) => send<Channels>(channels, { signal }),
  add: (input: { service: string; name?: string; tokens: Record<string, string> }) => send<ChannelConnection>(channels + '/connections', body('POST', input)),
  updateConnection: (id: string, input: { name?: string; persona?: string; enabled?: boolean; guests?: boolean; unpair?: boolean; tokens?: Record<string, string> }) => send<ChannelConnection>(`${channels}/connections/${encodeURIComponent(id)}`, body('PATCH', input)),
  removeConnection: (id: string) => send<void>(`${channels}/connections/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  update: (id: string, input: Partial<Pick<Channel, 'instructions' | 'status' | 'reply' | 'grants'>>) => send<Channel>(`${channels}/${encodeURIComponent(id)}`, body('PATCH', input)),
  remove: (id: string) => send<void>(`${channels}/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  messages: (id: string, signal?: AbortSignal) => send<{ messages: ChannelMessage[] | null }>(`${channels}/${encodeURIComponent(id)}/messages`, { signal }),
})

/** The reason a change was refused, as the Host or the service explains it, without the leading error code. */
export function refusal(message: string | undefined, fallback: string) {
  if (!message) return fallback
  const code = message.indexOf(': '), text = code < 0 ? message : message.slice(code + 2)
  return text.charAt(0).toUpperCase() + text.slice(1)
}

export const accessLabels: Record<ConnectionAccess, string> = { read: 'Only read', ask: "Ask before what can't be undone", write: 'Make changes without asking' }
export const methodLabels: Record<ConnectionMethod, string> = { signin: 'Sign in with the browser', app: 'Your own app', token: 'Key or token' }
export const replyLabels: Record<Channel['reply'], string> = { mentions: 'Anyone who mentions it', all: 'Anyone, whenever it can help', owner: 'Only me' }

/** What the owner sends the bot to show which account is theirs. */
export function pairing(connection: ChannelConnection) {
  const telegram = connection.service === 'telegram'
  return {
    command: (telegram ? '/start ' : 'pair ') + connection.pairCode,
    link: telegram && connection.username ? `https://t.me/${encodeURIComponent(connection.username.replace(/^@/, ''))}?start=${connection.pairCode}` : undefined,
  }
}

import type { ConnectionField, Permission } from '../api/connectionCalls.ts'

type Send = <T>(path: string, options?: RequestInit) => Promise<T>
export type SetupStep = 'project' | 'personal' | 'credentials'
export type ConnectFlow = {
  service: string
  status: 'setup' | 'signin' | 'connecting' | 'resuming' | 'completed' | 'failed'
  connectionId?: string
  method?: 'app' | 'signin' | 'token'
  account?: string
  step?: SetupStep
  redirect?: string
  fields?: ConnectionField[]
  url?: string
  error?: string
  permissions?: Permission[]
  /** The card asks to make changes, not only to read. */
  changes?: boolean
  access?: 'read' | 'ask' | 'write'
}
export type ConnectChatCalls = ReturnType<typeof connectChatCalls>

/** Identity comes from the stored card. Only the Host can resume its original work. */
export function connectChatCalls(send: Send, session: string, call: string) {
  const path = `/v1/connectors/chat/${encodeURIComponent(session)}/${encodeURIComponent(call)}`
  const post = (suffix: string, value: unknown) => send<ConnectFlow>(path + suffix, {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(value),
  })
  return {
    read: (signal?: AbortSignal) => send<ConnectFlow>(path, { signal }),
    start: (permissions?: string[]) => post('', permissions?.length ? { permissions } : {}),
    check: (step: SetupStep, values: Record<string, string>) => post('/check', { step, values }),
  }
}

export const googleSetup = {
  project: { title: 'Google project', text: 'Create a Google Cloud project. Enable the Gmail, Calendar, Drive, Docs, Sheets and Slides APIs.', url: 'https://console.cloud.google.com/apis/library' },
  personal: { title: 'Personal mode', text: 'In Google Auth Platform, choose Personal mode. Use the Google account that created this app.', url: 'https://console.cloud.google.com/auth/overview/personal' },
  credentials: { title: 'Google client', text: 'Create a Desktop app OAuth client and download its JSON. Sign-in returns to the address below.', url: 'https://console.cloud.google.com/auth/clients' },
} as const

/** The file of a client the owner already has. Choosing it answers its step alone. */
export const clientFile = 'desktopJSON'
export type SetupPath = 'have' | 'create'

/** The first step serves an owner who has a client, and one who must create it. */
export function setupPath(flow: ConnectFlow): SetupPath | undefined {
  if (flow.step !== 'project' || !flow.fields?.some(field => field.id === clientFile)) return
  // A saved problem with the project check belongs to the guided steps.
  return flow.error && !flow.error.includes('JSON') ? 'create' : 'have'
}

/** What a step still needs besides a file. */
export function setupInput(flow: ConnectFlow | undefined, values: Record<string, string>) {
  const fields = flow?.fields?.filter(field => field.id !== clientFile) ?? []
  const required = (field: ConnectionField) => !field.optional && !field.default
  const missing = fields.some(field => required(field) && !(field.id === 'confirmation' ? values[field.id] === 'true' : values[field.id]?.trim()))
  return { fields, required, missing }
}

/** Browser authorization stays in the existing provider/loopback flow. */
export function signInAddress(value?: string) {
  try { const url = new URL(value ?? ''); return ['https:', 'http:'].includes(url.protocol) && !url.username && !url.password ? url.href : undefined }
  catch { return undefined }
}

import type { Schedule, SchedulePatch } from '../tasks/schedules.ts'
import { dutyURL, topicsPath, type Duty, type Topic } from '../tasks/duties.ts'
import { platform } from '../platform.ts'
import type { ReasoningEffort } from '../settings/effort'
import type { ModelProtocol } from "../settings/modelProtocol"
import type { PermissionMode, SessionPermission } from '../chat/permissions'
import { messageRequest } from '../chat/attachments.ts'
import { EventSourceParserStream } from 'eventsource-parser/stream'
import type { Answer, FileRef, PendingQuestion, QueueItem } from '../chat/transcript'
import { approvalAnswer, type SavedApproval } from '../chat/cards/approval.ts'
import type { WaitingPage } from '../agents/waiting.ts'
import { draftAnswer, type DraftText, type SavedDraft } from '../chat/cards/draft.ts'
import { sendQuery, type ChatMarks } from '../chat/marks.ts'
import type { Outcome } from '../chat/opened'
import type { Timing } from '../chat/timing'
import type { ProactiveStatus } from '../settings/proactiveState'

export type SessionRow = {
  isMain?: boolean
  sessionId: string
  createdAt: string
  title?: string
  cwd?: string
  /** The slug of the topic that the chat belongs to. */
  topic?: string
  /** Whether it is the lasting chat of that topic. */
  topicChat?: boolean
  /** The app whose own chat this is. */
  app?: string
  /** Messages of Kami that no device has reported as read. */
  unread?: number
  lastMessageAt?: string
}

export type SessionEvent = {
  seq: number
  time?: number
  type: string
  data: unknown
}

export type TranscriptPage = {
  events: SessionEvent[]
  before: number | null
  throughSeq: number | null
  queue: QueueItem[]
  questions: PendingQuestion[] | null
  drafts?: SavedDraft[]
  marks?: ChatMarks
  baseline?: { revision: number; activeAttempt?: unknown }
  permission?: SessionPermission
}

export class APIError extends Error {
  status: number
  details?: unknown

  constructor(status: number, message: string, details?: unknown) {
    super(message)
    this.status = status
    this.details = details
  }
}

export function settingsApplyFailed(error: unknown) {
  return error instanceof APIError && error.message === 'settings_saved_host_apply_failed'
}

let signedOut = () => {}
/** Reports that the server no longer accepts this device's session. */
export function onSignedOut(listener: () => void) {
  signedOut = listener
  return () => { signedOut = () => {} }
}

async function requireSuccess(response: Response) {
  if (response.ok) return response
  const failure = await response.json().catch(() => null)
  if (response.status === 401 && failure?.error === 'sign_in_required') signedOut()
  throw new APIError(response.status, typeof failure?.error === 'string' ? failure.error : '', failure)
}

function controllerHeaders(input?: HeadersInit, userId?: string) {
  const headers = new Headers(input)
  if (userId) headers.set('X-User-ID', userId)
  if (platform.origin()) headers.set('X-Kami-Controller-Origin', platform.origin())
  return headers
}

export async function request<T>(path: string, options?: RequestInit, userId?: string): Promise<T> {
  const headers = controllerHeaders(options?.headers, userId)
  const response = await requireSuccess(await fetch(path, { ...options, headers }))
  if (response.status === 204) return undefined as T
  return response.json() as Promise<T>
}

export type ModelSelection = { endpointId: string; modelId: string; reasoningEffort?: ReasoningEffort }
export type ModelEndpoint = { authType?: 'api-key' | 'oauth'; provider?: string; connectionStatus?: 'not_connected' | 'connected' | 'permission_required' | 'reauthorization_required'; accountLabel?: string; planUsageNoticeAcknowledged?: boolean; protocol?: ModelProtocol; name: string; baseUrl: string; hasApiKey: boolean; models: string[]; reasoningEffort?: ReasoningEffort }
export type ModelSettings = { defaultReasoningEffort?: ReasoningEffort; defaultEndpointId: string; endpoints: Record<string, ModelEndpoint> }
export type SessionModel = { selection: ModelSelection | null; status: 'ready' | 'unconfigured' | 'unavailable' }

function write(method: string, body: unknown): RequestInit {
  return { method, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) }
}

const schedulePath = (id: string) => '/v1/host/schedules/' + encodeURIComponent(id)

/** `seen` is the version on screen; the server refuses to change a newer one. */
export function editSchedule(userId: string, seen: Schedule, patch: SchedulePatch) {
  return request<Schedule>(schedulePath(seen.record.id), write('PATCH', { action: 'update', expectedUpdatedAt: seen.updatedAt ?? null, patch }), userId)
}
export function deleteSchedule(userId: string, seen: Schedule) {
  return request<unknown>(schedulePath(seen.record.id), write('PATCH', { action: 'delete', expectedUpdatedAt: seen.updatedAt ?? null }), userId)
}
export function readSchedule(userId: string, id: string, signal?: AbortSignal) {
  return request<Schedule>(schedulePath(id), { signal }, userId)
}
export function runSchedule(userId: string, id: string) {
  return request<Schedule>(schedulePath(id) + '/run', { method: 'POST' }, userId)
}

export function getTopics(userId: string, signal?: AbortSignal) {
  return request<{ topics: Topic[] }>(topicsPath, { signal }, userId)
}
export function pauseDuty(userId: string, duty: Duty, paused: boolean) {
  return request<Duty>(dutyURL(duty), write('PATCH', { paused }), userId)
}
export function removeDuty(userId: string, duty: Duty) {
  return request<void>(dutyURL(duty), { method: 'DELETE' }, userId)
}

export function getProactiveSettings(userId: string, signal?: AbortSignal) {
  return request<ProactiveStatus>('/v1/settings/proactive', { signal }, userId)
}

export function saveProactiveSettings(userId: string, enabled: boolean) {
  return request<ProactiveStatus>('/v1/settings/proactive', write('PUT', { enabled }), userId)
}

/** `appAccess` opens published app files, whose sandboxed frames cannot use the session. */
export type SignIn = { userId: string; appAccess: string }

export function registerAccount(userId: string, password: string) {
  return request<SignIn>('/v1/accounts', write('POST', { userId, password }))
}
export function signIn(userId: string, password: string) {
  return request<SignIn>('/v1/session', write('POST', { userId, password }))
}
export function signOut() {
  return request<void>('/v1/session', { method: 'DELETE' })
}

/** A code that signs in one more client within a few minutes. */
export type Pairing = { code: string; expiresAt: string }
export function createPairing(userId: string) {
  return request<Pairing>('/v1/pairings', write('POST', {}), userId)
}

const modelSettingsPath = '/v1/settings/models'

export function getModelSettings(userId: string, signal?: AbortSignal) {
  return request<ModelSettings>(modelSettingsPath, { signal }, userId)
}

export type ProviderPage = 'web-search' | 'image-generation'
export type Provider = { id: string; name: string; defaultModel?: string; keyOptional?: boolean }
export type ProviderSettings = {
  provider: string
  defaultProvider: string
  providers: Provider[]
  entries: Record<string, { hasApiKey: boolean; model?: string }>
}

export function getProviderSettings(userId: string, page: ProviderPage, signal?: AbortSignal) {
  return request<ProviderSettings>('/v1/settings/' + page, { signal }, userId)
}

export function saveProviderSettings(userId: string, page: ProviderPage, settings: { provider: string; model?: string; apiKey?: string; activate?: boolean }) {
  return request<ProviderSettings>('/v1/settings/' + page, write('PUT', settings), userId)
}

export function removeProviderKey(userId: string, page: ProviderPage, provider: string) {
  return request<ProviderSettings>('/v1/settings/' + page + '?' + new URLSearchParams({ provider }), { method: 'DELETE' }, userId)
}

export function saveEndpoint(userId: string, endpointId: string | undefined, endpoint: Omit<ModelEndpoint, 'hasApiKey'> & { apiKey?: string }) {
  const path = modelSettingsPath + '/endpoints' + (endpointId ? '/' + encodeURIComponent(endpointId) : '')
  return request<{ endpointId: string; status: string }>(path, write(endpointId ? 'PATCH' : 'POST', endpoint), userId)
}

export function deleteEndpoint(userId: string, endpointId: string) {
  return request(modelSettingsPath + '/endpoints/' + encodeURIComponent(endpointId), { method: 'DELETE' }, userId)
}

export function saveDefaultEndpoint(userId: string, endpointId: string) {
  return request(modelSettingsPath + '/default', write('PUT', { endpointId }), userId)
}

export function getSessionModel(userId: string, id: string, signal?: AbortSignal) {
  return request<SessionModel>(sessionPath(id) + '/model', { signal }, userId)
}

export function saveSessionModel(userId: string, id: string, model: ModelSelection) {
  return request<SessionModel>(sessionPath(id) + '/model', write('PUT', model), userId)
}

export function getHostStatus(userId: string) {
  return request<{ status: string }>('/v1/host', undefined, userId)
}

export function accountStartError(error: unknown) {
  return error instanceof APIError && error.message === 'legacy_account_settings'
    ? 'This account uses an older settings format and cannot be opened by this version. Its data has been preserved.'
    : 'Could not start your Host. Try again.'
}

export function openAccount(userId: string, welcomeLocale: string = 'en') {
  return request<{ mainSessionId: string }>('/v1/host/start', write('POST', { welcomeLocale }), userId)
}

export function stopHost(userId: string) {
  return request<void>('/v1/host/stop', { method: 'POST' }, userId)
}

export type HostFile = { name: string; path: string; isDir: boolean; size: number }
export type HostFilesPage = {
  rootPath: string
  path: string
  files: HostFile[]
  nextOffset?: number
}

export async function listHostFiles(userId: string, path: string, offset: number, signal: AbortSignal) {
  const query = new URLSearchParams({ path, offset: String(offset) })
  const response = await requireSuccess(await fetch('/v1/host/files?' + query, {
    headers: { 'X-User-ID': userId }, cache: 'no-store', signal,
  }))
  const page: HostFilesPage = await response.json()
  return {
    ...page,
    storage: response.headers.get('X-Harness-Storage'),
    storageSource: response.headers.get('X-Harness-Storage-Source'),
  }
}

function sessionPath(id: string) {
  return '/v1/sessions/' + encodeURIComponent(id)
}

/** With `topic` the chat belongs to it from the start. */
export function createSession(userId: string, topic?: string) {
  return request<{ sessionId: string }>('/v1/sessions', topic ? write('POST', { topic }) : { method: 'POST' }, userId)
}

export function archiveSession(userId: string, id: string, stopActivity = false) {
  return request<void>(sessionPath(id) + (stopActivity ? '?stopActivity=true' : ''), { method: 'DELETE' }, userId)
}

export function sendMessage(userId: string, id: string, content: string, files: File[], messageId: string, fromCard = false, replyTo?: string) {
  return request<{ messageId: string }>(sessionPath(id) + '/messages' + sendQuery(messageId, fromCard, replyTo), messageRequest(content, files), userId)
}

/** Sets the owner's reaction to one of Kami's messages. An empty one takes it back. */
export function saveReaction(userId: string, id: string, messageId: string, emoji: string) {
  return request<void>(sessionPath(id) + '/messages/' + encodeURIComponent(messageId) + '/reaction', write('PUT', { emoji }), userId)
}

/** Tells the Host that a message was on the screen or was dismissed. It keeps that only for messages Kami started. */
export function saveOutcome(userId: string, id: string, messageId: string, outcome: Outcome) {
  return request<void>(sessionPath(id) + '/messages/' + encodeURIComponent(messageId) + '/outcome', write('PUT', { outcome }), userId)
}

/** Writes how long one message took to the Host's log. The answer does not depend on it. */
export function logChatTiming(userId: string, timing: Timing) {
  return request<void>('/v1/host/chat-timings', { ...write('POST', { client: platform.desktop ? 'desktop' : 'web', ...timing }), keepalive: !platform.desktop }, userId)
}

export function readTranscript(userId: string, id: string, before: number | null, signal?: AbortSignal) {
  const query = new URLSearchParams({ limit: '20' })
  if (before !== null) query.set('before', String(before))
  return request<TranscriptPage>(sessionPath(id) + '/transcript?' + query, { signal }, userId)
}

export function updateQueue(userId: string, id: string, messageId: string, action: 'steer' | 'delete') {
  const path = sessionPath(id) + '/queue/' + encodeURIComponent(messageId)
  return request<void>(action === 'steer' ? path + '/steer' : path, { method: action === 'steer' ? 'POST' : 'DELETE' }, userId)
}

export function getSessionPermission(userId: string, id: string, signal?: AbortSignal) {
  return request<SessionPermission>(sessionPath(id) + '/permissions', { signal }, userId)
}

export function saveSessionPermission(userId: string, id: string, mode: PermissionMode) {
  return request<SessionPermission>(sessionPath(id) + '/permissions', write('POST', { mode }), userId)
}

export function answerQuestion(userId: string, id: string, callId: string, answers: Answer[]) {
  return request<void>(sessionPath(id) + '/questions/' + encodeURIComponent(callId) + '/answer', write('POST', { answers }), userId)
}

export function readWaiting(userId: string) {
  return request<WaitingPage>('/v1/waiting', undefined, userId)
}

export function answerApproval(userId: string, approval: SavedApproval, allow: boolean) {
  const { path, body } = approvalAnswer(approval, allow)
  return request<unknown>(path, write('POST', body), userId)
}

export function answerDraft(userId: string, draft: SavedDraft, text?: DraftText) {
  const { path, body } = draftAnswer(draft, text)
  return request<unknown>(path, write('POST', body), userId)
}

export function stopTurn(userId: string, id: string, turn: number) {
  return request(sessionPath(id) + '/turns/' + turn + '/cancel', { method: 'POST' }, userId)
}

export async function fetchChatFile(userId: string, id: string, file: FileRef, name?: string, signal?: AbortSignal, fileBase?: string) {
  const path = file.source === 'presented'
    ? '/files/content?path=' + encodeURIComponent(file.path)
    : '/attachments/' + encodeURIComponent(file.attachmentId) + (name ? '?' + new URLSearchParams({ name }) : '')
  const response = await requireSuccess(await fetch((fileBase ?? sessionPath(id)) + path, {
    headers: { 'X-User-ID': userId }, signal,
  }))
  return response.blob()
}

export async function readHostStream(
  userId: string,
  cursors: Record<string, number | null>,
  signal: AbortSignal,
  onOpen: () => void,
  onEvent: (event: string, data: unknown) => void,
  onTraffic?: () => void,
) {
  const query = new URLSearchParams({ cursors: JSON.stringify(cursors) })
  const response = await fetch('/v1/host/stream?' + query, {
    headers: controllerHeaders({ Accept: 'text/event-stream', ...platform.streamHeaders() }, userId),
    signal,
  })
  await requireSuccess(response)
  if (!response.body) throw new Error('The event stream has no body')
  const reader = response.body
    .pipeThrough(new TextDecoderStream())
    .pipeThrough(new EventSourceParserStream({ onComment: onTraffic }))
    .getReader()
  try {
    onOpen()
    for (;;) {
      const { done, value } = await reader.read()
      if (done) return
      onTraffic?.()
      if (!value.event) continue
      onEvent(value.event, JSON.parse(value.data))
    }
  } finally {
    await reader.cancel().catch(() => {})
    reader.releaseLock()
  }
}

export function renameSession(userId: string, id: string, title: string) {
  return request<{ title: string }>(`/v1/sessions/${encodeURIComponent(id)}/title`, write('PUT', { title }), userId)
}

// Streaming URL for native media elements, which send the session cookie themselves.
export function chatVideoURL(id: string, path: string, fileBase?: string) {
  return (fileBase ?? sessionPath(id)) + '/files/content?' + new URLSearchParams({ path, inline: '1' })
}

import { applySessionEvent, applyStreamEvent, emptyTranscript, turnEndNotice, type Transcript } from './transcript.ts'
import { mergeMarks, type ChatMark } from './marks.ts'
import type { SessionEvent, TranscriptPage } from '../api/controller.ts'

export type CachedTranscript = {
  transcript: Transcript
  before: number | null
  cursor: number | null
}

const maxCachedChats = 20

// A cache belongs to one signed-in workspace. Each entry keeps only the
// pages the user has opened, plus the events received by the live stream.
export type HostEvent = { sessionId?: string; type: string; data: unknown }
export type SessionSummary = { generating: boolean; pending: 'approval' | 'question' | null }
type BufferedEvent = { type: string; data: unknown }

export class TranscriptCache {
  private readonly chats = new Map<string, CachedTranscript>()
  private readonly summaries = new Map<string, SessionSummary>()
  private readonly loading = new Map<string, BufferedEvent[]>()
  private readonly noticeListeners = new Map<string, Set<(message: string) => void>>()
  private readonly listeners = new Map<string, Set<() => void>>()
  private readonly unavailable = new Set<string>()
  private streamReady = new Set<string>()
  private onAppShown?: (id: string, sessionId: string, seq: number, replay: boolean, time?: number) => void
  constructor(onAppShown?: (id: string, sessionId: string, seq: number, replay: boolean, time?: number) => void) { this.onAppShown = onAppShown }
  connecting = true
  /** A reply finished or a question arrived. Replayed history does not count. */
  onAttention?: (id: string, kind: 'approval' | 'question' | 'completed') => void
  /** What is unread in a chat changed, on this device or another. */
  onRead?: (id: string, data: unknown) => void
  private readonly heard = new Map<string, number>()
  /** The calls whose questions wait in each chat. */
  private readonly asked = new Map<string, string>()

  get(id: string) { return this.chats.get(id) }
  /** Whether the Host already reported this message, waiting or in the chat. */
  hasMessage(id: string, messageId: string) {
    const known = this.chats.get(id)?.transcript
    return Boolean(known && [...known.messages, ...known.queue].some(message => message.id === messageId))
  }
  summary(id: string) { return this.summaries.get(id) }
  running() { return [...this.summaries].filter(([, summary]) => summary.generating).map(([id]) => id) }
  isUnavailable(id: string) { return this.unavailable.has(id) }
  cursors() { return Object.fromEntries([...this.chats].map(([id, entry]) => [id, entry.cursor])) }
  subscribe(key: string, listener: () => void) {
    let listeners = this.listeners.get(key)
    if (!listeners) this.listeners.set(key, listeners = new Set())
    listeners.add(listener)
    return () => { listeners.delete(listener); if (!listeners.size) this.listeners.delete(key) }
  }
  subscribeNotices(id: string, listener: (message: string) => void) {
    let listeners = this.noticeListeners.get(id)
    if (!listeners) this.noticeListeners.set(id, listeners = new Set())
    listeners.add(listener)
    return () => { listeners.delete(listener); if (!listeners.size) this.noticeListeners.delete(id) }
  }
  /** Shows a message in the chat, whichever page has it open. */
  notice(id: string, message: string) { this.noticeListeners.get(id)?.forEach(listener => listener(message)) }
  /** Changes what is drawn on one message, before the Host confirms it. */
  mark(id: string, messageId: string, change: ChatMark) {
    const entry = this.chats.get(id)
    if (!entry) return
    const { marks } = entry.transcript
    entry.transcript = { ...entry.transcript, marks: { ...marks, [messageId]: { ...marks?.[messageId], ...change } } }
    this.notify(id)
  }
  private notify(key: string) { this.listeners.get(key)?.forEach(listener => listener()) }
  connection(connecting: boolean) {
    if (connecting) this.streamReady.clear()
    if (this.connecting === connecting) return
    this.connecting = connecting
    this.notify('@connection')
    // The stream repeats questions when it opens again, but not approvals and sign-ins.
    if (!connecting) this.notify('@waiting')
  }
  keep(id: string, entry: CachedTranscript) {
    this.unavailable.delete(id)
    this.chats.delete(id)
    this.chats.set(id, entry)
    if (this.chats.size > maxCachedChats) {
      const oldest = [...this.chats.keys()].find(key => !this.listeners.has(key))
      if (oldest !== undefined) this.chats.delete(oldest)
    }
  }
  delete(id: string) {
    this.chats.delete(id)
    this.summaries.delete(id)
    this.loading.delete(id)
    this.asked.delete(id)
    this.notify('@summaries')
  }
  beginLoad(id: string) { this.loading.set(id, []) }
  cancelLoad(id: string) { this.loading.delete(id) }
  finishLoad(id: string, page: TranscriptPage) {
    const buffered = this.loading.get(id) ?? []
    this.loading.delete(id)
    const entry = cacheTranscript(page)
    if (page.permission) entry.transcript = { ...entry.transcript, permission: page.permission }
    if (page.baseline) updateCachedTranscript(entry, 'assistant-stream-baseline', { baseline: page.baseline })
    // A frame already represented in the snapshot is ignored by its index;
    // durable events already represented in history are ignored by sequence.
    for (const event of buffered) {
      if (event.type === 'assistant-stream-baseline' && page.baseline &&
        (event.data as { baseline: { revision: number } }).baseline.revision < page.baseline.revision) continue
      updateCachedTranscript(entry, event.type, event.data)
    }
    this.keep(id, entry)
    this.notify(id)
    return entry
  }
  receive(event: HostEvent) {
    const { sessionId: id, type, data } = event
    if (type === 'approval.changed' || type === 'waiting.changed' || type === 'sessions.changed') this.notify('@waiting')
    if (!id) {
      if (type === 'schedule/changed') this.notify('@schedule')
      else if (type === 'topics.changed') this.notify('@topics')
      else if (type === 'extensions.changed' || type === 'plugins.state' || type === 'mcp.state') this.notify('@extensions')
      else if (type === 'sessions.changed') this.notify('@sessions')
      return
    }
    if (type === 'chat.read') { this.onRead?.(id, data); return }
    // The chat moved to another topic, perhaps on another device.
    if (type === 'sessions.changed') { this.notify('@sessions'); this.notify('@moved'); return }
    if (type === 'session.unavailable') {
      this.delete(id); this.unavailable.add(id); this.notify(id); this.notify('@sessions'); return
    }
    if (type === 'session.cursor') {
      this.streamReady.add(id)
      const cursor = (data as { cursor: number | null }).cursor
      if (cursor !== null) this.heard.set(id, Math.max(this.heard.get(id) ?? -1, cursor))
    }
    if (type === 'session') {
      const event = data as SessionEvent
      const result = event.data as { status?: string; app?: { id: string } }
      const cursor = this.chats.get(id)?.cursor ?? -1
      const heard = this.heard.get(id) ?? this.chats.get(id)?.cursor
      if (event.type === 'turn/end' && (heard != null ? event.seq > heard : this.streamReady.has(id))) this.onAttention?.(id, 'completed')
      if (heard != null || this.streamReady.has(id)) this.heard.set(id, Math.max(heard ?? -1, event.seq))
      if (this.streamReady.has(id) && event.seq > cursor) {
        const notice = turnEndNotice(event)
        if (notice) this.notice(id, notice)
      }
      if (event.seq > cursor && event.type === 'tool/result' && result.status === 'succeeded' && result.app?.id) this.onAppShown?.(result.app.id, id, event.seq, !this.streamReady.has(id), event.time)
    }
    this.loading.get(id)?.push({ type, data })
    const entry = this.chats.get(id)
    if (entry) { updateCachedTranscript(entry, type, data); this.notify(id) }
    const previous = this.summaries.get(id) ?? { generating: false, pending: null }
    let next = previous
    if (type === 'session.state') next = { ...next, generating: (data as { activeTurn: number | null }).activeTurn !== null }
    if (type === 'session') {
      const event = data as SessionEvent
      if (event.type === 'turn/start' || event.type === 'turn/end') next = { ...next, generating: event.type === 'turn/start' }
      if (event.type === 'user/message' || event.type === 'session/title') this.notify('@sessions')
    }
    if (type === 'questions.state') {
      const questions = (data as { questions?: Transcript['questions'] }).questions ?? []
      next = { ...next, pending: questions.some(question => question.approval) ? 'approval' : questions.length ? 'question' : null }
      // The Host sends this after every save of the chat, mostly with the same questions.
      const calls = questions.map(question => question.callId).join('\n')
      if (calls !== (this.asked.get(id) ?? '')) { this.asked.set(id, calls); this.notify('@waiting') }
    }
    if (next.pending && next.pending !== previous.pending) this.onAttention?.(id, next.pending)
    if (next.generating !== previous.generating || next.pending !== previous.pending) {
      this.summaries.set(id, next)
      this.notify('@summaries')
    }
  }
}

export function cacheTranscript(page: TranscriptPage): CachedTranscript {
  const history = page.events.reduce(applySessionEvent, emptyTranscript())
  return {
    before: page.before,
    cursor: page.throughSeq,
    transcript: { ...history, seenThrough: page.throughSeq ?? -1, queue: page.queue, questions: page.questions ?? [], ...(page.drafts && { waitingDrafts: page.drafts }), ...(page.marks && { marks: page.marks }) },
  }
}

export function updateCachedTranscript(entry: CachedTranscript, kind: string, data: unknown): Transcript {
  if (kind === 'session.cursor') {
    const cursor = (data as { cursor: number | null }).cursor
    if (cursor !== null) entry.cursor = Math.max(entry.cursor ?? -1, cursor)
  }
  if (kind === 'session') entry.cursor = Math.max(entry.cursor ?? -1, (data as SessionEvent).seq)
  entry.transcript = applyStreamEvent(entry.transcript, kind, data)
  return entry.transcript
}

export function prependTranscriptPage(entry: CachedTranscript, page: TranscriptPage) {
  const history = page.events.reduce(applySessionEvent, emptyTranscript())
  const current = entry.transcript
  const ids = new Set(current.messages.map(message => message.id))
  entry.before = page.before
  entry.transcript = {
    ...current,
    messages: [...history.messages.filter(message => !ids.has(message.id)), ...current.messages],
    toolResults: { ...history.toolResults, ...current.toolResults },
    ...(page.marks && { marks: mergeMarks(page.marks, current.marks) }),
  }
}

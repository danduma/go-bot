import type { Topic } from '../tasks/duties.ts'
import { topicsPath } from '../tasks/duties.ts'
import type { AppRequest } from './bridge.ts'

type Listed = { sessionId: string; topic?: string }
type Events = { connecting: boolean; subscribe(key: string, listener: () => void): () => void }

/** What the pages of apps and the message box need to know about topics. The web keeps it in TopicsManager. */
export type PlacesView = {
  topics: Topic[]
  subscribe(listener: () => void): () => void
  snapshot(): number
  active(): Topic[]
  title(slug: string): string
  topicOf(chat: string): string | undefined
  open(chat: string): void
}

/** The account's topics, and the topic of the chat on screen. Apps are shown by them. */
export class Places implements PlacesView {
  topics: Topic[] = []
  /** The slug by chat, and '' for a chat outside topics. */
  private chats = new Map<string, string>()
  private chat = ''
  private read = 0
  private listeners = new Set<() => void>()
  private retry?: ReturnType<typeof setTimeout>
  private stopped = true
  private request: AppRequest
  constructor(request: AppRequest) { this.request = request }
  subscribe = (listener: () => void) => { this.listeners.add(listener); return () => { this.listeners.delete(listener) } }
  private version = 0
  snapshot = () => this.version
  private notify() { this.version++; for (const listener of this.listeners) listener() }
  active() { return this.topics.filter(topic => !topic.archived) }
  title(slug: string) { return this.topics.find(topic => topic.slug === slug)?.title ?? slug }
  /** The chat's topic, '' for none, and undefined until it is known. */
  topicOf(chat: string) { return this.topics.find(topic => topic.sessionId === chat)?.slug ?? this.chats.get(chat) }
  start(events: Events) {
    this.stopped = false
    const again = () => { void this.refresh() }
    const stops = ['@topics', '@moved'].map(key => events.subscribe(key, again))
    // What changed while the stream was away is unknown.
    stops.push(events.subscribe('@connection', () => { if (!events.connecting) again() }))
    again()
    return () => { this.stopped = true; clearTimeout(this.retry); for (const stop of stops) stop() }
  }
  async refresh(wait = 1000) {
    clearTimeout(this.retry)
    const read = ++this.read
    try {
      const { topics } = await this.request<{ topics: Topic[] }>(topicsPath)
      if (read !== this.read) return
      this.topics = topics
      // Any chat may have moved. The one on screen keeps its place until find() has read it again.
      const shown = this.chats.get(this.chat)
      this.chats = new Map(shown === undefined ? [] : [[this.chat, shown]])
      this.notify()
      if (this.chat) await this.find(this.chat, read)
    } catch {
      if (!this.stopped && read === this.read) this.retry = setTimeout(() => void this.refresh(Math.min(wait * 2, 30_000)), wait)
    }
  }
  /** Follows the chat on screen. */
  open(chat: string) {
    if (this.chat === chat) return
    this.chat = chat
    if (!this.stopped && chat && this.topicOf(chat) === undefined) void this.find(chat, this.read).catch(() => this.refresh())
  }
  // Only the list of chats tells the topic of one, a page at a time.
  private async find(chat: string, read: number) {
    if (this.topics.some(topic => topic.sessionId === chat)) return
    const found = new Map<string, string>()
    let cursor = ''
    do {
      const page = await this.request<{ sessions: Listed[]; nextCursor?: string }>('/v1/sessions?limit=100' + (cursor && '&cursor=' + encodeURIComponent(cursor)))
      if (read !== this.read) return
      for (const row of page.sessions) found.set(row.sessionId, row.topic ?? '')
      cursor = page.nextCursor ?? ''
    } while (cursor && !found.has(chat) && this.chat === chat)
    // A chat that was left before it was found is looked up when it is opened again.
    if (!found.has(chat)) { if (cursor) this.chats.delete(chat); else found.set(chat, '') }
    // Added to what is known: another chat may be on screen by now, and be on a page not read here.
    for (const [id, topic] of found) this.chats.set(id, topic)
    this.notify()
  }
}

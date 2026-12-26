import type { SessionRow } from '../api/controller.ts'
import type { PlacesView } from '../apps/places.ts'
import { topicsPath, type Topic } from '../tasks/duties.ts'

type Request = <T>(path: string, options?: RequestInit) => Promise<T>
type Events = { connecting: boolean; onRead?: (chat: string, data: unknown) => void; subscribe(key: string, listener: () => void): () => void }
type Page = { sessions: SessionRow[]; nextCursor?: string }
/** Something learned while a list was on its way. The list is older, so this wins. `row` is absent for a chat that is gone. */
type News<T> = Map<string, { at: number; row?: T }>

const firstPage = 30, nextPage = 100
const json = (method: string, body: unknown): RequestInit => ({ method, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) })
const topicPath = (slug: string) => '/v1/topics/' + encodeURIComponent(slug)
const chatPath = (id: string) => '/v1/sessions/' + encodeURIComponent(id)
// The Host orders its pages the same way, so times that are equal do not shuffle the list.
const newestFirst = (a: SessionRow, b: SessionRow) => b.createdAt.localeCompare(a.createdAt) || (a.sessionId < b.sessionId ? -1 : a.sessionId > b.sessionId ? 1 : 0)

/** The account's topics and chats, and what is unread in them. The Host has the truth; this follows it. */
export class TopicsManager implements PlacesView {
  topics: Topic[] = []
  rows: SessionRow[] = []
  /** The lists could not be read. What was known is still shown. */
  failed = false
  /** Both lists have been read at least once. */
  loaded = false
  private topicsKnown = false
  private cursor = ''
  private counts = new Map<string, number>()
  // A tick for each thing that happens, to tell what is older.
  private tick = 0
  private countNews = new Map<string, number>()
  private rowNews: News<SessionRow> = new Map()
  private topicNews: News<Topic> = new Map()
  private stale = false
  private wanted = 0
  private chat = ''
  private reading?: AbortController
  private stopped = true
  private timer?: ReturnType<typeof setTimeout>
  private retry?: ReturnType<typeof setTimeout>
  private wait = 1000
  private seen = { chat: '', seq: 0 }
  private reported = new Map<string, number>()
  private telling?: ReturnType<typeof setTimeout>
  private version = 0
  private readonly listeners = new Set<() => void>()
  private readonly request: Request
  private readonly pause: number
  /** `pause` is how long it waits for more events before it reads again, and before it counts a chat as read. */
  constructor(request: Request, pause = 200) { this.request = request; this.pause = pause }

  subscribe = (listener: () => void) => { this.listeners.add(listener); return () => { this.listeners.delete(listener) } }
  snapshot = () => this.version
  private changed() { this.version++; for (const listener of this.listeners) listener() }

  active() { return this.topics.filter(topic => !topic.archived) }
  title(slug: string) { return this.topics.find(topic => topic.slug === slug)?.title ?? slug }
  topicOfChat(chat: string) { return this.topics.find(topic => topic.sessionId === chat) }
  /** The chat's topic, '' for none, and undefined until it is known. */
  topicOf(chat: string) {
    const row = this.rows.find(row => row.sessionId === chat)
    return this.topicOfChat(chat)?.slug ?? row?.topic ?? (row || this.loaded && !this.cursor ? '' : undefined)
  }
  titleOf(chat: string) { return this.topicOfChat(chat)?.title ?? this.rows.find(row => row.sessionId === chat)?.title ?? '' }
  get hasMore() { return Boolean(this.cursor) }
  private listed(topic: string) { return this.rows.filter(row => !row.isMain && !row.app && !row.topicChat && (row.topic ?? '') === topic && !this.topicOfChat(row.sessionId)) }
  /** The chats about one thing within a topic, besides its lasting chat. */
  inside(slug: string) { return this.listed(slug) }
  /** The chats that belong to no topic. */
  side() { return this.listed('') }
  /** What is new in a chat. The chat that is being read has nothing new. */
  unread(chat: string) { return this.seen.chat === chat ? 0 : this.counts.get(chat) ?? 0 }
  anyUnread = () => this.hasUnread(() => true)
  /** The chats of apps are opened from the apps, so the web marks them there. */
  chatsUnread = () => this.hasUnread(chat => !this.ofApp(chat))
  appsUnread = () => this.hasUnread(chat => this.ofApp(chat))
  private hasUnread(among: (chat: string) => boolean) { return [...this.counts.keys()].some(chat => this.unread(chat) > 0 && among(chat) && !this.putAway(chat)) }
  private ofApp(chat: string) { return Boolean(this.rows.find(row => row.sessionId === chat)?.app) }
  /** An archived topic and its chats are out of sight. The Host leaves those chats out of its list, but their counts can still be known here. */
  private putAway(chat: string) {
    const own = this.topicOfChat(chat), row = this.rows.find(row => row.sessionId === chat)
    if (own) return own.archived
    return row ? !row.app && this.topics.some(topic => topic.archived && topic.slug === row.topic) : this.loaded && !this.cursor
  }

  start(events: Events) {
    this.stopped = false
    const soon = () => { clearTimeout(this.timer); this.timer = setTimeout(this.refresh, this.pause) }
    const stops = ['@sessions', '@topics', '@moved'].map(key => events.subscribe(key, soon))
    // What changed while the stream was away is unknown, and an answer from before says nothing about it.
    stops.push(events.subscribe('@connection', () => { if (!events.connecting) { this.reading?.abort(); this.reading = undefined; this.refresh() } }))
    events.onRead = this.heard
    this.refresh()
    return () => {
      this.stopped = true; events.onRead = undefined
      for (const timer of [this.timer, this.retry, this.telling]) clearTimeout(timer)
      this.reading?.abort(); this.reading = undefined
      for (const stop of stops) stop()
    }
  }

  // ---- Reading the lists

  refresh = () => { this.stale = true; void this.read() }
  /** Shows one more page of chats. */
  more = () => { if (this.cursor) { this.wanted = this.rows.length + firstPage; void this.read() } }
  /** Follows the chat on screen, which can be on a page that was not read yet. */
  open(chat: string) { this.chat = chat; void this.read() }

  /** A topic shows its chats, or folded, what is unread in them. Only the whole list tells which they are, so with topics it is all read. */
  private incomplete() { return Boolean(this.cursor) && (this.topics.length > 0 || this.rows.length < this.wanted || Boolean(this.chat) && this.topicOf(this.chat) === undefined) }
  /** One reader at a time, so a list can never overtake a newer one. */
  private async read() {
    if (this.stopped || this.reading) return
    const reader = this.reading = new AbortController()
    try {
      while (this.stale || this.incomplete()) {
        if (this.stale) { this.stale = false; await this.readAll(reader.signal) } else await this.readMore(reader.signal)
        if (reader.signal.aborted) return
        this.wait = 1000
      }
    } catch {
      if (reader.signal.aborted) return
      this.failed = true; this.changed()
      clearTimeout(this.retry)
      this.retry = setTimeout(this.refresh, this.wait)
      this.wait = Math.min(this.wait * 2, 30_000)
    } finally { if (this.reading === reader) this.reading = undefined }
  }
  private page(cursor: string, signal: AbortSignal) {
    return this.request<Page>('/v1/sessions?limit=' + (cursor ? nextPage + '&cursor=' + encodeURIComponent(cursor) : firstPage), { signal })
  }
  private async readAll(signal: AbortSignal) {
    const since = this.tick, before = this.rows.length
    const sessions = async () => {
      const rows: SessionRow[] = []
      let cursor = ''
      do {
        const page = await this.page(cursor, signal)
        rows.push(...page.sessions); cursor = page.nextCursor ?? ''
      } while (cursor && rows.length < before && !signal.aborted)
      return { rows, cursor }
    }
    // One list is still of use when the other cannot be read.
    const [topics, chats] = await Promise.allSettled([this.request<{ topics: Topic[] }>(topicsPath, { signal }), sessions()])
    if (signal.aborted) return
    if (topics.status === 'fulfilled') {
      this.topicsKnown = true
      this.topics = merged(topics.value.topics, this.topicNews, since, topic => topic.slug)
      for (const topic of topics.value.topics) this.count(topic.sessionId, topic.unread, since)
    }
    if (chats.status === 'fulfilled') {
      this.cursor = chats.value.cursor
      this.rows = merged(chats.value.rows, this.rowNews, since, row => row.sessionId).sort(newestFirst)
      for (const row of chats.value.rows) this.count(row.sessionId, row.unread, since)
    }
    this.failed = false
    if (topics.status === 'rejected') throw topics.reason
    if (chats.status === 'rejected') throw chats.reason
    this.loaded = this.topicsKnown
    this.changed()
  }
  private async readMore(signal: AbortSignal) {
    const since = this.tick, page = await this.page(this.cursor, signal)
    if (signal.aborted) return
    const known = new Set(this.rows.map(row => row.sessionId))
    this.cursor = page.nextCursor ?? ''
    this.rows = [...this.rows, ...merged(page.sessions, this.rowNews, since, row => row.sessionId, true).filter(row => !known.has(row.sessionId))].sort(newestFirst)
    for (const row of page.sessions) this.count(row.sessionId, row.unread, since)
    this.changed()
  }

  // ---- What is unread

  private count(chat: string, unread: number | undefined, since: number) {
    if ((this.countNews.get(chat) ?? -1) >= since) return
    this.countNews.delete(chat); this.counts.set(chat, unread ?? 0)
  }
  private heard = (chat: string, data: unknown) => {
    this.countNews.set(chat, this.tick++)
    this.counts.set(chat, (data as { unread?: number }).unread ?? 0)
    this.changed()
    this.tell()
  }
  /** The owner looks at the end of this chat, up to the event `seq`. '' when no chat is in view. */
  watch(chat: string, seq: number) {
    const before = this.seen
    this.seen = { chat, seq }
    if (before.chat !== chat) this.changed()
    this.tell()
  }
  // A chat that is only passed by is not read.
  private tell() {
    clearTimeout(this.telling)
    const { chat, seq } = this.seen
    if (this.stopped || !chat || !this.counts.get(chat) || seq <= (this.reported.get(chat) ?? -1)) return
    this.telling = setTimeout(() => void this.report(chat, seq), this.pause)
  }
  private async report(chat: string, seq: number) {
    const since = this.tick
    this.reported.set(chat, seq)
    try {
      const { unread } = await this.request<{ unread: number }>(chatPath(chat) + '/read', json('PUT', { seq }))
      if ((this.countNews.get(chat) ?? -1) >= since) return // An event came later than this answer was made.
      this.countNews.set(chat, this.tick++); this.counts.set(chat, unread); this.changed()
    } catch { if (this.reported.get(chat) === seq) this.reported.delete(chat) } // Tried again when the chat is next looked at.
  }

  // ---- What the owner changes. Errors reach whoever asked.

  private place(id: string, row?: SessionRow) {
    this.rowNews.set(id, { at: this.tick++, row })
    this.rows = [...this.rows.filter(item => item.sessionId !== id), ...row ? [row] : []].sort(newestFirst)
    if (!row) this.counts.delete(id)
    this.changed()
  }
  added(row: SessionRow) { this.place(row.sessionId, row) }
  removed(id: string) { this.place(id) }
  titled(id: string, title: string) { const row = this.rows.find(row => row.sessionId === id); if (row) this.place(id, { ...row, title }) }

  private keep(topic: Topic) {
    const known = this.topics.find(item => item.slug === topic.slug)
    const next = { ...topic, duties: topic.duties ?? known?.duties ?? [] }
    this.topicNews.set(topic.slug, { at: this.tick++, row: next })
    this.topics = known ? this.topics.map(item => item === known ? next : item) : [...this.topics, next]
    this.changed()
    // Archiving hides chats, and bringing back shows them again.
    this.refresh()
    return next
  }
  /** Makes a topic, with a new chat or from one that is there. */
  async create(title: string, sessionId?: string) { return this.keep(await this.request<Topic>('/v1/topics', json('POST', { title, sessionId }))) }
  /** The topic where apps are made. The owner may have put it away or deleted it: it is brought back, or made again. */
  async development() {
    const known = developmentOf(this.topics)
    if (known && !known.archived) return known
    // The list may not have been read yet, so the Host says whether there is one.
    const found = developmentOf((await this.request<{ topics: Topic[] }>(topicsPath)).topics)
    if (!found) return this.create('Development')
    return found.archived ? this.archive(found.slug, false) : found
  }
  async rename(slug: string, title: string) { return this.keep(await this.request<Topic>(topicPath(slug), json('PATCH', { title }))) }
  async archive(slug: string, archived: boolean) { return this.keep(await this.request<Topic>(topicPath(slug), json('PATCH', { archived }))) }
  /** Puts a chat into a topic, or with '' out of its topic. */
  async move(chat: string, topic: string) {
    await this.request(chatPath(chat), json('PATCH', { topic }))
    const row = this.rows.find(row => row.sessionId === chat)
    if (row) this.place(chat, { ...row, topic: topic || undefined })
  }
}

/** The slug stays when the topic is renamed. One that was made again can have another slug, but has the title. */
function developmentOf(topics: Topic[]) {
  const all = topics.filter(topic => topic.slug === 'development' || topic.title.trim().toLowerCase() === 'development')
  return all.find(topic => !topic.archived) ?? all[0]
}

/** A list from the Host, corrected by what was learned after it was asked for. */
function merged<T>(list: T[], news: News<T>, since: number, id: (row: T) => string, part = false): T[] {
  const rows = new Map(list.map(row => [id(row), row]))
  for (const [key, { at, row }] of news) {
    if (at < since) { if (!part) news.delete(key) }
    else if (!row) rows.delete(key)
    else if (!part || rows.has(key)) rows.set(key, row)
  }
  return [...rows.values()]
}

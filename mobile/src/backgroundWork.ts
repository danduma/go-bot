import { plainText } from '../../frontend/src/chat/plainText.ts'
import type { WaitingItem } from '../../frontend/src/agents/waiting'
import { chatNotice, signInNotice } from './agents/notices.ts'
import type { SessionSummary } from '../../frontend/src/chat/transcriptCache'

export type TurnNotifier = {
  working(title: string, text: string): boolean
  show(key: string, title: string, text: string): void
  clear(): void
  takeOpened(): string | null
  watch?(server: string, account: string, token: string): void
  noticed?(seq: number): void
  stopWatching?(): void
}
type Chats = {
  running(): string[]
  summary(id: string): SessionSummary | undefined
  subscribe(key: string, listener: () => void): () => void
}
type Options = {
  notifier?: TurnNotifier
  chats: Chats
  connection: { start(): void; stop(): void }
  /** What waits for the owner in any chat. */
  waiting?: { get(): { items: WaitingItem[] }; subscribe(listener: () => void): () => void }
  chatReply(id: string): string
  /** What the user calls the assistant. */
  name(): string
  text: { working: string; ready: string; waiting: string; signIn?: string }
}

// A turn starts soon after the server accepts its message.
const startLimit = 60_000

// Keeps the live connection open in the background only while something the
// user started is still running, then reports the result once.
export class BackgroundWork {
  private away = false
  // Work can finish before Android has started the service that waits for it.
  private working = false
  private chats = new Set<string>()
  // Messages on their way whose turn has not been seen to start.
  private sent = new Map<string, { timer?: ReturnType<typeof setTimeout> }>()
  private asked = new Set<string>()
  // What was already waiting when the app was left, or has been announced since.
  private told = new Set<string>()
  private release?: () => void
  private unsubscribe: (() => void)[]
  private readonly options: Options
  constructor(options: Options) {
    this.options = options
    this.unsubscribe = [options.chats.subscribe('@summaries', () => this.checkChats()), options.waiting?.subscribe(() => this.checkWaiting()) ?? (() => {})]
  }

  /** Resolves when the Android service may end. */
  finished() { return this.working ? new Promise<void>(resolve => { const previous = this.release; this.release = () => { previous?.(); resolve() } }) : Promise.resolve() }

  /** Follows a message until its turn starts. Call the result when the send ends. */
  sending(id: string) {
    if (this.options.chats.running().includes(id)) return () => {}
    this.forget(id)
    const item: { timer?: ReturnType<typeof setTimeout> } = {}
    this.sent.set(id, item)
    // A send that failed or never started a turn has no reply to announce.
    const drop = () => { if (this.sent.get(id) === item) { this.sent.delete(id); this.chats.delete(id); this.settle() } }
    return (accepted: boolean) => {
      if (this.sent.get(id) !== item) return
      if (accepted) item.timer = setTimeout(drop, startLimit)
      else drop()
    }
  }
  private forget(id: string) { clearTimeout(this.sent.get(id)?.timer); this.sent.delete(id) }

  leave() {
    if (this.away) return
    this.away = true
    this.chats = new Set([...this.options.chats.running(), ...this.sent.keys()])
    this.asked.clear()
    this.told = new Set(this.options.waiting?.get().items.map(item => item.key))
    const { notifier, text } = this.options
    if (!this.chats.size || !notifier?.working(this.options.name(), text.working)) { this.rest(); return }
    this.working = true
  }

  enter() {
    this.away = false
    this.options.notifier?.clear()
    this.end()
    this.options.connection.start()
  }

  dispose() {
    this.away = false
    for (const id of this.sent.keys()) this.forget(id)
    this.unsubscribe.forEach(stop => stop())
    this.end()
    this.options.connection.stop()
  }

  private checkChats() {
    const { chats, notifier, chatReply, text } = this.options
    const running = new Set(chats.running())
    for (const id of running) this.forget(id)
    if (!this.away) return
    for (const id of new Set([...running, ...this.chats])) {
      if (chats.summary(id)?.pending) {
        if (!this.asked.has(id)) { this.asked.add(id); notifier?.show(chatNotice(id), this.options.name(), text.waiting) }
      } else this.asked.delete(id)
    }
    for (const id of this.chats) if (!running.has(id) && !this.sent.has(id)) notifier?.show(chatNotice(id), this.options.name(), plainText(chatReply(id)) || text.ready)
    this.chats = new Set([...running, ...[...this.chats].filter(id => this.sent.has(id))])
    this.settle()
  }

  private checkWaiting() {
    if (!this.away) return
    const { waiting, chats, notifier, name, text } = this.options
    for (const item of waiting?.get().items ?? []) {
      if (this.told.has(item.key)) continue
      this.told.add(item.key)
      if (item.signIn) notifier?.show(signInNotice(item.signIn), name(), (text.signIn ?? text.waiting) + ': ' + item.title)
      // A question of a chat that the stream reported first is announced already.
      else if (!chats.summary(item.chat)?.pending || !this.asked.has(item.chat)) { this.asked.add(item.chat); notifier?.show(chatNotice(item.chat), name(), text.waiting) }
    }
  }

  private settle() { if (this.away && !this.chats.size) this.rest() }
  private rest() { this.options.connection.stop(); this.end() }
  private end() { this.working = false; const release = this.release; this.release = undefined; release?.() }
}

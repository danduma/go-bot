import { plainText } from '../../frontend/src/chat/plainText.ts'
import type { SessionSummary } from '../../frontend/src/chat/transcriptCache'
import type { TeamEvent, TeamView } from '../../frontend/src/team/types'

export type TurnNotifier = {
  working(title: string, text: string): boolean
  show(key: string, title: string, text: string): void
  clear(): void
  takeOpened(): string | null
  watch?(server: string, account: string): void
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
  loadTeam(id: string): Promise<Pick<TeamView, 'runs' | 'bots'>>
  chatReply(id: string): string
  teamReply(teamId: string, conversationId: string, botId: string): Promise<string>
  text: { working: string; ready: string; waiting: string }
}

// A turn starts soon after the server accepts its message.
const startLimit = 60_000

const ended = ['completed', 'failed', 'cancelled']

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
  private touched = new Set<string>()
  private teams = new Map<string, Map<string, string>>()
  private loading = new Map<string, boolean>()
  private release?: () => void
  private unsubscribe: () => void
  private readonly options: Options
  constructor(options: Options) {
    this.options = options
    this.unsubscribe = options.chats.subscribe('@summaries', () => this.checkChats())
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
  touch(team: string) { if (!this.away) this.touched.add(team) }
  private forget(id: string) { clearTimeout(this.sent.get(id)?.timer); this.sent.delete(id) }

  leave() {
    if (this.away) return
    this.away = true
    this.chats = new Set([...this.options.chats.running(), ...this.sent.keys()])
    this.asked.clear()
    this.teams = new Map([...this.touched].map(id => [id, new Map()]))
    this.touched.clear()
    const { notifier, text } = this.options
    if (!this.chats.size && !this.teams.size || !notifier?.working('Go Bot', text.working)) { this.rest(); return }
    this.working = true
    for (const id of this.teams.keys()) void this.checkTeam(id, true)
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
    this.unsubscribe()
    this.end()
    this.options.connection.stop()
  }

  team(event: TeamEvent) {
    if (!event.teamId) return
    if (event.type === 'deleted') { this.touched.delete(event.teamId); this.teams.delete(event.teamId); this.settle(); return }
    if (event.type !== 'changed' && event.type !== 'live') return
    if (!this.away) this.touched.add(event.teamId)
    else if (event.type === 'changed') void this.checkTeam(event.teamId, false)
  }

  private checkChats() {
    const { chats, notifier, chatReply, text } = this.options
    const running = new Set(chats.running())
    for (const id of running) this.forget(id)
    if (!this.away) return
    for (const id of new Set([...running, ...this.chats])) {
      if (chats.summary(id)?.pending) {
        if (!this.asked.has(id)) { this.asked.add(id); notifier?.show('chat:' + id, 'Go Bot', text.waiting) }
      } else this.asked.delete(id)
    }
    for (const id of this.chats) if (!running.has(id) && !this.sent.has(id)) notifier?.show('chat:' + id, 'Go Bot', plainText(chatReply(id)) || text.ready)
    this.chats = new Set([...running, ...[...this.chats].filter(id => this.sent.has(id))])
    this.settle()
  }

  // Events can arrive faster than the team loads, so at most one reload waits.
  private async checkTeam(id: string, first: boolean) {
    if (this.loading.has(id)) { this.loading.set(id, true); return }
    this.loading.set(id, false)
    try {
      do {
        this.loading.set(id, false)
        const view = await this.options.loadTeam(id)
        if (!this.away) return
        const before = this.teams.get(id) ?? new Map<string, string>()
        const after = new Map<string, string>()
        for (const run of view.runs) {
          const known = before.get(run.id)
          if (run.supersededBy) continue
          if (!ended.includes(run.status)) after.set(run.id, run.status)
          const name = view.bots.find(bot => bot.id === run.botId)?.name ?? 'Go Bot'
          const key = 'team:' + id
          if (run.status === 'waiting_input' && known !== 'waiting_input') this.options.notifier?.show(key, name, this.options.text.waiting)
          if (known && ['completed', 'failed'].includes(run.status) && !first) {
            const reply = run.status === 'completed' ? await this.options.teamReply(id, run.conversationId, run.botId).catch(() => '') : run.failure?.message ?? run.error ?? ''
            if (!this.away) return
            this.options.notifier?.show(key, name, plainText(reply) || this.options.text.ready)
          }
        }
        if (after.size) this.teams.set(id, after)
        else this.teams.delete(id)
        first = false
      } while (this.loading.get(id))
    } catch { this.teams.delete(id) }
    finally { this.loading.delete(id); this.settle() }
  }

  private settle() { if (this.away && !this.chats.size && !this.teams.size && !this.loading.size) this.rest() }
  private rest() { this.options.connection.stop(); this.end() }
  private end() { this.working = false; const release = this.release; this.release = undefined; release?.() }
}

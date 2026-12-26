import type { HostEvent, TranscriptCache } from './transcriptCache.ts'

export type HostStreamReader = (
  cursors: Record<string, number | null>, signal: AbortSignal,
  onOpen: () => void, onEvent: (kind: string, data: unknown) => void,
  /** Call for any traffic, including heartbeats. */
  onTraffic: () => void,
) => Promise<void>

// The server sends a heartbeat every 15 seconds, so a quiet stream is a lost one.
const silence = 45_000
const suspicious = 20_000

/** Follows what the stream says about apps, and when it could have missed something. */
export type AppEvents = { connection(live: boolean): void; changed(data: unknown): void; approvalsChanged?(): void }

/** Follows what the stream says about the coding agents. */
export type AgentEvents = { connection(live: boolean): void; received(type: string, data: unknown): void }

// One owner per signed-in workspace. Session switches never start a reader.
export class HostConnection {
  private controller?: AbortController
  private timer?: ReturnType<typeof setTimeout>
  private stopped = true
  private wait = 500
  private idle?: ReturnType<typeof setTimeout>
  private heard = 0
  private cache: TranscriptCache
  private read: HostStreamReader
  private pluginEvent?: (data: unknown) => void
  private apps?: AppEvents
  private agents?: AgentEvents
  constructor(cache: TranscriptCache, read: HostStreamReader, pluginEvent?: (data: unknown) => void, apps?: AppEvents, agents?: AgentEvents) {
    this.pluginEvent = pluginEvent; this.apps = apps; this.agents = agents
    this.cache = cache; this.read = read
  }
  start() {
    if (!this.stopped) { this.check(); return }
    this.stopped = false
    void this.follow()
  }
  /** Reconnects now. Cursors continue every chat where it was. */
  restart() {
    if (this.stopped) return
    clearTimeout(this.timer); clearTimeout(this.idle)
    this.controller?.abort()
    this.wait = 500
    void this.follow()
  }
  /** Use when the device wakes up or changes network. */
  check() { if (Date.now() - this.heard > suspicious) this.restart() }
  private traffic() {
    this.heard = Date.now()
    clearTimeout(this.idle)
    this.idle = setTimeout(() => this.restart(), silence)
  }
  stop() {
    this.stopped = true
    clearTimeout(this.timer); clearTimeout(this.idle)
    this.controller?.abort()
    this.connection(true)
  }
  private connection(connecting: boolean) {
    this.cache.connection(connecting)
    this.apps?.connection(!connecting)
    this.agents?.connection(!connecting)
  }
  private async follow() {
    if (this.stopped) return
    const controller = new AbortController()
    this.controller = controller
    this.connection(true)
    this.traffic()
    try {
      await this.read(this.cache.cursors(), controller.signal, () => {
        if (controller.signal.aborted) return
        this.wait = 500
        this.connection(false)
        this.cache.receive({ type: 'sessions.changed', data: {} })
      }, (kind, data) => {
        if (!controller.signal.aborted && kind === 'host') {
          if ((data as HostEvent).type === 'plugin.event') this.pluginEvent?.((data as HostEvent).data)
          else if ((data as HostEvent).type === 'apps.changed') this.apps?.changed((data as HostEvent).data)
          else if ((data as HostEvent).type.startsWith('agent.')) this.agents?.received((data as HostEvent).type, (data as HostEvent).data)
          else {
            if ((data as HostEvent).type === 'waiting.changed') this.apps?.approvalsChanged?.()
            this.cache.receive(data as HostEvent)
          }
        }
      }, () => { if (!controller.signal.aborted) this.traffic() })
    } catch {
      // HTTP reads and mutations surface actionable errors. This connection
      // retries without resending any user message or approval decision.
    } finally {
      if (!controller.signal.aborted && !this.stopped) {
        clearTimeout(this.idle)
        this.connection(true)
        this.timer = setTimeout(() => void this.follow(), this.wait)
        this.wait = Math.min(this.wait * 2, 5000)
      }
    }
  }
}

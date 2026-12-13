import type { TeamEvent, TeamWatch } from './types.ts'

type Listener = (event: TeamEvent) => void
type Live = { teamId: string; conversationId?: string; text: string; reasoning: string; tool: string }

// Account-owned projection of the existing Host SSE. This cache has no network
// connection: page listeners can come and go while account events keep arriving.
export class TeamEventCache {
  private listeners = new Map<string, Set<Listener>>()
  private live = new Map<string, Live>()

  receive(value: unknown) {
    if (!value || typeof value !== 'object') return
    const event = value as TeamEvent
    if (event.type === 'resync') {
      this.live.clear()
      for (const callbacks of this.listeners.values()) for (const callback of callbacks) callback(event)
      return
    }
    if (event.type === 'presentation' && !event.teamId) {
      for (const callbacks of this.listeners.values()) for (const callback of callbacks) callback(event)
      return
    }
    if (!event.teamId) return
    if(event.type==='deleted')for(const [id,cached]of this.live)if(cached.teamId===event.teamId)this.live.delete(id)
    if (event.type === 'live' && event.runId && event.live) {
      const cached = this.live.get(event.runId) ?? { teamId: event.teamId, conversationId: event.conversationId, text: '', reasoning: '', tool: '' }
      if (event.live.type === 'text.delta') cached.text = (cached.text + (event.live.text ?? '')).slice(-100_000)
      if (event.live.type === 'reasoning.delta') cached.reasoning = (cached.reasoning + (event.live.text ?? '')).slice(-50_000)
      if (event.live.type === 'tool.started') cached.tool = event.live.label ?? ''
      this.live.delete(event.runId)
      this.live.set(event.runId, cached)
      if (this.live.size > 32) this.live.delete(this.live.keys().next().value!)
    }
    for (const key of [event.teamId, '']) for (const callback of this.listeners.get(key) ?? []) callback(event)
  }

  readonly watch: TeamWatch = (id, signal, callback) => new Promise<void>(resolve => {
    if (signal.aborted) { resolve(); return }
    const callbacks = this.listeners.get(id) ?? new Set<Listener>()
    this.listeners.set(id, callbacks)
    callbacks.add(callback)
    const stop = () => {
      signal.removeEventListener('abort', stop)
      callbacks.delete(callback)
      if (!callbacks.size) this.listeners.delete(id)
      resolve()
    }
    signal.addEventListener('abort', stop, { once: true })
    callback({ type: 'resync', teamId: id })
    for (const [runId, cached] of this.live) {
      if (cached.teamId !== id) continue
      const common = { type: 'live' as const, teamId: id, runId, conversationId: cached.conversationId }
      if (cached.text) callback({ ...common, live: { type: 'text.delta', text: cached.text } })
      if (cached.reasoning) callback({ ...common, live: { type: 'reasoning.delta', text: cached.reasoning } })
      if (cached.tool) callback({ ...common, live: { type: 'tool.started', label: cached.tool } })
    }
  })
}

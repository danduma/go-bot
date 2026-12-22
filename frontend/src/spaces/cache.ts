import type { SpaceMediaTransport } from './media.ts'
import { marketPath, type MarketView } from './market.ts'
import { spacePath, type SpaceRequest, type SpaceRow } from './bridge.ts'

export type SpaceData = { revision?: number; value: Record<string, unknown>; updatedAt: string }
export type SpaceView = { space: SpaceRow; html: string; data: SpaceData; state: Record<string, unknown> }
export type StoredSpace = { view: SpaceView; shows: Record<string, number>; fetchedAt?: number; packageId?: string }
export type SpaceStorage = { read(id: string): Promise<StoredSpace | undefined>; write(id: string, value: StoredSpace): Promise<void>; remove(id: string): Promise<void> }
export type CachedSpace = { view?: SpaceView; loading: boolean; error: boolean; generation: number }

// One cache per account. Rendering history only ensures missing entries; only
// a new showspace event or explicit navigation requests a refresh.
export class SpaceCache {
  private deleted = new Set<string>()
  private entries = new Map<string, CachedSpace>()
  private shows = new Map<string, Record<string, number>>()
  private listeners = new Map<string, Set<() => void>>()
  private hydration = new Map<string, Promise<void>>()
  private flights = new Map<string, Promise<SpaceView>>()
  private fetchedAt = new Map<string, number>()
  private startedAt = new Map<string, number>()
  private dirty = new Set<string>()
  // The market package each cached page was read from.
  private packages = new Map<string, string>()
  private replacing = new Set<string>()
  private saves = new Map<string, Promise<void>>()
  private network: SpaceRequest
  private storage: SpaceStorage
  readonly media?: SpaceMediaTransport
  constructor(network: SpaceRequest, storage: SpaceStorage, media?: SpaceMediaTransport) { this.network = network; this.storage = storage; this.media = media }
  isDeleted(id: string) { return this.deleted.has(id) }
  async deleteSpace(id: string) {
    await this.network(spacePath(id), { method: 'DELETE' })
    await this.forget(id)
  }
  private async forget(id: string) {
    if (this.deleted.has(id)) return
    this.deleted.add(id)
    this.dirty.delete(id); this.shows.delete(id); this.fetchedAt.delete(id); this.startedAt.delete(id)
    this.set(id, { view: undefined, loading: false, error: true, generation: this.get(id).generation + 1 })
    this.listeners.get('@spaces')?.forEach(fn => fn())
    // Serialize removal after pending saves; in-flight hydration/loads check the
    // tombstone before publishing or persisting a response.
    await (this.saves.get(id) ?? Promise.resolve())
    void this.media?.remove?.(id).catch(() => {})
    await this.storage.remove(id).catch(() => {})
  }
  private checkAlive(id: string) { if (this.deleted.has(id)) throw Error('Space unavailable.') }
  get(id: string): CachedSpace {
    let entry = this.entries.get(id)
    if (!entry) { entry = { loading: false, error: false, generation: 0 }; this.entries.set(id, entry) }
    return entry
  }
  subscribe(id: string, fn: () => void) {
    let set = this.listeners.get(id)
    if (!set) this.listeners.set(id, set = new Set())
    set.add(fn)
    return () => { set.delete(fn); if (!set.size) this.listeners.delete(id) }
  }
  private set(id: string, changes: Partial<CachedSpace>) {
    this.entries.set(id, { ...this.get(id), ...changes })
    this.listeners.get(id)?.forEach(fn => fn())
  }
  private hydrate(id: string) {
    let load = this.hydration.get(id)
    if (!load) {
      load = this.storage.read(id).then(saved => {
        if (!this.deleted.has(id) && saved?.view?.space.id === id) {
          this.shows.set(id, saved.shows ?? {})
          this.fetchedAt.set(id, saved.fetchedAt ?? 0)
          if (saved.packageId) this.packages.set(id, saved.packageId)
          this.set(id, { view: saved.view })
        }
      }).catch(() => {})
      this.hydration.set(id, load)
    }
    return load
  }
  private persist(id: string) {
    const view = this.get(id).view
    if (!view || this.deleted.has(id)) return
    const saved: StoredSpace = { view, shows: { ...this.shows.get(id) }, fetchedAt: this.fetchedAt.get(id), packageId: this.packages.get(id) }
    const previous = this.saves.get(id) ?? Promise.resolve()
    const next = previous.then(() => this.storage.write(id, saved)).catch(() => {})
    this.saves.set(id, next)
    void next.then(() => { if (this.saves.get(id) === next) this.saves.delete(id) })
  }
  async ensure(id: string): Promise<SpaceView> {
    await this.hydrate(id)
    this.checkAlive(id)
    return this.get(id).view ?? this.refresh(id)
  }
  async refresh(id: string): Promise<SpaceView> {
    await this.hydrate(id)
    this.checkAlive(id)
    const existing = this.flights.get(id)
    if (existing) return existing
    this.startedAt.set(id, Date.now())
    this.set(id, { loading: true, error: false })
    const flight = (async () => {
      try {
        let view: SpaceView
        do {
          this.dirty.delete(id)
          view = await this.network<SpaceView>(spacePath(id) + '/view')
          this.checkAlive(id)
          if (view.space.id !== id) throw Error('Unexpected Space')
          const previous = this.get(id)
          const changed = JSON.stringify(previous.view) !== JSON.stringify(view)
          this.fetchedAt.set(id, Date.now())
          this.set(id, { view, error: false, generation: previous.generation + (changed ? 1 : 0) })
        } while (this.dirty.has(id))
        this.persist(id)
        return view!
      } catch (error) {
        if ((error as { status?: number })?.status === 404) await this.forget(id)
        this.set(id, { error: true })
        throw error
      } finally { this.flights.delete(id); this.set(id, { loading: false }) }
    })()
    this.flights.set(id, flight)
    return flight
  }
  async shown(id: string, sessionId: string, seq: number, replay = false, time?: number) {
    await this.hydrate(id)
    this.checkAlive(id)
    const shows = this.shows.get(id) ?? {}
    if (seq <= (shows[sessionId] ?? -1)) return
    this.shows.set(id, { ...shows, [sessionId]: seq })
    if (replay && this.get(id).view && (time === undefined || time <= (this.fetchedAt.get(id) ?? 0))) {
      this.persist(id)
      return
    }
    if (this.flights.has(id) && (!replay || time !== undefined && time > (this.startedAt.get(id) ?? 0))) this.dirty.add(id)
    await this.refresh(id)
  }
  /** Reads each Space again whose app was replaced since its page was cached. */
  async installed(installations: MarketView['installations']) {
    await Promise.all(Object.values(installations).map(async ({ spaceId: id, packageId }) => {
      if (this.replacing.has(id)) return
      this.replacing.add(id)
      try {
        await this.hydrate(id)
        if (this.packages.get(id) === packageId || this.deleted.has(id)) return
        if (this.get(id).view || this.flights.has(id)) {
          // A page that is already on its way may still be the old one.
          if (this.flights.has(id)) this.dirty.add(id)
          await this.refresh(id)
        }
        this.packages.set(id, packageId)
        this.persist(id)
      } catch { /* The next market view tries again. */ } finally { this.replacing.delete(id) }
    }))
  }
  /** Waits for an update to finish, also after its market page was closed. */
  async followUpdate(publicId: string, wait = () => new Promise<void>(resolve => setTimeout(resolve, 3000))) {
    for (let failures = 0; failures < 20;) {
      await wait()
      try {
        const view = await this.network<MarketView>(marketPath)
        failures = 0
        await this.installed(view.installations)
        const operation = view.operations[publicId]
        if (!operation || operation.state === 'failed') return
      } catch { failures++ }
    }
  }
  // Bridge reads use the same data as the interface, and successful writes feed
  // it back into the cache without remounting the active editor on every save.
  request: SpaceRequest = async <T>(path: string, options?: RequestInit): Promise<T> => {
    const match = /^\/v1\/spaces\/([^/]+)\/(data|state)$/.exec(path)
    const method = options?.method ?? 'GET'
    const result = await this.network<T>(path, options)
    if (match) {
      const id = decodeURIComponent(match[1]), entry = this.get(id)
      if (entry.view && match[2] === 'data' && (method === 'PUT' || method === 'GET')) {
        this.set(id, { view: { ...entry.view, data: result as SpaceData } }); this.persist(id)
      } else if (entry.view && match[2] === 'state' && method === 'GET' && JSON.stringify(entry.view.state) !== JSON.stringify(result)) {
        this.set(id, { view: { ...entry.view, state: result as Record<string, unknown> } }); this.persist(id)
      }
    }
    return result
  }
  pageRequest(id: string): SpaceRequest {
    let initialDataRead = true
    return async <T>(path: string, options?: RequestInit): Promise<T> => {
      if (path === spacePath(id) + '/data' && (options?.method ?? 'GET') === 'GET' && initialDataRead) {
        initialDataRead = false
        return (await this.ensure(id)).data as T
      }
      return this.request<T>(path, options)
    }
  }
  previewRequest: SpaceRequest = async <T>(path: string): Promise<T> => {
    const match = /^\/v1\/spaces\/([^/]+)\/(data|state)$/.exec(path)
    if (!match) throw Error('Read-only preview')
    const view = await this.ensure(decodeURIComponent(match[1]))
    return (match[2] === 'data' ? view.data : view.state) as T
  }
}

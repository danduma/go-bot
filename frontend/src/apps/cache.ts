import type { AppMediaTransport } from './media.ts'
import { marketPath, type MarketView } from './market.ts'
import { appPath, type AppRequest, type AppRow } from './bridge.ts'

export type AppData = { revision?: number; value: Record<string, unknown>; updatedAt: string }
export type AppView = { app: AppRow; html: string; data: AppData }
export type StoredApp = { view: AppView; shows: Record<string, number>; fetchedAt?: number; packageId?: string }
export type AppStorage = { read(id: string): Promise<StoredApp | undefined>; write(id: string, value: StoredApp): Promise<void>; remove(id: string): Promise<void> }
export type CachedApp = { view?: AppView; loading: boolean; error: boolean; generation: number }
/** What a page learns about itself: a new sequence means that its saved data changed. */
export type AppState = { sequence: string; dataUpdatedAt: string }
export type AppList = { rows?: AppRow[]; error: boolean }
/** `apps.changed` on the Host stream. Without an app it asks for the whole list to be read again. */
export type AppsChanged = { app?: string; build?: string; position?: number; deleted?: boolean }

const position = (view: AppView) => view.data.revision ?? 0
const appState = (view: AppView): AppState => ({ sequence: (view.app.build ?? '') + ':' + position(view), dataUpdatedAt: view.data.updatedAt })
const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b)

// One cache per account. The Host stream announces the build and data position
// of each app, so a stored page that still matches is shown without a request.
export class AppCache {
  private deleted = new Set<string>()
  private entries = new Map<string, CachedApp>()
  private shows = new Map<string, Record<string, number>>()
  private listeners = new Map<string, Set<() => void>>()
  private hydration = new Map<string, Promise<void>>()
  private flights = new Map<string, Promise<AppView>>()
  private fetchedAt = new Map<string, number>()
  private startedAt = new Map<string, number>()
  private dirty = new Set<string>()
  // The market package each cached page was read from.
  private packages = new Map<string, string>()
  private replacing = new Set<string>()
  private saves = new Map<string, Promise<void>>()
  // The build and data position that the Host reported last.
  private announced = new Map<string, { build?: string; position: number }>()
  private recheck = new Set<string>()
  private reads = new Map<string, Promise<void>>()
  private readAgain = new Set<string>()
  // Data positions saved from this device.
  private wrote = new Map<string, number>()
  private open = new Map<string, number>()
  private live = false
  // The list was read during this connection, so `announced` is complete.
  private synced = false
  private listing?: Promise<AppRow[]>
  private listStale = false
  private retry?: ReturnType<typeof setTimeout>
  list: AppList = { error: false }
  private network: AppRequest
  private storage: AppStorage
  readonly media?: AppMediaTransport
  constructor(network: AppRequest, storage: AppStorage, media?: AppMediaTransport) { this.network = network; this.storage = storage; this.media = media }
  isDeleted(id: string) { return this.deleted.has(id) }
  async deleteApp(id: string) {
    await this.network(appPath(id), { method: 'DELETE' })
    await this.forget(id)
  }
  private async forget(id: string) {
    if (this.deleted.has(id)) return
    this.deleted.add(id)
    this.dirty.delete(id); this.shows.delete(id); this.fetchedAt.delete(id); this.startedAt.delete(id)
    this.announced.delete(id); this.wrote.delete(id)
    this.set(id, { view: undefined, loading: false, error: true, generation: this.get(id).generation + 1 })
    this.setList({ ...this.list, rows: this.list.rows?.filter(row => row.id !== id) })
    // Serialize removal after pending saves; in-flight hydration/loads check the
    // tombstone before publishing or persisting a response.
    await (this.saves.get(id) ?? Promise.resolve())
    void this.media?.remove?.(id).catch(() => {})
    await this.storage.remove(id).catch(() => {})
  }
  private checkAlive(id: string) { if (this.deleted.has(id)) throw Error('App unavailable.') }
  get(id: string): CachedApp {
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
  private set(id: string, changes: Partial<CachedApp>) {
    this.entries.set(id, { ...this.get(id), ...changes })
    this.listeners.get(id)?.forEach(fn => fn())
  }
  private setList(list: AppList) {
    this.list = list
    this.listeners.get('@apps')?.forEach(fn => fn())
  }
  /** Reads the list. `again` also covers changes made since a read already on its way. */
  apps(again = false): Promise<AppRow[]> {
    if (this.listing) { if (again) this.listStale = true; return this.listing }
    return this.listing = (async () => {
      try {
        let rows: AppRow[]
        do { this.listStale = false; rows = await this.network<AppRow[]>('/v1/apps') } while (this.listStale)
        rows = rows.filter(row => !this.deleted.has(row.id))
        this.learn(rows)
        return rows
      } catch (error) {
        this.setList({ ...this.list, error: true })
        throw error
      } finally { this.listing = undefined }
    })()
  }
  private learn(rows: AppRow[]) {
    this.announced = new Map(rows.map(row => [row.id, { build: row.build, position: row.position ?? 0 }]))
    this.synced = this.live
    if (this.list.error || !same(this.list.rows, rows)) this.setList({ rows, error: false })
    for (const row of rows) this.describe(row)
    for (const id of this.entries.keys()) void this.sync(id).catch(() => {})
  }
  // A page keeps the build it was read from, whatever the list says by now.
  private describe(row: AppRow) {
    const view = this.get(row.id).view
    if (!view) return
    const app = { ...row, build: view.app.build, published: view.app.published }
    if (!same(view.app, app)) { this.set(row.id, { view: { ...view, app } }); this.persist(row.id) }
  }
  // Nothing else asks for the list, so a failed read is repeated until it succeeds.
  private readList(wait = 1000) {
    clearTimeout(this.retry)
    this.apps(true).catch(() => {
      clearTimeout(this.retry)
      if (this.live) this.retry = setTimeout(() => this.readList(Math.min(wait * 2, 30_000)), wait)
    })
  }
  /** The Host stream opened or was lost. What it announced in between is unknown. */
  connection(live: boolean) {
    this.live = live; this.synced = false
    clearTimeout(this.retry)
    if (live) this.readList()
  }
  /** Follows `apps.changed` from the Host stream. */
  changed(data: unknown) {
    const { app: id, build, position = 0, deleted } = data as AppsChanged
    if (!id) { this.readList(); return }
    if (deleted) { this.listStale = true; void this.forget(id); return }
    const before = this.announced.get(id)
    this.announced.set(id, { build, position })
    // A list already on its way may still hold the older position.
    if (this.listing) this.listStale = true
    // Saved data alone changes nothing that the list shows.
    if (!before || before.build !== build || before.position === position) this.readList()
    void this.sync(id).catch(() => {})
  }
  /** Reads what differs from the Host's announcement: a new build, or only its data. */
  private async sync(id: string, opening = false): Promise<void> {
    const view = this.get(id).view, host = this.announced.get(id)
    if (!view || this.deleted.has(id)) return
    if (this.flights.has(id)) { this.recheck.add(id); return }
    // Gone from the list: the Host confirms that it was deleted.
    if (!host) { if (this.list.rows) await this.refresh(id); return }
    // An open page is not interrupted, and keeps loading files of its own build.
    if (host.build !== view.app.build && (opening || !this.open.has(id))) await this.refresh(id)
    else if (host.position !== position(view)) await this.readData(id)
  }
  private matches(id: string, view: AppView) {
    const host = this.announced.get(id)
    return !host || host.build === view.app.build && host.position === position(view)
  }
  private readData(id: string) {
    const running = this.reads.get(id)
    if (running) { this.readAgain.add(id); return running }
    const read = (async () => {
      try {
        do {
          this.readAgain.delete(id)
          this.keepData(id, await this.network<AppData>(appPath(id) + '/data'))
        } while (this.readAgain.has(id) && this.announced.get(id)?.position !== (this.get(id).view?.data.revision ?? 0))
      } catch (error) {
        if ((error as { status?: number })?.status === 404) await this.forget(id)
        throw error
      } finally { this.reads.delete(id); this.readAgain.delete(id) }
    })()
    this.reads.set(id, read)
    return read
  }
  private keepData(id: string, data: AppData) {
    const view = this.get(id).view, revision = data.revision ?? 0
    // An answer that was overtaken by a save must not bring the older data back.
    if (!view || this.deleted.has(id) || revision < position(view) && revision !== this.announced.get(id)?.position) return
    this.set(id, { view: { ...view, data } }); this.persist(id)
  }
  /** Opens an app by choice: with its newest build, and without a request if that is stored. */
  async visit(id: string) {
    await this.hydrate(id)
    this.checkAlive(id)
    if (!this.get(id).view) { await this.refresh(id); return }
    if (!this.synced) await this.apps().catch(() => {})
    await this.sync(id, true)
  }
  /** Marks a page as open until the returned function is called. A newer build waits that long. */
  hold(id: string) {
    this.open.set(id, (this.open.get(id) ?? 0) + 1)
    return () => {
      const left = (this.open.get(id) ?? 1) - 1
      if (left) { this.open.set(id, left); return }
      this.open.delete(id)
      void this.sync(id).catch(() => {})
    }
  }
  /** Tells an open page about data saved elsewhere. Its own saves are no news to it. */
  watchState(id: string, tell: (state: AppState) => void) {
    const current = () => { const view = this.get(id).view; return view && appState(view) }
    let last = current()?.sequence
    return this.subscribe(id, () => {
      const state = current()
      if (!state || state.sequence === last) return
      last = state.sequence
      if (this.wrote.get(id) !== this.get(id).view?.data.revision) tell(state)
    })
  }
  private hydrate(id: string) {
    let load = this.hydration.get(id)
    if (!load) {
      load = this.storage.read(id).then(saved => {
        if (!this.deleted.has(id) && saved?.view?.app.id === id) {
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
    const saved: StoredApp = { view, shows: { ...this.shows.get(id) }, fetchedAt: this.fetchedAt.get(id), packageId: this.packages.get(id) }
    const previous = this.saves.get(id) ?? Promise.resolve()
    const next = previous.then(() => this.storage.write(id, saved)).catch(() => {})
    this.saves.set(id, next)
    void next.then(() => { if (this.saves.get(id) === next) this.saves.delete(id) })
  }
  async ensure(id: string): Promise<AppView> {
    await this.hydrate(id)
    this.checkAlive(id)
    const view = this.get(id).view
    if (!view) return this.refresh(id)
    void this.sync(id).catch(() => {})
    return view
  }
  async refresh(id: string): Promise<AppView> {
    await this.hydrate(id)
    this.checkAlive(id)
    const existing = this.flights.get(id)
    if (existing) return existing
    this.startedAt.set(id, Date.now())
    this.set(id, { loading: true, error: false })
    const flight = (async () => {
      try {
        let view: AppView
        do {
          this.dirty.delete(id); this.recheck.delete(id)
          view = await this.network<AppView>(appPath(id) + '/view')
          this.checkAlive(id)
          if (view.app.id !== id) throw Error('Unexpected App')
          const previous = this.get(id)
          const page = (view?: AppView) => view && [view.app.build, view.html, view.data]
          const changed = !same(page(previous.view), page(view))
          this.fetchedAt.set(id, Date.now())
          this.set(id, { view, error: false, generation: previous.generation + (changed ? 1 : 0) })
        } while (this.dirty.has(id) || this.recheck.has(id) && !this.matches(id, view))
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
  /** Reads each App again whose app was replaced since its page was cached. */
  async installed(installations: MarketView['installations']) {
    await Promise.all(Object.values(installations).map(async ({ appId: id, packageId }) => {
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
  request: AppRequest = async <T>(path: string, options?: RequestInit): Promise<T> => {
    const match = /^\/v1\/apps\/([^/]+)(\/data)?$/.exec(path)
    const method = options?.method ?? 'GET'
    const result = await this.network<T>(path, options)
    if (match) {
      const id = decodeURIComponent(match[1])
      if (match[2] && (method === 'PUT' || method === 'GET')) {
        const data = result as AppData
        if (method === 'PUT') {
          this.wrote.set(id, data.revision ?? 0)
          if (this.flights.has(id)) this.dirty.add(id)
        }
        this.keepData(id, data)
      } else if (!match[2] && method === 'PUT') {
        const row = result as AppRow
        if (this.listing) this.listStale = true
        this.setList({ ...this.list, rows: this.list.rows?.map(item => item.id === id ? row : item) })
        this.describe(row)
      }
    }
    return result
  }
  pageRequest(id: string): AppRequest {
    let initialDataRead = true
    return async <T>(path: string, options?: RequestInit): Promise<T> => {
      const read = (options?.method ?? 'GET') === 'GET'
      if (read && path === appPath(id) + '/state') return appState(await this.ensure(id)) as T
      if (read && path === appPath(id) + '/data' && initialDataRead) {
        initialDataRead = false
        return (await this.ensure(id)).data as T
      }
      return this.request<T>(path, options)
    }
  }
  previewRequest: AppRequest = async <T>(path: string): Promise<T> => {
    const match = /^\/v1\/apps\/([^/]+)\/(data|state)$/.exec(path)
    if (!match) throw Error('Read-only preview')
    const view = await this.ensure(decodeURIComponent(match[1]))
    return (match[2] === 'data' ? view.data : appState(view)) as T
  }
}

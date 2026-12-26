import { AppRecords, type RecordStorage, type RecordMutation, type RecordOptions } from './records.ts'
import type { AppMediaTransport } from './media.ts'
import { marketPath, type MarketView } from './market.ts'
import type { AppLook } from './environment.ts'
import { appPath, type AppRequest, type AppRow } from './bridge.ts'
import { undoBuild } from './change.ts'
import type { SavedApproval } from '../chat/cards/approval.ts'

export type AppView = { app: AppRow; html: string; presentation?: AppLook }
export type StoredApp = { view: AppView; shows: Record<string, number>; fetchedAt?: number; packageId?: string }
export type AppStorage = { read(id: string): Promise<StoredApp | undefined>; write(id: string, value: StoredApp): Promise<void>; remove(id: string): Promise<void>; records?: RecordStorage }
/** `newer`: the page is open and keeps its build, but the Host has another one by now. */
export type CachedApp = { view?: AppView; loading: boolean; error: boolean; generation: number; newer?: boolean }
/** What a page learns about itself: a new sequence means that its saved data changed. */
export type AppState = { sequence: string; dataUpdatedAt: string }
export type AppList = { rows?: AppRow[]; error: boolean }
/** `apps.changed` on the Host stream. Without an app it asks for the whole list to be read again. */
export type AppsChanged = { app?: string; build?: string; position?: number; deleted?: boolean }

const position = (view: AppView) => view.app.position ?? 0
const appState = (view: AppView): AppState => ({ sequence: (view.app.build ?? '') + ':' + position(view), dataUpdatedAt: view.app.updatedAt })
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
  private recordStores = new Map<string, AppRecords>()
  // Live lines that the Host does not have yet, and those being sent.
  private tiles = new Map<string, string>()
  private sendingTiles = new Set<string>()
  private open = new Map<string, number>()
  // Open pages whose next build was asked for inside.
  private expected = new Set<string>()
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
  /** Deletes an app. One that holds data stays until the owner allows it: then this gives the
   *  request that waits, and `apps.changed` tells when the app is gone. */
  async deleteApp(id: string): Promise<SavedApproval | undefined> {
    const answer = await this.network<{ pending?: boolean; approval?: SavedApproval } | undefined>(appPath(id), { method: 'DELETE' })
    if (answer?.pending) return answer.approval
    await this.forget(id)
  }
  /** Undoes the last change of an app as the owner sees it in the list. Its page follows at once. */
  async undo(seen: AppRow) {
    if (!seen.build) throw Error('app_nothing_to_undo')
    let app: AppRow
    try { app = await undoBuild(this.network, seen.id, seen.build) }
    catch (error) { if ((error as { status?: number })?.status === 409) this.readList(); throw error }
    this.announced.set(app.id, { build: app.build, position: app.position ?? 0 })
    this.replaceRow(app)
    // A page that is already on its way may still be the undone one.
    if (this.flights.has(app.id)) this.dirty.add(app.id)
    await this.refresh(app.id).catch(() => {}) // It is undone. The page offers its own retry.
    return app
  }
  /** The next build of an open page was asked for inside it, so it may take the place of this one. */
  expectChange(id: string) { this.expected.add(id) }
  private replaceRow(row: AppRow) {
    if (this.listing) this.listStale = true
    this.setList({ ...this.list, rows: this.list.rows?.map(item => item.id === row.id ? row : item) })
    this.describe(row)
  }
  private async forget(id: string) {
    if (this.deleted.has(id)) return
    this.deleted.add(id)
    this.dirty.delete(id); this.shows.delete(id); this.fetchedAt.delete(id); this.startedAt.delete(id)
    this.announced.delete(id); this.tiles.delete(id); this.expected.delete(id)
    this.set(id, { view: undefined, loading: false, error: true, generation: this.get(id).generation + 1 })
    this.setList({ ...this.list, rows: this.list.rows?.filter(row => row.id !== id) })
    // Serialize removal after pending saves; in-flight hydration/loads check the
    // tombstone before publishing or persisting a response.
    await (this.saves.get(id) ?? Promise.resolve())
    void this.media?.remove?.(id).catch(() => {})
    await this.storage.remove(id).catch(() => {})
    if (this.recordStores.has(id)) await this.recordStores.get(id)!.remove()
    else await this.storage.records?.remove(id)
    this.recordStores.delete(id)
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
        rows = rows.filter(row => !this.deleted.has(row.id)).map(row => this.tiles.has(row.id) ? { ...row, tile: this.tiles.get(row.id) } : row)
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
    const app = { ...row, build: view.app.build, published: view.app.published, position: view.app.position }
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
    if (live) { this.readList(); for (const records of this.recordStores.values()) void records.sync().catch(() => {})
      for (const id of this.tiles.keys()) void this.sendTile(id).catch(() => {}) }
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
    const newer = host.build !== view.app.build
    if (newer && (opening || !this.open.has(id) || this.expected.delete(id))) { await this.refresh(id); return }
    if (newer !== Boolean(this.get(id).newer)) this.set(id, { newer })
    if (host.position !== position(view)) {
      await this.records(id).sync()
    }
  }
  private matches(id: string, view: AppView) {
    const host = this.announced.get(id)
    return !host || host.build === view.app.build && host.position === position(view)
  }
  /** Opens an app by choice: with its newest build, and without a request if that is stored. */
  async visit(id: string) {
    await this.hydrate(id)
    this.checkAlive(id)
    void this.syncRecords(id).catch(() => {})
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
      this.open.delete(id); this.expected.delete(id)
      void this.sync(id).catch(() => {})
    }
  }
  /** Tells an open page when its build or replayed records position changes. */
  watchState(id: string, tell: (state: AppState) => void) {
    const current = () => { const view = this.get(id).view; return view && appState(view) }
    let last = current()?.sequence
    return this.subscribe(id, () => {
      const state = current()
      if (!state || state.sequence === last) return
      last = state.sequence
      tell(state)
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
          const page = (view?: AppView) => view && [view.app.build, view.html]
          const changed = !same(page(previous.view), page(view))
          this.fetchedAt.set(id, Date.now())
          this.set(id, { view, error: false, newer: false, generation: previous.generation + (changed ? 1 : 0) })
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
  /** One durable records store per bound app, shared by full pages and previews. */
  records(id: string) {
    this.checkAlive(id)
    let records = this.recordStores.get(id)
    if (!records) {
      if (!this.storage.records) throw Error('Record storage unavailable')
      records = new AppRecords(id, this.network, this.storage.records)
      this.recordStores.set(id, records)
      records.watch(() => {
        const view = this.get(id).view
        if (view && view.app.position !== records!.position) {
          this.set(id, { view: { ...view, app: { ...view.app, position: records!.position } } })
          this.persist(id)
        }
      })
    }
    return records
  }
  /** An owner decision may refuse a batch without advancing its records feed. */
  approvalsChanged() {
    for (const records of this.recordStores.values()) {
      void records.status().then(status => { if (status.approval) return records.sync() }).catch(() => {})
    }
  }
  async syncRecords(id: string) {
    const records = this.records(id), status = await records.status(), host = this.announced.get(id)
    if (!host || host.position !== records.position || status.pending) await records.sync()
  }
  request: AppRequest = async <T>(path: string, options?: RequestInit): Promise<T> => {
    const result = await this.network<T>(path, options)
    const match = /^\/v1\/apps\/([^/]+)$/.exec(path)
    if (match && (options?.method === 'PUT' || options?.method === 'PATCH')) {
      this.replaceRow(result as AppRow)
    }
    return result
  }
  /** Shows an app's live line at once and saves it, later if the Host is away. */
  async setTile(id: string, text: string) {
    this.checkAlive(id)
    this.tiles.set(id, text)
    this.setList({ ...this.list, rows: this.list.rows?.map(row => row.id === id ? { ...row, tile: text } : row) })
    await this.sendTile(id)
  }
  private async sendTile(id: string) {
    if (this.sendingTiles.has(id)) return // The one on its way sends the newest text next.
    this.sendingTiles.add(id)
    try {
      while (this.tiles.has(id)) {
        const text = this.tiles.get(id)!
        const row = await this.network<AppRow>(appPath(id) + '/tile', { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ text }) })
        if (this.tiles.get(id) !== text) continue
        this.tiles.delete(id)
        if (this.listing) this.listStale = true
        this.setList({ ...this.list, rows: this.list.rows?.map(item => item.id === id ? { ...item, tile: row.tile } : item) })
      }
    } catch (error) {
      const status = (error as { status?: number })?.status ?? 0
      if (status < 400 || status >= 500) return // Sent again with the next connection.
      this.tiles.delete(id)
      this.readList()
      throw error
    } finally { this.sendingTiles.delete(id) }
  }
  pageRequest(id: string, readOnly = false): AppRequest {
    return async <T>(path: string, options?: RequestInit): Promise<T> => {
      this.checkAlive(id)
      const url = new URL(path, 'https://kami.invalid'), base = appPath(id)
      if (url.pathname === base + '/state') return appState(await this.ensure(id)) as T
      const prefix = base + '/records', method = options?.method ?? 'GET'
      if (url.pathname === prefix && method === 'POST') {
        if (readOnly) throw Error('read_only')
        const body = JSON.parse(String(options?.body)) as { changes: RecordMutation[] }
        const records = this.records(id)
        const result = await records.mutate(body.changes)
        void records.sync().catch(() => {})
        return result as T
      }
      if ((url.pathname === prefix || url.pathname.startsWith(prefix + '/')) && method === 'GET') {
        const records = this.records(id), rest = url.pathname.slice(prefix.length + 1)
        switch (url.pathname === prefix ? '' : rest) {
          case 'status': return await records.status() as T
          case 'collections': return { collections: await records.collections() } as T
          default: {
            const parts = url.pathname === prefix ? [url.searchParams.get('collection') ?? ''] : rest.split('/').map(decodeURIComponent)
            if (parts.length === 2) return await records.get(parts[0], parts[1]) as T
            const query = url.searchParams
            const opts: RecordOptions = { where: query.has('where') ? JSON.parse(query.get('where')!) : undefined, orderBy: query.get('orderBy') ?? undefined, limit: query.has('limit') ? Number(query.get('limit')) : undefined, offset: Number(query.get('offset') ?? 0) }
            return { records: await records.list(parts[0], opts) } as T
          }
        }
      }
      if (!readOnly && method === 'PUT' && url.pathname === base + '/tile') {
        await this.setTile(id, String((JSON.parse(String(options?.body)) as { text?: string }).text ?? ''))
        return undefined as T
      }
      if (!readOnly && method === 'POST' && [base + '/fetch', base + '/ask'].includes(url.pathname)) return this.request<T>(path, options)
      throw Error('Unsupported operation')
    }
  }
  previewRequest: AppRequest = async <T>(path: string, options?: RequestInit): Promise<T> => {
    const match = /^\/v1\/apps\/([^/]+)\//.exec(path)
    if (!match) throw Error('Read-only preview')
    return this.pageRequest(decodeURIComponent(match[1]), true)<T>(path, options)
  }
}

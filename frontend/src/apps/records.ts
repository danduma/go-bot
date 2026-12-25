import type { AppRequest } from './bridge.ts'

export type AppRecord = { collection: string; id: string; value: Record<string, unknown>; deleted: boolean; position: number; updatedAt: string }
export type RecordMutation = { changeId: string; operation: 'put' | 'patch' | 'delete'; collection: string; id: string; value?: Record<string, unknown> }
export type RecordResult = { changeId: string; operation: string; record: AppRecord; position: number; replayed?: boolean }
export type RecordOptions = { where?: Record<string, unknown>; orderBy?: string; limit?: number; offset?: number }
export type RecordStatus = { pending: number; refused?: number; error?: string; approval?: unknown }
export type RecordSnapshot = { records: AppRecord[]; position: number; queue: { changes: RecordMutation[]; refusal?: string }[]; error?: string; approval?: unknown }
export type RecordStorage = { read(id: string): Promise<RecordSnapshot | undefined>; write(id: string, value: RecordSnapshot): Promise<void>; remove(id: string): Promise<void> }
const key = (r: { collection: string; id: string }) => JSON.stringify([r.collection, r.id])

/** A durable outbox and feed cursor, outside the untrusted page and independent of builds. */
export class AppRecords {
  private id: string
  private request: AppRequest
  private storage: RecordStorage
  private state: RecordSnapshot = { records: [], position: 0, queue: [] }
  private loaded: Promise<void>
  private tail: Promise<unknown> = Promise.resolve()
  private flight?: Promise<void>
  private again = false
  private stopped = false
  private listeners = new Set<() => void>()
  constructor(id: string, request: AppRequest, storage: RecordStorage) {
    this.id = id; this.request = request; this.storage = storage
    this.loaded = storage.read(id).then(saved => { if (saved) this.state = saved })
  }
  get position() { return this.state.position }
  watch(tell: () => void) { this.listeners.add(tell); return () => { this.listeners.delete(tell) } }
  private notify() { for (const tell of this.listeners) tell() }
  private serial<T>(run: () => Promise<T>): Promise<T> {
    const next = this.tail.then(() => this.loaded).then(run)
    this.tail = next.catch(() => {})
    return next
  }
  private async save(next: RecordSnapshot) { if (this.stopped) throw Error('app_deleted'); await this.storage.write(this.id, next); this.state = next; this.notify() }
  async remove() { this.stopped = true; this.listeners.clear(); await this.tail; await this.storage.remove(this.id) }
  private materialize() {
    const rows = new Map(this.state.records.map(row => [key(row), structuredClone(row)]))
    for (const batch of this.state.queue) for (const change of batch.changes) {
      const old = rows.get(key(change))
      if (old?.deleted) continue
      rows.set(key(change), { collection: change.collection, id: change.id, value: change.operation === 'delete' ? {} : { ...old?.value, ...change.value }, deleted: change.operation === 'delete', position: old?.position ?? 0, updatedAt: old?.updatedAt ?? '' })
    }
    return [...rows.values()]
  }
  async status(): Promise<RecordStatus> {
    await this.tail; await this.loaded
    const refused = this.state.queue.filter(b => b.refusal)
    return { pending: this.state.queue.reduce((n, b) => n + b.changes.length, 0),
      ...(refused.length ? { refused: refused.reduce((n, b) => n + b.changes.length, 0) } : {}),
      error: this.state.error ?? refused[0]?.refusal, approval: this.state.approval }
  }
  /** Only the owner discards refused batches; later saves and the Host copy survive. */
  async discardRefused() {
    await this.serial(async () => {
      const refused = this.state.queue.filter(b => b.refusal)
      if (!refused.length) return
      await this.save({ ...this.state, queue: this.state.queue.filter(b => !b.refusal),
        error: refused.some(b => b.refusal === this.state.error) ? undefined : this.state.error })
    })
  }
  async collections() { await this.tail; await this.loaded; return [...new Set(this.materialize().map(r => r.collection))].sort() }
  async get(collection: string, id: string) {
    await this.tail; await this.loaded
    const row = this.materialize().find(r => r.collection === collection && r.id === id && !r.deleted)
    if (!row) throw Object.assign(Error('record_missing'), { code: 'record_missing' })
    return row
  }
  async list(collection: string, options: RecordOptions = {}) {
    await this.tail; await this.loaded
    if ((options.limit ?? 0) < 0 || (options.limit ?? 0) > 1000 || (options.offset ?? 0) < 0) throw Error('invalid_query')
    let rows = this.materialize().filter(r => r.collection === collection && !r.deleted && matches(r.value, options.where ?? {}))
    const field = options.orderBy?.replace(/^-/, ''), direction = options.orderBy?.startsWith('-') ? -1 : 1
    rows.sort((a, b) => {
      const x = field ? a.value[field] : a.id, y = field ? b.value[field] : b.id
      return (compare(x, y) * direction || compare(a.id, b.id))
    })
    const offset = options.offset ?? 0
    rows = rows.slice(offset, offset + (options.limit || 1000))
    return rows
  }
  async mutate(changes: RecordMutation[]) {
    // Clone before the first await: callers may mutate their objects afterwards.
    const batch = structuredClone({ changes })
    await this.serial(async () => {
      if (!Array.isArray(batch.changes) || batch.changes.some(c => !c.changeId || !c.id || !c.collection || !['put', 'patch', 'delete'].includes(c.operation))) throw Error('invalid_mutation')
      const queued = new Map(this.state.queue.flatMap(b => b.changes).map(c => [c.changeId, c]))
      for (const c of batch.changes) {
        const old = queued.get(c.changeId)
        if (old && JSON.stringify(old) !== JSON.stringify(c)) throw Error('change_id_reused')
        queued.set(c.changeId, c)
      }
      const repeated = this.state.queue.some(old => JSON.stringify(old.changes) === JSON.stringify(batch.changes))
      if (batch.changes.length && !repeated) await this.save({ ...this.state, queue: [...this.state.queue, batch] })
    })
    const rows = this.materialize()
    return changes.map(c => rows.find(r => key(r) === key(c))!)
  }
  /** POST acknowledgements never advance the feed cursor: they can skip unseen remote writes. */
  sync(): Promise<void> {
    if (this.flight) { this.again = true; return this.flight }
    this.flight = (async () => { do { this.again = false; await this.synchronize() } while (this.again && !this.stopped) })().finally(() => { this.flight = undefined })
    return this.flight
  }
  private async synchronize() {
    await this.loaded
    if (this.stopped) return
    const base = '/v1/apps/' + encodeURIComponent(this.id) + '/records'
    try {
      // Pull first, so tombstones take effect even if a queued write is refused.
      await this.pull(base)
      let posted = false, refusal: unknown
      // Persist refusals so reconnects and later saves never retry a denied batch.
      for (;;) {
        await this.tail
        const batch = this.state.queue.find(b => !b.refusal)
        if (!batch) break
        let result: { results?: RecordResult[]; pending?: boolean; approval?: unknown }
        try {
          result = await this.request(base, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ changes: batch.changes }) })
        } catch (error) {
          if (!isRefusal(error)) throw error
          refusal ??= error
          await this.serial(() => this.save({ ...this.state,
            queue: this.state.queue.map(b => b === batch ? { ...b, refusal: recordErrorCode(error) } : b),
            error: recordErrorCode(error), approval: undefined }))
          continue
        }
        if (result.pending) { await this.serial(() => this.save({ ...this.state, approval: result.approval, error: refusal ? recordErrorCode(refusal) : undefined })); return }
        posted = true
        if (!result.results) throw Error('invalid_record_response')
        await this.serial(async () => {
          const rows = new Map(this.state.records.map(r => [key(r), r]))
          for (const item of result.results!) {
            const old = rows.get(key(item.record))
            if (!old || item.record.position >= old.position) rows.set(key(item.record), item.record)
          }
          await this.save({ ...this.state, records: [...rows.values()], queue: this.state.queue.filter(b => b !== batch), error: undefined, approval: undefined })
        })
      }
      if (posted) await this.pull(base)
      if (refusal) throw refusal
    } catch (error) {
      if (this.stopped) return
      await this.serial(() => this.save({ ...this.state, error: recordErrorCode(error) }))
      throw error
    }
  }
  private async pull(base: string) {
    let more: boolean
    do {
      const page = await this.request<{ changes: RecordResult[]; position: number; more: boolean }>(base + '/changes?after=' + this.state.position + '&limit=1000')
      await this.serial(async () => {
        const rows = new Map(this.state.records.map(r => [key(r), r]))
        for (const item of page.changes) {
          const old = rows.get(key(item.record))
          if (!old || item.record.position >= old.position) rows.set(key(item.record), item.record)
        }
        await this.save({ ...this.state, records: [...rows.values()], position: page.position, error: undefined })
      })
      more = page.more
    } while (more)
  }
}
function compare(a: unknown, b: unknown): number {
  if (typeof a === 'boolean') a = Number(a)
  if (typeof b === 'boolean') b = Number(b)
  if (a === b || a == null && b == null) return 0
  if (a == null) return -1
  if (b == null) return 1
  if (typeof a !== typeof b) return typeof a === 'number' ? -1 : 1
  return a < b ? -1 : 1
}
function matches(value: Record<string, unknown>, where: Record<string, unknown>) {
  return Object.entries(where).every(([field, expected]) => {
    const actual = value[field]
    if (!expected || typeof expected !== 'object' || Array.isArray(expected)) return compare(actual, expected) === 0
    return Object.entries(expected).every(([op, wanted]) => {
      const n = compare(actual, wanted)
      switch (op) {
        case 'eq': return n === 0
        case 'ne': return n !== 0
        case 'gt': return actual != null && wanted != null && n > 0
        case 'gte': return actual != null && wanted != null && n >= 0
        case 'lt': return actual != null && wanted != null && n < 0
        case 'lte': return actual != null && wanted != null && n <= 0
        default: throw Error('invalid_query')
      }
    })
  })
}

/** The Host's answer to this batch, unlike a lost connection, a sign-in or a full disk. */
function isRefusal(error: unknown) {
  return [400, 403, 404, 409, 413].includes((error as { status?: number } | null)?.status ?? 0)
}

export function recordErrorCode(error: unknown) {
  const failure = error as { code?: unknown; details?: { error?: unknown } } | null
  // A DOMException has a number as its code.
  return [failure?.details?.error, failure?.code].find((code): code is string => typeof code === 'string' && !!code) ?? 'request_failed'
}

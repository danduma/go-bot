import assert from 'node:assert/strict'
import { test } from 'node:test'
import { SpaceCache, type SpaceView, type SpaceStorage, type StoredSpace } from '../src/spaces/cache.ts'
import type { SpaceRequest } from '../src/spaces/bridge.ts'
const view = (title = 'My trip'): SpaceView => ({ space: { id: 'one', title, type: 'travel', projectPath: '/workspaces/spaces/one', published: true, pinned: true, updatedAt: 'now' }, html: '<h1>' + title + '</h1>', data: { value: { note: title }, updatedAt: title }, state: {} })
function memory(): SpaceStorage {
  const data = new Map<string, StoredSpace>()
  return { async remove(id) { data.delete(id) }, async read(id) { return structuredClone(data.get(id)) }, async write(id, value) { data.set(id, structuredClone(value)) } }
}
const tick = () => new Promise<void>(resolve => setImmediate(resolve))

test('many historical cards share one missing load; existing and persisted caches make no request', async () => {
  let calls = 0
  const store = memory()
  const network: SpaceRequest = async <T>() => { calls++; return view() as T }
  const cache = new SpaceCache(network, store)
  await Promise.all(Array.from({ length: 10 }, () => cache.ensure('one')))
  assert.equal(calls, 1)
  await cache.ensure('one'); assert.equal(calls, 1)
  await tick()
  const restarted = new SpaceCache(network, store)
  assert.equal((await restarted.ensure('one')).space.title, 'My trip')
  assert.equal(calls, 1)
})

test('a new show refreshes once, repeated log events do not, including after restart', async () => {
  let calls = 0
  const store = memory(), network: SpaceRequest = async <T>() => { calls++; return view(String(calls)) as T }
  const cache = new SpaceCache(network, store)
  await cache.ensure('one')
  await Promise.all([cache.shown('one', 'chat', 20), cache.shown('one', 'chat', 20)])
  assert.equal(calls, 2); assert.equal(cache.get('one').view?.space.title, '2')
  await tick()
  await new SpaceCache(network, store).shown('one', 'chat', 20)
  assert.equal(calls, 2)
  await cache.shown('one', 'chat', 21)
  assert.equal(calls, 3)
})

test('a newer show arriving during a request causes a final refresh without parallel requests', async () => {
  let release!: () => void, calls = 0, active = 0
  const gate = new Promise<void>(resolve => { release = resolve })
  const cache = new SpaceCache(async <T>() => {
    calls++; active++; assert.equal(active, 1)
    if (calls === 1) await gate
    active--; return view(String(calls)) as T
  }, memory())
  const first = cache.ensure('one'); await tick()
  const shown = cache.shown('one', 'chat', 20); await tick(); release()
  await Promise.all([first, shown])
  assert.equal(calls, 2); assert.equal(cache.get('one').view?.space.title, '2')
})

test('sidebar refresh retains cached view on failure and updates after retry', async () => {
  let fail = false, calls = 0
  const cache = new SpaceCache(async <T>() => { calls++; if (fail) throw Error('offline'); return view(String(calls)) as T }, memory())
  await cache.ensure('one'); fail = true
  const pending = cache.refresh('one')
  assert.equal(cache.get('one').view?.space.title, '1')
  await assert.rejects(pending)
  assert.equal(cache.get('one').view?.space.title, '1'); assert.equal(cache.get('one').error, true)
  fail = false; await cache.refresh('one')
  assert.equal(cache.get('one').view?.space.title, '3')
})

test('cached preview reads make no network calls; successful user saves update preview data without resetting editor', async () => {
  let calls = 0
  const cache = new SpaceCache(async <T>(path: string) => { calls++; return (path.endsWith('/view') ? view() : { value: { note: 'saved' }, updatedAt: 'later' }) as T }, memory())
  await cache.ensure('one'); const generation = cache.get('one').generation
  await cache.previewRequest('/v1/spaces/one/data'); await cache.previewRequest('/v1/spaces/one/state')
  await assert.rejects(cache.previewRequest('/v1/spaces/one/actions/refresh/invoke'))
  assert.equal(calls, 1)
  await cache.request('/v1/spaces/one/data', { method: 'PUT', body: '{"value":{"note":"saved"}}' })
  assert.equal(cache.get('one').view?.data.value.note, 'saved')
  assert.equal(cache.get('one').generation, generation)
  assert.equal(calls, 2)
})

test('a full Space starts from cached JSON but an explicit later reload still reads Host data', async () => {
  let calls = 0
  const cache = new SpaceCache(async <T>(path: string) => { calls++; return (path.endsWith('/view') ? view() : { value: { note: 'fresh' }, updatedAt: 'later' }) as T }, memory())
  await cache.ensure('one')
  const page = cache.pageRequest('one')
  await page('/v1/spaces/one/data')
  assert.equal(calls, 1)
  await page('/v1/spaces/one/data')
  assert.equal(calls, 2)
  assert.equal(cache.get('one').view?.data.value.note, 'fresh')
})

test('initial stream replay does not refetch history already covered by the cached view', async () => {
  let calls = 0
  const cache = new SpaceCache(async <T>() => { calls++; return view() as T }, memory())
  const earlier = Date.now() - 10000
  await cache.ensure('one')
  await cache.shown('one', 'chat', 10, true, earlier)
  assert.equal(calls, 1)
  // An unseen update that happened after the cached view does require a refresh.
  await cache.shown('one', 'chat', 11, true, Date.now() + 1000)
  assert.equal(calls, 2)
})

test('deletion clears persistent views and notifies lists/market; late loads cannot revive cards', async () => {
  let release!: () => void
  const gate = new Promise<void>(resolve => { release = resolve })
  const storage = memory()
  const calls: string[] = []
  let slow = false
  const cache = new SpaceCache(async <T>(path: string, options?: RequestInit) => {
    calls.push((options?.method ?? 'GET') + ' ' + path)
    if (options?.method === 'DELETE') return { deleted: true } as T
    if (slow) await gate
    return view() as T
  }, storage)
  await cache.ensure('one'); await tick()
  assert.ok(await storage.read('one'))
  let changed = 0
  cache.subscribe('@spaces', () => { changed++; assert.equal(cache.get('one').view, undefined) })
  slow = true
  const late = cache.refresh('one'); await tick()
  const rejected = assert.rejects(late)
  await cache.deleteSpace('one')
  assert.equal(changed, 1); assert.equal(cache.isDeleted('one'), true)
  release(); await rejected
  assert.equal(cache.get('one').view, undefined)
  assert.equal(await storage.read('one'), undefined)
  await assert.rejects(cache.ensure('one'))
  await assert.rejects(cache.shown('one', 'chat', 30))
  assert.equal(calls.at(-1), 'DELETE /v1/spaces/one')
})

test('failed deletion preserves the usable cached Space and installation state', async () => {
  const storage = memory()
  const cache = new SpaceCache(async <T>(_path: string, options?: RequestInit) => {
    if (options?.method === 'DELETE') throw Error('offline')
    return view() as T
  }, storage)
  await cache.ensure('one'); await tick()
  let changed = 0
  cache.subscribe('@spaces', () => changed++)
  await assert.rejects(cache.deleteSpace('one'))
  assert.equal(cache.isDeleted('one'), false)
  assert.ok(cache.get('one').view); assert.ok(await storage.read('one'))
  assert.equal(changed, 0)
})

test('a confirmed 404 from another client clears old HTML; transient errors still preserve it', async () => {
  let missing = false
  const storage = memory()
  const cache = new SpaceCache(async <T>() => {
    if (missing) throw Object.assign(Error('missing'), { status: 404 })
    return view() as T
  }, storage)
  await cache.ensure('one'); await tick()
  missing = true
  await assert.rejects(cache.refresh('one'))
  assert.equal(cache.get('one').view, undefined)
  assert.equal(cache.isDeleted('one'), true)
  assert.equal(await storage.read('one'), undefined)
})

test('a replaced app is read again once, also when the update ends after the market was closed', async () => {
  const store = memory()
  let version = 'one', pages = 0, operating = true
  const installations = () => ({ trip: { spaceId: 'one', catalogUrl: '', packageUrl: '', installedAt: '', packageId: version } })
  const network: SpaceRequest = async <T>(path: string) => {
    if (path === '/v1/spaces/market') return { catalog: [], installations: installations(), operations: operating ? { trip: { state: 'installing', received: 0, total: 0 } } : {} } as T
    pages++; return view(version) as T
  }
  const cache = new SpaceCache(network, store)
  await cache.installed(installations())
  assert.equal(pages, 0, 'a page nobody opened is not fetched')
  await cache.ensure('one')
  await cache.installed(installations())
  assert.equal(pages, 1)
  const generation = cache.get('one').generation
  let polls = 0
  await cache.followUpdate('trip', async () => { if (++polls === 3) { version = 'two'; operating = false } })
  assert.equal(polls, 3)
  assert.equal(pages, 2)
  assert.equal(cache.get('one').view?.space.title, 'two')
  assert.ok(cache.get('one').generation > generation)
  await tick(); await tick()
  // A restart remembers which package the saved page came from.
  const restarted = new SpaceCache(network, store)
  await restarted.installed(installations()); assert.equal(pages, 2)
  version = 'three'
  await restarted.installed(installations()); assert.equal(pages, 3)
  assert.equal(restarted.get('one').view?.space.title, 'three')
})

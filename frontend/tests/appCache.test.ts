import assert from 'node:assert/strict'
import { test } from 'node:test'
import { AppCache, type AppView, type AppStorage, type StoredApp } from '../src/apps/cache.ts'
import type { RecordSnapshot } from '../src/apps/records.ts'
import type { AppRequest } from '../src/apps/bridge.ts'
const view = (title = 'My trip'): AppView => ({ app: { id: 'one', title, type: 'travel', projectPath: '/workspaces/apps/one', published: true, pinned: true, updatedAt: 'now' }, html: '<h1>' + title + '</h1>' })
function memory(): AppStorage {
  const data = new Map<string, StoredApp>(), records = new Map<string, RecordSnapshot>()
  return { records: { async read(id) { return structuredClone(records.get(id)) }, async write(id, state) { records.set(id, structuredClone(state)) }, async remove(id) { records.delete(id) } }, async remove(id) { data.delete(id) }, async read(id) { return structuredClone(data.get(id)) }, async write(id, value) { data.set(id, structuredClone(value)) } }
}
const tick = () => new Promise<void>(resolve => setImmediate(resolve))

test('many historical cards share one missing load; existing and persisted caches make no request', async () => {
  let calls = 0
  const store = memory()
  const network: AppRequest = async <T>() => { calls++; return view() as T }
  const cache = new AppCache(network, store)
  await Promise.all(Array.from({ length: 10 }, () => cache.ensure('one')))
  assert.equal(calls, 1)
  await cache.ensure('one'); assert.equal(calls, 1)
  await tick()
  const restarted = new AppCache(network, store)
  assert.equal((await restarted.ensure('one')).app.title, 'My trip')
  assert.equal(calls, 1)
})

test('a new show refreshes once, repeated log events do not, including after restart', async () => {
  let calls = 0
  const store = memory(), network: AppRequest = async <T>() => { calls++; return view(String(calls)) as T }
  const cache = new AppCache(network, store)
  await cache.ensure('one')
  await Promise.all([cache.shown('one', 'chat', 20), cache.shown('one', 'chat', 20)])
  assert.equal(calls, 2); assert.equal(cache.get('one').view?.app.title, '2')
  await tick()
  await new AppCache(network, store).shown('one', 'chat', 20)
  assert.equal(calls, 2)
  await cache.shown('one', 'chat', 21)
  assert.equal(calls, 3)
})

test('a newer show arriving during a request causes a final refresh without parallel requests', async () => {
  let release!: () => void, calls = 0, active = 0
  const gate = new Promise<void>(resolve => { release = resolve })
  const cache = new AppCache(async <T>() => {
    calls++; active++; assert.equal(active, 1)
    if (calls === 1) await gate
    active--; return view(String(calls)) as T
  }, memory())
  const first = cache.ensure('one'); await tick()
  const shown = cache.shown('one', 'chat', 20); await tick(); release()
  await Promise.all([first, shown])
  assert.equal(calls, 2); assert.equal(cache.get('one').view?.app.title, '2')
})

test('sidebar refresh retains cached view on failure and updates after retry', async () => {
  let fail = false, calls = 0
  const cache = new AppCache(async <T>() => { calls++; if (fail) throw Error('offline'); return view(String(calls)) as T }, memory())
  await cache.ensure('one'); fail = true
  const pending = cache.refresh('one')
  assert.equal(cache.get('one').view?.app.title, '1')
  await assert.rejects(pending)
  assert.equal(cache.get('one').view?.app.title, '1'); assert.equal(cache.get('one').error, true)
  fail = false; await cache.refresh('one')
  assert.equal(cache.get('one').view?.app.title, '3')
})

test('cached record reads and previews make no network calls and cannot write', async () => {
  const cache = new AppCache(async <T>() => view() as T, memory())
  await cache.ensure('one'); const generation = cache.get('one').generation
  const page = cache.pageRequest('one')
  await page('/v1/apps/one/records', { method: 'POST', body: JSON.stringify({ changes: [{ changeId: 'one', operation: 'put', collection: 'notes', id: 'n', value: { note: 'saved' } }] }) })
  const rows = await cache.previewRequest<{records:{value:unknown}[]}>('/v1/apps/one/records/notes')
  assert.deepEqual(rows.records[0].value, { note: 'saved' })
  await assert.rejects(cache.previewRequest('/v1/apps/one/records', { method: 'POST', body: '{}' }))
  assert.equal(cache.get('one').generation, generation)
})

test('page requests cannot reach another app or the removed data API', async () => {
  const cache = new AppCache(async <T>() => view() as T, memory())
  await assert.rejects(cache.pageRequest('one')('/v1/apps/two/records/notes'))
  await assert.rejects(cache.pageRequest('one')('/v1/apps/one/data'))
})

test('initial stream replay does not refetch history already covered by the cached view', async () => {
  let calls = 0
  const cache = new AppCache(async <T>() => { calls++; return view() as T }, memory())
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
  const cache = new AppCache(async <T>(path: string, options?: RequestInit) => {
    calls.push((options?.method ?? 'GET') + ' ' + path)
    if (options?.method === 'DELETE') return { deleted: true } as T
    if (slow) await gate
    return view() as T
  }, storage)
  await cache.ensure('one'); await tick()
  assert.ok(await storage.read('one'))
  let changed = 0
  cache.subscribe('@apps', () => { changed++; assert.equal(cache.get('one').view, undefined) })
  slow = true
  const late = cache.refresh('one'); await tick()
  const rejected = assert.rejects(late)
  await cache.deleteApp('one')
  assert.equal(changed, 1); assert.equal(cache.isDeleted('one'), true)
  release(); await rejected
  assert.equal(cache.get('one').view, undefined)
  assert.equal(await storage.read('one'), undefined)
  await assert.rejects(cache.ensure('one'))
  await assert.rejects(cache.shown('one', 'chat', 30))
  assert.equal(calls.at(-1), 'DELETE /v1/apps/one')
})

test('failed deletion preserves the usable cached App and installation state', async () => {
  const storage = memory()
  const cache = new AppCache(async <T>(_path: string, options?: RequestInit) => {
    if (options?.method === 'DELETE') throw Error('offline')
    return view() as T
  }, storage)
  await cache.ensure('one'); await tick()
  let changed = 0
  cache.subscribe('@apps', () => changed++)
  await assert.rejects(cache.deleteApp('one'))
  assert.equal(cache.isDeleted('one'), false)
  assert.ok(cache.get('one').view); assert.ok(await storage.read('one'))
  assert.equal(changed, 0)
})

test('a confirmed 404 from another client clears old HTML; transient errors still preserve it', async () => {
  let missing = false
  const storage = memory()
  const cache = new AppCache(async <T>() => {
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
  const installations = () => ({ trip: { appId: 'one', catalogUrl: '', packageUrl: '', installedAt: '', packageId: version } })
  const network: AppRequest = async <T>(path: string) => {
    if (path === '/v1/apps/market') return { catalog: [], installations: installations(), operations: operating ? { trip: { state: 'installing', received: 0, total: 0 } } : {} } as T
    pages++; return view(version) as T
  }
  const cache = new AppCache(network, store)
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
  assert.equal(cache.get('one').view?.app.title, 'two')
  assert.ok(cache.get('one').generation > generation)
  await tick(); await tick()
  // A restart remembers which package the saved page came from.
  const restarted = new AppCache(network, store)
  await restarted.installed(installations()); assert.equal(pages, 2)
  version = 'three'
  await restarted.installed(installations()); assert.equal(pages, 3)
  assert.equal(restarted.get('one').view?.app.title, 'three')
})

/** A small Host: numbered builds, saved data and the list, with every request recorded. */
function host() {
  const calls: string[] = [], it = {
    calls, title: 'My trip', build: 'build-1' as string | undefined, position: 1, missing: false, offline: false,
    gate: undefined as Promise<void> | undefined,
    row: () => ({ ...view().app, title: it.title, build: it.build, position: it.position, published: !!it.build, updatedAt: 'at-' + it.position }),
    saved: () => ({ collection: 'notes', id: 'n', deleted: false, position: it.position, value: { position: it.position }, updatedAt: 'at-' + it.position }),
    event: () => ({ app: 'one', build: it.build, position: it.position }),
    network: (async <T>(path: string, options?: RequestInit) => {
      calls.push((options?.method ?? 'GET') + ' ' + path)
      // The answer is made when the request arrives, however late it is read.
      const answer = () => {
        if (it.offline) throw Error('offline')
        if (path === '/v1/apps') return it.missing ? [] : [it.row()]
        if (it.missing) throw Object.assign(Error('missing'), { status: 404 })
        if (path.endsWith('/view')) return { app: it.row(), html: '<h1>' + it.build + '</h1>' }
        if (path.includes('/records/changes?')) {
          const after = Number(new URL(path, 'https://kami.invalid').searchParams.get('after'))
          return { changes: after < it.position ? [{ position: it.position, record: it.saved() }] : [], position: it.position, more: false }
        }
        return Object.assign(it.row(), JSON.parse(String(options?.body ?? '{}')))
      }
      const value = answer()
      await it.gate
      return value as T
    }) as AppRequest,
    /** Requests since the last look. */
    asked: () => calls.splice(0),
  }
  return it
}
const settle = async () => { for (let i = 0; i < 8; i++) await tick() }
async function connected(storage = memory()) {
  const server = host(), cache = new AppCache(server.network, storage)
  await cache.ensure('one'); cache.records('one'); cache.connection(true); await settle()
  server.asked()
  return { server, cache }
}

test('an open app is asked about nothing until the Host reports a change', async () => {
  const { server, cache } = await connected()
  await cache.ensure('one'); await cache.visit('one'); await settle()
  assert.deepEqual(server.asked(), [], 'a stored build that is still current makes no request')
  const page = cache.pageRequest('one')
  assert.deepEqual(await page('/v1/apps/one/state'), { sequence: 'build-1:1', dataUpdatedAt: 'at-1' })
  await page('/v1/apps/one/state')
  assert.deepEqual(server.asked(), [], 'a page that asks for its state costs no request')
})

test('saved data moves without downloading the page or the list again', async () => {
  const { server, cache } = await connected()
  const generation = cache.get('one').generation
  server.position = 2; cache.changed(server.event()); await settle()
  assert.deepEqual(server.asked(), ['GET /v1/apps/one/records/changes?after=1&limit=1000'])
  assert.equal((await cache.records('one').get('notes', 'n')).value.position, 2)
  assert.equal(cache.get('one').generation, generation, 'the page stays open')
  cache.changed(server.event()); await settle()
  assert.ok(!server.asked().some(call => call.includes('/records/changes')), 'the same position is not read twice')
})

test('changes that arrive while data is read end with the last one', async () => {
  const { server, cache } = await connected()
  let release!: () => void
  server.gate = new Promise(resolve => { release = resolve })
  server.position = 2; cache.changed(server.event()); await settle()
  server.position = 3; cache.changed(server.event())
  server.position = 4; cache.changed(server.event()); await settle()
  release(); await settle()
  assert.deepEqual(server.asked(), ['GET /v1/apps/one/records/changes?after=1&limit=1000', 'GET /v1/apps/one/records/changes?after=2&limit=1000'])
  assert.equal(cache.get('one').view?.app.position, 4)
})

test('an open page hears record changes without resetting its build', async () => {
  const { server, cache } = await connected(), heard: number[] = []
  const generation = cache.get('one').generation
  const stop = cache.records('one').watch(() => heard.push(cache.records('one').position))
  server.position = 3; cache.changed(server.event()); await settle()
  assert.deepEqual(heard, [3])
  assert.equal(cache.get('one').generation, generation)
  stop()
})

test('a new build replaces a closed app at once and leaves an open one alone', async () => {
  const { server, cache } = await connected()
  server.build = 'build-2'; cache.changed(server.event()); await settle()
  assert.deepEqual(server.asked().sort(), ['GET /v1/apps', 'GET /v1/apps/one/view'])
  assert.equal(cache.get('one').view?.app.build, 'build-2')

  const close = cache.hold('one'), generation = cache.get('one').generation
  for (const build of ['build-3', 'build-4']) { server.build = build; cache.changed(server.event()); await settle() }
  server.title = 'Renamed'; server.position = 2; cache.changed(server.event()); await settle()
  assert.ok(!server.asked().includes('GET /v1/apps/one/view'))
  assert.equal(cache.get('one').view?.app.build, 'build-2', 'its files still come from its own build')
  assert.equal(cache.get('one').view?.html, '<h1>build-2</h1>')
  assert.equal(cache.get('one').view?.app.position, 2, 'its data still moves')
  assert.equal(cache.get('one').generation, generation)

  close(); await settle()
  assert.equal(cache.get('one').view?.app.build, 'build-4')
  assert.equal(cache.get('one').view?.app.title, 'Renamed')
})

test('a title or pin changes the list and the open header without a download', async () => {
  const { server, cache } = await connected(), generation = cache.get('one').generation
  server.title = 'Renamed'; cache.changed(server.event()); await settle()
  assert.deepEqual(server.asked(), ['GET /v1/apps'])
  assert.equal(cache.list.rows?.[0].title, 'Renamed'); assert.equal(cache.get('one').view?.app.title, 'Renamed')
  await cache.request('/v1/apps/one', { method: 'PUT', body: '{"title":"Mine"}' })
  assert.deepEqual(server.asked(), ['PUT /v1/apps/one'])
  assert.equal(cache.list.rows?.[0].title, 'Mine'); assert.equal(cache.get('one').view?.app.title, 'Mine')
  assert.equal(cache.get('one').generation, generation)
})

test('a reconnect catches up on everything missed, also for apps only stored on the device', async () => {
  const storage = memory(), { server, cache } = await connected(storage)
  cache.connection(false)
  server.build = 'build-2'; server.position = 5
  await settle(); assert.deepEqual(server.asked(), [], 'nothing is asked while there is no connection')
  cache.connection(true); await settle()
  assert.deepEqual(server.asked(), ['GET /v1/apps', 'GET /v1/apps/one/records/changes?after=1&limit=1000', 'GET /v1/apps/one/view'])
  assert.equal(cache.get('one').view?.app.position, 5)

  server.build = 'build-3'
  const restarted = new AppCache(server.network, storage)
  restarted.connection(true); await settle(); server.asked()
  await restarted.visit('one')
  assert.deepEqual(server.asked(), ['GET /v1/apps/one/view'])
  assert.equal(restarted.get('one').view?.app.build, 'build-3')
})

test('without a connection the stored app still opens', async () => {
  const storage = memory(), { server } = await connected(storage)
  server.offline = true
  const cache = new AppCache(server.network, storage)
  await cache.visit('one')
  assert.equal(cache.get('one').view?.app.build, 'build-1')
  assert.equal(cache.list.error, true)
})

test('an app deleted elsewhere disappears, by event or after a reconnect', async () => {
  for (const missed of [false, true]) {
    const storage = memory(), { server, cache } = await connected(storage)
    server.missing = true
    if (missed) { cache.connection(false); cache.connection(true) }
    else cache.changed({ app: 'one', deleted: true })
    await settle()
    assert.equal(cache.isDeleted('one'), true)
    assert.deepEqual(cache.list.rows, [])
    assert.equal(await storage.read('one'), undefined)
    assert.ok(!server.asked().some(call => call.startsWith('DELETE')))
  }
})

test('a list that could not be read is read again while the stream is open', async context => {
  context.mock.timers.enable({ apis: ['setTimeout'] })
  const server = host(), cache = new AppCache(server.network, memory())
  server.offline = true; cache.connection(true); await settle()
  assert.equal(cache.list.error, true); assert.equal(server.asked().length, 1)
  server.offline = false; context.mock.timers.tick(1000); await settle()
  assert.equal(cache.list.error, false); assert.equal(cache.list.rows?.length, 1)
  context.mock.timers.tick(3_600_000); await settle()
  assert.equal(server.asked().length, 1, 'then nothing is asked again')
})

test('an app made while the list is read is in the list', async () => {
  const server = host(), cache = new AppCache(server.network, memory())
  let release!: () => void
  server.missing = true; server.gate = new Promise(resolve => { release = resolve })
  cache.connection(true); await tick()
  server.missing = false; cache.changed(server.event())
  release(); await settle()
  assert.equal(cache.list.rows?.length, 1); assert.equal(cache.isDeleted('one'), false)
})

test('data saved while a reconnect reads the list reaches an app only stored on the device', async () => {
  const storage = memory(), { server } = await connected(storage)
  const cache = new AppCache(server.network, storage)
  cache.connection(true); await settle(); cache.connection(false)
  let release!: () => void
  server.gate = new Promise(resolve => { release = resolve })
  cache.connection(true); await tick()
  server.position = 5; cache.changed(server.event())
  release(); await settle()
  await cache.visit('one')
  assert.equal(cache.get('one').view?.app.position, 5)
})

test('a records replay finishing after a publish cannot restore the older build or title', async () => {
  const { server, cache } = await connected()
  let release!: () => void
  server.gate = new Promise(resolve => { release = resolve })
  server.position = 2; cache.changed(server.event()); await settle()
  server.gate = undefined; server.build = 'build-2'; server.title = 'New title'
  await cache.refresh('one')
  release(); await settle()
  assert.equal(cache.get('one').view?.app.build, 'build-2')
  assert.equal(cache.get('one').view?.app.title, 'New title')
  assert.equal(cache.get('one').view?.html, '<h1>build-2</h1>')
})


test('SDK lists reserved collection names through the durable cache', async () => {
  const { handleAppMessage } = await import('../src/apps/bridge.ts')
  const cache = new AppCache(async () => { throw Error('offline') }, memory())
  for (const collection of ['collections', 'status', 'changes']) {
    await cache.records('one').mutate([{ changeId: collection, operation: 'put', collection, id: 'n', value: { saved: true } }])
    const reply = await handleAppMessage({ channel: 'kami-app', id: collection, method: 'records.list', args: { collection, options: { limit: 1 } } }, 'one', cache.pageRequest('one'))
    assert.equal(reply?.error, undefined)
    assert.deepEqual((reply?.value as { value: unknown }[]).map(r => r.value), [{ saved: true }])
  }
})

test('SDK delete batch needs no page-selected chat and stays pending until Host receipts arrive', async () => {
  const { handleAppMessage } = await import('../src/apps/bridge.ts')
  const store = memory(), posts: unknown[] = []
  let allowed = false
  const changes = Array.from({ length: 21 }, (_, n) => ({ changeId: 'delete-' + n, operation: 'delete' as const, collection: 'items', id: String(n) }))
  const results = changes.map((c, n) => ({ changeId: c.changeId, operation: c.operation, position: n + 1, record: { collection: c.collection, id: c.id, value: {}, deleted: true, position: n + 1, updatedAt: 'now' } }))
  const network: AppRequest = async <T>(_path: string, options?: RequestInit): Promise<T> => {
    if (!options) return { changes: allowed ? results : [], position: allowed ? 21 : 0, more: false } as T
    posts.push(JSON.parse(String(options.body)))
    return (allowed ? { results } : { pending: true, approval: { id: 'approval', state: 'waiting' } }) as T
  }
  const cache = new AppCache(network, store)
  const reply = await handleAppMessage({ channel: 'kami-app', id: 'delete', method: 'records.mutate', args: { changes, chat: 'model-selected' } }, 'one', cache.pageRequest('one'))
  assert.equal(reply?.error, undefined)
  await cache.records('one').sync()
  assert.deepEqual(posts[0], { changes })
  assert.equal((await cache.records('one').status()).pending, 21)
  assert.deepEqual((await cache.records('one').status()).approval, { id: 'approval', state: 'waiting' })
  allowed = true
  cache.approvalsChanged()
  await tick(); await tick()
  assert.equal((await cache.records('one').status()).pending, 0)
  assert.equal((await cache.records('one').status()).approval, undefined)
  assert.equal((await store.records!.read('one'))!.position, 21)
})


test('an owner refusal syncs without a records position change', async () => {
  const store = memory()
  let refused = false
  const cache = new AppCache(async <T>(_path: string, options?: RequestInit): Promise<T> => {
    if (!options) return { changes: [], position: 0, more: false } as T
    if (refused) throw Object.assign(Error('refused'), { details: { error: 'app_record_approval_refused' } })
    return { pending: true, approval: { id: 'approval', state: 'waiting' } } as T
  }, store)
  await cache.records('one').mutate(Array.from({ length: 21 }, (_, n) => ({ changeId: String(n), operation: 'delete', collection: 'items', id: String(n) })))
  await cache.records('one').sync()
  refused = true
  cache.approvalsChanged()
  await tick(); await tick()
  assert.equal((await cache.records('one').status()).error, 'app_record_approval_refused')
  assert.equal((await store.records!.read('one'))!.queue.length, 1)
})

test('live calls use the Host transport while records remain local and app-bound', async () => {
  const calls: string[] = []
  const cache = new AppCache(async <T>(path: string) => { calls.push(path); return { value: 'Host answer' } as T }, memory())
  const page = cache.pageRequest('one')
  const post = { method: 'POST', body: '{}' }
  assert.deepEqual(await page('/v1/apps/one/ask', post), { value: 'Host answer' })
  await page('/v1/apps/one/fetch', post)
  assert.deepEqual(calls, ['/v1/apps/one/ask', '/v1/apps/one/fetch'])
  await assert.rejects(page('/v1/apps/two/ask', post))
  await assert.rejects(page('/v1/apps/one/fetch-permissions', post))
  await assert.rejects(cache.pageRequest('one', true)('/v1/apps/one/fetch', post))
  assert.deepEqual(await page('/v1/apps/one/records/collections'), { collections: [] })
  assert.equal(calls.length, 2)
})

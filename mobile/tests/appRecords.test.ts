import assert from 'node:assert/strict'
import { test } from 'node:test'
import { mkdtemp, readFile, writeFile, mkdir, rename, rm } from 'node:fs/promises'
import { join, dirname } from 'node:path'
import { tmpdir } from 'node:os'
import { spawn } from 'node:child_process'
import { once } from 'node:events'
import { createServer } from 'node:http'
import { mobileRecordStorage, type RecordDisk } from '../src/apps/records.ts'
import { AppRecords, type RecordMutation } from '../../frontend/src/apps/records.ts'
import { AppCache } from '../../frontend/src/apps/cache.ts'
import { handleAppMessage, type AppRequest } from '../../frontend/src/apps/bridge.ts'
import { sqlitePeer } from '../../frontend/tests/appRecordsSqlite.ts'

function disk(root: string): RecordDisk {
  return {
    read: async path => { try { return await readFile(join(root, path), 'utf8') } catch (error) { if ((error as NodeJS.ErrnoException).code === 'ENOENT') return; throw error } },
    write: async (path, bytes) => { const file = join(root, path); await mkdir(dirname(file), { recursive: true }); await writeFile(file + '.new', bytes); await rename(file + '.new', file) },
    remove: path => rm(join(root, path), { recursive: true, force: true }),
  }
}
const change = (changeId: string, value: Record<string, unknown>, operation: RecordMutation['operation'] = 'patch'): RecordMutation => ({ changeId, collection: 'meals', id: 'one', operation, value })

test('phone outboxes survive restart, merge offline fields, replay once and retain tombstones', async () => {
  const root = await mkdtemp(join(tmpdir(), 'kami-phone-records-')), host = sqlitePeer(join(root, 'host.sqlite'))
  try {
    const storage = (device: string) => mobileRecordStorage(disk(join(root, device)))
    const a = new AppRecords('app', host.request, storage('a')), b = new AppRecords('app', host.request, storage('b'))
    await a.mutate([change('seed', { name: 'Soup', kcal: 1 }, 'put')])
    await a.sync(); await b.sync(); host.offline(true)
    await a.mutate([change('name', { name: 'Ramen' })]); await b.mutate([change('kcal', { kcal: 640 })])
    const reopened = new AppRecords('app', host.request, storage('a'))
    assert.equal((await reopened.status()).pending, 1)
    host.offline(false); host.loseReply(); await assert.rejects(reopened.sync(), /lost acknowledgement/)
    await reopened.sync(); await b.sync(); await reopened.sync()
    for (const device of [reopened, b]) assert.deepEqual((await device.get('meals', 'one')).value, { name: 'Ramen', kcal: 640 })
    assert.equal(host.db.prepare('SELECT count(*) AS n FROM changes').get()!.n, 3)
    host.offline(true)
    await reopened.mutate([change('delete', {}, 'delete')]); await b.mutate([change('late', { name: 'Late' })])
    host.offline(false); await reopened.sync(); await b.sync(); await reopened.sync()
    assert.deepEqual(await b.list('meals'), [])
    assert.equal((await storage('a').read('app'))!.position, 5)
  } finally { host.close(); await rm(root, { recursive: true, force: true }) }
})

test('a killed phone process keeps every acknowledged mutation on disk', async () => {
  const root = await mkdtemp(join(tmpdir(), 'kami-phone-killed-'))
  let child: ReturnType<typeof spawn> | undefined
  try {
    const code = `import {mobileRecordStorage} from ${JSON.stringify(new URL('../src/apps/records.ts', import.meta.url).href)};
      import {AppRecords} from ${JSON.stringify(new URL('../../frontend/src/apps/records.ts', import.meta.url).href)};
      import {mkdir,writeFile,rename} from 'node:fs/promises';import {dirname,join} from 'node:path';
      const disk={read:async()=>undefined,write:async(path,bytes)=>{const f=join(${JSON.stringify(root)},path);await mkdir(dirname(f),{recursive:true});await writeFile(f+'.new',bytes);await rename(f+'.new',f)},remove:async()=>{},folder:p=>p};
      const store=new AppRecords('app',async()=>{throw Error('offline')},mobileRecordStorage(disk));
      await store.mutate([{changeId:'kept',operation:'put',collection:'meals',id:'one',value:{text:'saved'}}]);
      process.stdout.write('saved');process.stdin.resume();`
    child = spawn(process.execPath, ['--experimental-strip-types', '--input-type=module', '-e', code], { stdio: ['pipe', 'pipe', 'pipe'] })
    const [out] = await once(child.stdout!, 'data'); assert.equal(String(out), 'saved')
    const exited = once(child, 'exit'); child.kill('SIGKILL'); await exited
    const reopened = new AppRecords('app', async () => { throw Error('offline') }, mobileRecordStorage(disk(root)))
    assert.equal((await reopened.status()).pending, 1)
    assert.deepEqual((await reopened.get('meals', 'one')).value, { text: 'saved' })
  } finally { child?.kill(); await rm(root, { recursive: true, force: true }) }
})

test('bound mobile bridge isolates apps and accounts, notifies saves and rejects disk failure', async () => {
  const root = await mkdtemp(join(tmpdir(), 'kami-phone-isolation-'))
  try {
    const records = mobileRecordStorage(disk(join(root, 'account-a')))
    const offline: AppRequest = async () => { throw Error('offline') }
    const cache = new AppCache(offline, { records, read: async () => undefined, write: async () => {}, remove: async () => {} })
    let notified = 0
    const stop = cache.records('owned').watch(() => notified++)
    const send = (method: string, args: object, preview = false) => handleAppMessage({ channel: 'kami-app', id: 'request', method, args }, 'owned', cache.pageRequest('owned', preview), preview)
    const changes = [change('save', { text: 'private' }, 'put')]
    assert.ok((await send('records.mutate', { app: 'other', changes }))?.value)
    assert.ok(notified > 0); stop()
    assert.equal((await send('records.mutate', { changes }, true))?.code, 'read_only')
    assert.deepEqual(await cache.records('other').list('meals'), [])
    assert.deepEqual(await new AppRecords('owned', offline, mobileRecordStorage(disk(join(root, 'account-b')))).list('meals'), [])
    assert.equal((await send('records.get', { app: 'other', collection: 'meals', id: 'one' }))?.error, undefined)
    const brokenRoot = join(root, 'broken')
    await mkdir(brokenRoot)
    const failed = new AppRecords('failed', offline, mobileRecordStorage(disk(brokenRoot)))
    await failed.status()
    await rm(brokenRoot, { recursive: true }); await writeFile(brokenRoot, 'not a directory')
    await assert.rejects(failed.mutate(changes)); assert.equal((await failed.status()).pending, 0)
    await cache.records('owned').remove(); assert.equal(await records.read('owned'), undefined)
  } finally { await rm(root, { recursive: true, force: true }) }
})

test('a refused HTTP sync stays durable and visible through status after restart', async () => {
  const root = await mkdtemp(join(tmpdir(), 'kami-phone-refused-'))
  const server = createServer((request, response) => {
    response.setHeader('Content-Type', 'application/json')
    if (request.method === 'POST') { response.statusCode = 403; response.end(JSON.stringify({ error: 'app_record_approval_refused' })) }
    else response.end(JSON.stringify({ changes: [], position: 0, more: false }))
  })
  await new Promise<void>(resolve => server.listen(0, '127.0.0.1', resolve))
  try {
    const request: AppRequest = async <T>(path: string, options?: RequestInit) => {
      const response = await fetch('http://127.0.0.1:' + (server.address() as { port: number }).port + path, options)
      const body = await response.json()
      if (!response.ok) throw Object.assign(Error('refused'), { status: response.status, details: body })
      return body as T
    }
    const storage = mobileRecordStorage(disk(root)), records = new AppRecords('app', request, storage)
    await records.mutate([change('denied', { text: 'saved' }, 'put')]); await assert.rejects(records.sync())
    const reopened = new AppRecords('app', request, storage)
    assert.deepEqual(await reopened.status(), { pending: 1, refused: 1, error: 'app_record_approval_refused', approval: undefined })
    await reopened.sync(); assert.equal((await reopened.status()).pending, 1)
  } finally { await new Promise<void>(resolve => server.close(() => resolve())); await rm(root, { recursive: true, force: true }) }
})

test('native SDK watches run initially and after durable own saves and stop on unsubscribe', async () => {
  const { nativeStartScript } = await import('../src/apps/nativeBridge.ts')
  const { watchMobileRecords } = await import('../src/apps/records.ts')
  const { runInNewContext } = await import('node:vm')
  const { webcrypto } = await import('node:crypto')
  const root = await mkdtemp(join(tmpdir(), 'kami-phone-watches-'))
  const offline: AppRequest = async () => { throw Error('offline') }
  const cache = new AppCache(offline, { records: mobileRecordStorage(disk(root)), read: async () => undefined, write: async () => {}, remove: async () => {} })
  let stop = () => {}, stopPage = () => {}
  const requests = new Set<Promise<unknown>>()
  try {
    const source = await readFile(new URL('../../internal/apps/runtime.go', import.meta.url), 'utf8')
    const runtime = /const bridgeJS = `([\s\S]*?)`/.exec(source)![1]
    const window: any = { addEventListener: () => {}, parent: {}, kamiNative: {
      postMessage(text: string) {
        const work = handleAppMessage(JSON.parse(text), 'owned', cache.pageRequest('owned')).then(reply => {
          if (reply) window.kamiNative.onmessage({ data: JSON.stringify(reply) })
        })
        requests.add(work); void work.finally(() => requests.delete(work))
        return true
      },
    } }
    runInNewContext(nativeStartScript('<head><script>' + runtime + '</script></head>'), { window, crypto: webcrypto, setTimeout, clearTimeout })
    stop = watchMobileRecords(cache, 'owned', () => window.kamiNative.onmessage({ data: JSON.stringify({ channel: 'kami-app-records-changed' }) }), () => {})
    const snapshots: any[] = [], errors: unknown[] = []
    let initial!: () => void, saved!: () => void
    const first = new Promise<void>(resolve => { initial = resolve }), next = new Promise<void>(resolve => { saved = resolve })
    const collection = window.kami.records.collection('meals')
    stopPage = collection.watch({}, (rows: any[]) => { snapshots.push(JSON.parse(JSON.stringify(rows))); rows.length ? saved() : initial() }, (error: unknown) => errors.push(error))
    await first
    const row = await collection.put({ text: '汤 🍜' }, 'one')
    assert.equal(row.id, 'one'); await next
    assert.deepEqual(snapshots[0], [])
    assert.deepEqual(snapshots.at(-1)[0].value, { text: '汤 🍜' })
    assert.equal((await cache.records('owned').status()).pending, 1)
    assert.equal((await mobileRecordStorage(disk(root)).read('owned'))!.queue[0].changes[0].changeId.length, 36)
    stopPage(); const count = snapshots.length
    await collection.patch('one', { text: 'later' })
    await Promise.all([...requests])
    assert.equal(snapshots.length, count); assert.deepEqual(errors, [])
  } finally { stopPage(); stop(); await Promise.all([...requests]); await cache.records('owned').status(); await rm(root, { recursive: true, force: true }) }
})

test('phone reconnect and Host events replay from the persisted feed cursor', { timeout: 5000 }, async () => {
  const root = await mkdtemp(join(tmpdir(), 'kami-phone-reconnect-')), host = sqlitePeer(join(root, 'host.sqlite'))
  const storage = mobileRecordStorage(disk(join(root, 'phone'))), paths: string[] = []
  let cache: AppCache | undefined
  try {
    const remote = new AppRecords('app', host.request, mobileRecordStorage(disk(join(root, 'remote'))))
    await remote.mutate([change('seed', { name: 'Soup' }, 'put')]); await remote.sync()
    const phone = new AppRecords('app', host.request, storage)
    await phone.sync()
    const row = { id: 'app', title: 'Synthetic', type: 'other' as const, published: true, pinned: false, projectPath: '', updatedAt: '', build: 'one', position: 1 }
    const request: AppRequest = async <T>(path: string, options?: RequestInit) => {
      paths.push(path)
      if (path === '/v1/apps') return [{ ...row, position: Number(host.db.prepare('SELECT max(position) AS n FROM changes').get()!.n) }] as T
      return host.request<T>(path, options)
    }
    cache = new AppCache(request, { records: storage, read: async () => ({ view: { app: row, html: '<html></html>' }, shows: {} }), write: async () => {}, remove: async () => {} })
    await cache.ensure('app')
    const records = cache.records('app'); await records.status()
    function until(position: number) {
      return new Promise<void>(resolve => {
        const stop = records.watch(() => { if (records.position >= position) { stop(); resolve() } })
      })
    }
    await remote.mutate([change('second', { name: 'Ramen' })]); await remote.sync()
    const connected = until(2); cache.connection(true); await connected; cache.connection(false)
    assert.equal((await records.get('meals', 'one')).value.name, 'Ramen')
    assert.ok(paths.some(path => path.includes('/changes?after=1&')))
    assert.equal((await storage.read('app'))!.position, 2)
    await remote.mutate([change('third', { kcal: 640 })]); await remote.sync()
    const changed = until(3); cache.changed({ app: 'app', build: 'one', position: 3 }); await changed
    assert.ok(paths.some(path => path.includes('/changes?after=2&')))
    assert.deepEqual((await records.get('meals', 'one')).value, { name: 'Ramen', kcal: 640 })
  } finally { cache?.connection(false); host.close(); await rm(root, { recursive: true, force: true }) }
})

import assert from 'node:assert/strict'
import { test } from 'node:test'
import { mkdtemp, readFile, writeFile, rm } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { AppRecords, type RecordSnapshot, type RecordStorage, type RecordMutation } from '../src/apps/records.ts'
import { handleAppMessage } from '../src/apps/bridge.ts'

async function disk() {
  const dir = await mkdtemp(join(tmpdir(), 'kami-records-'))
  const storage: RecordStorage = {
    read: async id => { try { return JSON.parse(await readFile(join(dir, encodeURIComponent(id)), 'utf8')) } catch (e) { if ((e as NodeJS.ErrnoException).code === 'ENOENT') return; throw e } },
    write: async (id, state) => { await writeFile(join(dir, encodeURIComponent(id)), JSON.stringify(state)) },
    remove: async id => { await rm(join(dir, encodeURIComponent(id)), { force: true }) },
  }
  return { storage, close: () => rm(dir, { recursive: true, force: true }) }
}
const change = (changeId: string, value: Record<string, unknown>, operation: RecordMutation['operation'] = 'patch'): RecordMutation => ({ changeId, collection: 'meals', id: 'one', operation, value })

test('offline fields and exact retry survive closing the client; replay preserves both devices', async () => {
  const d = await disk()
  try {
    const offline = async <T>(): Promise<T> => { throw Error('offline') }
    const a = new AppRecords('app', offline, d.storage)
    await a.mutate([change('a', { name: 'Ramen' }, 'put')])
    assert.equal((await a.status()).pending, 1)
    const sent: unknown[] = []
    const feed = [
      { changeId: 'b', operation: 'patch', position: 1, record: { collection: 'meals', id: 'one', value: { kcal: 640 }, deleted: false, position: 1, updatedAt: 'now' } },
      { changeId: 'a', operation: 'put', position: 2, record: { collection: 'meals', id: 'one', value: { kcal: 640, name: 'Ramen' }, deleted: false, position: 2, updatedAt: 'now' } },
    ]
    const network = async <T>(path: string, options?: RequestInit): Promise<T> => {
      if (options?.method === 'POST') { sent.push(JSON.parse(String(options.body))); return { results: [feed[1]], position: 2 } as T }
      const after = Number(new URL(path, 'https://kami.invalid').searchParams.get('after'))
      return { changes: feed.filter(r => r.position > after), position: 2, more: false } as T
    }
    const restarted = new AppRecords('app', network, d.storage)
    await restarted.sync()
    assert.deepEqual(sent, [{ changes: [change('a', { name: 'Ramen' }, 'put')] }])
    assert.deepEqual((await restarted.get('meals', 'one')).value, { kcal: 640, name: 'Ramen' })
    assert.equal((await d.storage.read('app'))?.position, 2)
    assert.equal((await restarted.status()).pending, 0)
  } finally { await d.close() }
})

test('deletion beats pending edits, refused writes remain visible and queued', async () => {
  const d = await disk()
  try {
    const records = new AppRecords('app', async <T>(path: string, options?: RequestInit): Promise<T> => {
      if (options) throw Object.assign(Error('record_too_large'), { code: 'record_too_large', status: 413 })
      return { changes: [{ position: 1, record: { collection: 'meals', id: 'one', value: {}, deleted: true, position: 1, updatedAt: 'now' } }], position: 1, more: false } as T
    }, d.storage)
    await records.mutate([change('a', { name: 'edit' })])
    await assert.rejects(records.sync())
    assert.equal((await records.status()).pending, 1)
    assert.equal((await records.status()).error, 'record_too_large')
    // A later pull still applies the tombstone while retaining the refused mutation.
    const state = await d.storage.read('app') as RecordSnapshot
    state.records = [{ collection: 'meals', id: 'one', value: {}, deleted: true, position: 1, updatedAt: 'now' }]
    await d.storage.write('app', state)
    const restarted = new AppRecords('app', async () => { throw Error('offline') }, d.storage)
    assert.deepEqual(await restarted.list('meals'), [])
    await assert.rejects(restarted.get('meals', 'one'))
  } finally { await d.close() }
})

test('storage refusal rejects acknowledgement; concurrent saves lose nothing', async () => {
  const d = await disk()
  try {
    const records = new AppRecords('app', async () => { throw Error('offline') }, d.storage)
    await Promise.all(Array.from({ length: 25 }, (_, i) => records.mutate([change(String(i), { ['f' + i]: i })])))
    assert.equal((await records.status()).pending, 25)
    assert.equal(Object.keys((await records.get('meals', 'one')).value).length, 25)
    const broken = new AppRecords('broken', async () => { throw Error('offline') }, { ...d.storage, write: async () => { throw Error('disk full') } })
    await assert.rejects(broken.mutate([change('x', {})]), /disk full/)
    assert.equal((await broken.status()).pending, 0)
  } finally { await d.close() }
})

test('bridge binds records to its app, encodes path components, removes legacy data and surfaces errors', async () => {
  const paths: string[] = []
  const request = async <T>(path: string): Promise<T> => { paths.push(path); return { records: [] } as T }
  const send = (method: string, args = {}, preview = false) => handleAppMessage({ channel: 'kami-app', id: 'request', method, args }, 'owned', request, preview)
  assert.deepEqual((await send('records.list', { app: 'other', collection: '../other', options: { limit: 20 } }))?.value, [])
  assert.equal(paths[0], '/v1/apps/owned/records?collection=..%2Fother&limit=20')
  assert.ok((await send('data.read'))?.error)
  assert.ok((await send('data.write'))?.error)
  assert.equal((await send('records.mutate', { changes: [] }, true))?.code, 'read_only')
})

test('offline queries retain empty collections and follow Host null and sort semantics', async () => {
  const d = await disk()
  try {
    const records = new AppRecords('app', async () => { throw Error('offline') }, d.storage)
    await records.mutate([
      { changeId: 'a', operation: 'put', collection: 'meals', id: 'a', value: { kcal: 5, name: null } },
      { changeId: 'b', operation: 'put', collection: 'meals', id: 'b', value: { kcal: 5 } },
      { changeId: 'c', operation: 'put', collection: 'meals', id: 'c', value: { kcal: 10, name: 'Soup' } },
    ])
    assert.deepEqual((await records.list('meals', { where: { name: null }, orderBy: '-kcal' })).map(r => r.id), ['a', 'b'])
    assert.deepEqual((await records.list('meals', { where: { kcal: { gte: 5 } }, orderBy: '-kcal', offset: 1, limit: 1 })).map(r => r.id), ['a'])
    await records.mutate(['a', 'b', 'c'].map(id => ({ changeId: 'delete-' + id, operation: 'delete', collection: 'meals', id })))
    assert.deepEqual(await records.list('meals'), [])
    assert.deepEqual(await records.collections(), ['meals'])
  } finally { await d.close() }
})

test('exact retries deduplicate locally and overlapping batches keep their atomic body', async () => {
  const d = await disk()
  try {
    const records = new AppRecords('app', async () => { throw Error('offline') }, d.storage)
    const a = change('a', { name: 'first' }, 'put'), b = change('b', { kcal: 640 })
    await records.mutate([a]); await records.mutate([a])
    assert.equal((await records.status()).pending, 1)
    await records.mutate([a, b])
    assert.deepEqual((await d.storage.read('app'))!.queue.map(batch => batch.changes), [[a], [a, b]])
  } finally { await d.close() }
})

test('HTTP API errors retain their stable Host error, and malformed methods still get a reply', async () => {
  const reply = await handleAppMessage({ channel: 'kami-app', id: 'error', method: 'records.get', args: { collection: 'meals', id: 'one' } }, 'app', async () => { throw Object.assign(Error('app_record_too_large'), { status: 413, details: { error: 'app_record_too_large' } }) })
  assert.equal(reply?.code, 'app_record_too_large')
  const malformed = await handleAppMessage({ channel: 'kami-app', id: 'malformed', method: 7 }, 'app', async () => { throw Error('unused') })
  assert.equal(malformed?.code, 'request_failed')
})

test('an approval response retains the exact atomic batch and a refusal remains visible after restart', async () => {
  const d = await disk()
  try {
    const changes = Array.from({ length: 21 }, (_, n) => ({ changeId: 'delete-' + n, operation: 'delete' as const, collection: 'meals', id: String(n) }))
    const records = new AppRecords('app', async <T>(_path: string, options?: RequestInit): Promise<T> => {
      if (!options) return { changes: [], position: 0, more: false } as T
      assert.deepEqual(JSON.parse(String(options.body)), { changes })
      return { pending: true, approval: { id: 'approval', state: 'waiting' } } as T
    }, d.storage)
    await records.mutate(changes); await records.sync()
    assert.equal((await records.status()).pending, 21)
    assert.deepEqual((await records.status()).approval, { id: 'approval', state: 'waiting' })
    const restarted = new AppRecords('app', async <T>(_path: string, options?: RequestInit): Promise<T> => {
      if (!options) return { changes: [], position: 0, more: false } as T
      assert.deepEqual(JSON.parse(String(options.body)), { changes })
      throw Object.assign(Error('app_record_approval_refused'), { status: 409, details: { error: 'app_record_approval_refused' } })
    }, d.storage)
    await assert.rejects(restarted.sync())
    assert.equal((await restarted.status()).error, 'app_record_approval_refused')
    assert.equal((await restarted.status()).pending, 21)
  } finally { await d.close() }
})


test('discarding a refusal acknowledges only a durable save and preserves it on disk failure', async () => {
  const d = await disk()
  try {
    const initial: RecordSnapshot = { position: 0, records: [], queue: [{ changes: [change('denied', { name: 'kept' }, 'put')], refusal: 'record_too_large' }], error: 'record_too_large' }
    await d.storage.write('app', initial)
    const broken = new AppRecords('app', async () => { throw Error('offline') }, { ...d.storage, write: async () => { throw Error('disk full') } })
    await assert.rejects(broken.discardRefused(), /disk full/)
    assert.equal((await broken.status()).refused, 1)
    assert.deepEqual((await broken.get('meals', 'one')).value, { name: 'kept' })
    assert.deepEqual(await d.storage.read('app'), initial)
  } finally { await d.close() }
})

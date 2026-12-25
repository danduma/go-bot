import assert from 'node:assert/strict'
import { test } from 'node:test'
import { mkdtemp, readFile, writeFile, rm, rename } from 'node:fs/promises'
import { join } from 'node:path'
import { tmpdir } from 'node:os'
import { spawn } from 'node:child_process'
import { once } from 'node:events'
import { AppRecords, type RecordStorage } from '../src/apps/records.ts'
import type { AppRequest } from '../src/apps/bridge.ts'
import { sqlitePeer } from './appRecordsSqlite.ts'

function storage(dir: string): RecordStorage {
  return {
    read: async id => { try { return JSON.parse(await readFile(join(dir, id), 'utf8')) } catch (e) { if ((e as NodeJS.ErrnoException).code === 'ENOENT') return; throw e } },
    write: async (id, value) => { await writeFile(join(dir, id + '.tmp'), JSON.stringify(value)); await rename(join(dir, id + '.tmp'), join(dir, id)) },
    remove: async id => { await rm(join(dir, id), { force: true }) },
  }
}
test('two durable devices merge offline fields, replay once after a lost reply, and keep tombstones', async () => {
  const dir = await mkdtemp(join(tmpdir(), 'kami-sync-')), peer = sqlitePeer(join(dir, 'host.sqlite'))
  try {
    const a = new AppRecords('a', peer.request, storage(dir)), b = new AppRecords('b', peer.request, storage(dir))
    await a.mutate([{ changeId: 'seed', operation: 'put', collection: 'meals', id: 'one', value: { name: 'initial', kcal: 1 } }]); await a.sync(); await b.sync()
    peer.offline(true)
    await a.mutate([{ changeId: 'a', operation: 'patch', collection: 'meals', id: 'one', value: { name: 'Ramen' } }])
    await b.mutate([{ changeId: 'b', operation: 'patch', collection: 'meals', id: 'one', value: { kcal: 640 } }])
    peer.offline(false); peer.loseReply()
    await assert.rejects(a.sync(), /lost acknowledgement/)
    const restarted = new AppRecords('a', peer.request, storage(dir))
    await restarted.sync(); await b.sync(); await restarted.sync()
    for (const device of [restarted, b]) assert.deepEqual((await device.get('meals', 'one')).value, { name: 'Ramen', kcal: 640 })
    assert.equal(peer.db.prepare('SELECT count(*) AS n FROM changes').get()!.n, 3)
    peer.offline(true)
    await restarted.mutate([{ changeId: 'delete', operation: 'delete', collection: 'meals', id: 'one' }])
    await b.mutate([{ changeId: 'late', operation: 'patch', collection: 'meals', id: 'one', value: { name: 'late edit' } }])
    peer.offline(false); await restarted.sync(); await b.sync(); await restarted.sync()
    assert.deepEqual(await b.list('meals'), [])
    assert.deepEqual(await restarted.list('meals'), [])
    assert.equal((await storage(dir).read('a'))!.position, 5)
  } finally { peer.close(); await rm(dir, { recursive: true, force: true }) }
})

test('a process killed after the durable acknowledgement loses no queued records', async () => {
  const dir = await mkdtemp(join(tmpdir(), 'kami-killed-'))
  let child: ReturnType<typeof spawn> | undefined
  try {
    const moduleURL = new URL('../src/apps/records.ts', import.meta.url).href
    const code = `import {AppRecords} from ${JSON.stringify(moduleURL)};import {writeFile} from 'node:fs/promises';
      const records=new AppRecords('app',async()=>{throw Error('offline')},{read:async()=>undefined,write:async(id,value)=>writeFile(${JSON.stringify(join(dir, 'app'))},JSON.stringify(value)),remove:async()=>{}});
      await records.mutate([{changeId:'durable',operation:'put',collection:'notes',id:'one',value:{note:'kept'}}]);
      process.stdout.write('saved\\n');process.stdin.resume();`
    child = spawn(process.execPath, ['--experimental-strip-types', '--input-type=module', '-e', code], { stdio: ['pipe', 'pipe', 'pipe'] })
    const [out] = await once(child.stdout!, 'data')
    assert.match(String(out), /saved/)
    const exited = once(child, 'exit'); child.kill('SIGKILL'); await exited
    const reopened = new AppRecords('app', async () => { throw Error('offline') }, storage(dir))
    assert.equal((await reopened.status()).pending, 1)
    assert.deepEqual((await reopened.get('notes', 'one')).value, { note: 'kept' })
  } finally { child?.kill(); await rm(dir, { recursive: true, force: true }) }
})

test('changes behind a refused batch still sync, and the refusal stays visible', async () => {
  const dir = await mkdtemp(join(tmpdir(), 'kami-refused-')), peer = sqlitePeer(join(dir, 'host.sqlite'))
  try {
    let answer: 'wait' | 'refuse' = 'wait'
    const request: AppRequest = async <T>(path: string, options?: RequestInit): Promise<T> => {
      if (String(options?.body ?? '').includes('"delete"')) {
        if (answer === 'wait' || String(options!.body).includes('again-')) return { pending: true, approval: { id: 'approval', state: 'waiting' } } as T
        throw Object.assign(Error('refused'), { status: 403, details: { error: 'app_record_approval_refused' } })
      }
      return peer.request<T>(path, options)
    }
    const phone = new AppRecords('phone', request, storage(dir)), other = new AppRecords('other', peer.request, storage(dir))
    const ids = Array.from({ length: 21 }, (_, n) => String(n))
    await phone.mutate(ids.map(id => ({ changeId: 'put-' + id, operation: 'put', collection: 'meals', id, value: {} }))); await phone.sync()
    await phone.mutate(ids.map(id => ({ changeId: 'delete-' + id, operation: 'delete', collection: 'meals', id }))); await phone.sync()
    await phone.mutate([{ changeId: 'note', operation: 'put', collection: 'notes', id: 'one', value: { text: 'after' } }])
    answer = 'refuse'
    await assert.rejects(phone.sync(), /refused/)
    await other.sync()
    assert.deepEqual((await other.get('notes', 'one')).value, { text: 'after' })
    assert.equal((await other.list('meals')).length, 21)
    assert.deepEqual(await phone.status(), { pending: 21, refused: 21, error: 'app_record_approval_refused', approval: undefined })
    // Another request that waits for the owner does not hide the refusal.
    await phone.mutate(ids.map(id => ({ changeId: 'again-' + id, operation: 'delete', collection: 'meals', id }))); await phone.sync()
    assert.deepEqual(await phone.status(), { pending: 42, refused: 21, error: 'app_record_approval_refused', approval: { id: 'approval', state: 'waiting' } })
    await phone.discardRefused()
    assert.deepEqual(await phone.status(), { pending: 21, error: undefined, approval: { id: 'approval', state: 'waiting' } })
    assert.equal((await storage(dir).read('phone'))!.queue[0].changes[0].changeId, 'again-0')
  } finally { peer.close(); await rm(dir, { recursive: true, force: true }) }
})

test('discarding a durable refusal restores denied data and keeps later offline edits without retrying', async () => {
  const dir = await mkdtemp(join(tmpdir(), 'kami-discard-')), peer = sqlitePeer(join(dir, 'host.sqlite'))
  try {
    let deletes = 0
    const request: AppRequest = async <T>(path: string, options?: RequestInit): Promise<T> => {
      if (String(options?.body ?? '').includes('"delete"')) {
        deletes++
        throw Object.assign(Error('refused'), { status: 403, details: { error: 'app_record_approval_refused' } })
      }
      return peer.request<T>(path, options)
    }
    const records = new AppRecords('app', request, storage(dir))
    const ids = Array.from({ length: 21 }, (_, n) => String(n))
    await records.mutate(ids.map(id => ({ changeId: 'seed-' + id, operation: 'put', collection: 'meals', id, value: { name: 'original', kcal: 1 } })))
    await records.sync()
    await records.mutate(ids.map(id => ({ changeId: 'delete-' + id, operation: 'delete', collection: 'meals', id })))
    await assert.rejects(records.sync(), /refused/)
    await records.mutate([{ changeId: 'later', operation: 'patch', collection: 'meals', id: '0', value: { kcal: 640 } }])
    const reopened = new AppRecords('app', request, storage(dir))
    await reopened.sync()
    assert.equal(deletes, 1, 'a persisted refusal must not be silently retried')
    assert.equal((await reopened.status()).error, 'app_record_approval_refused')
    assert.equal((await reopened.status()).refused, 21)
    peer.offline(true)
    await reopened.mutate([{ changeId: 'offline', operation: 'patch', collection: 'meals', id: '1', value: { name: 'later offline edit' } }])
    await reopened.discardRefused()
    const recovered = new AppRecords('app', request, storage(dir))
    assert.equal((await recovered.list('meals')).length, 21)
    assert.deepEqual((await recovered.get('meals', '0')).value, { name: 'original', kcal: 640 })
    assert.deepEqual((await recovered.get('meals', '1')).value, { name: 'later offline edit', kcal: 1 })
    assert.equal((await recovered.status()).pending, 1)
    assert.equal((await recovered.status()).error, undefined)
    peer.offline(false); await recovered.sync()
    assert.equal(deletes, 1)
    assert.equal((await recovered.status()).pending, 0)
    assert.equal(peer.db.prepare('SELECT count(*) AS n FROM records WHERE deleted=0').get()!.n, 21)
  } finally { peer.close(); await rm(dir, { recursive: true, force: true }) }
})

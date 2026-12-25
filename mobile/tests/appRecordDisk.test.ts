import assert from 'node:assert/strict'
import { test } from 'node:test'
import { mkdtemp, readFile, rm } from 'node:fs/promises'
import { join } from 'node:path'
import { homedir } from 'node:os'
import { spawn } from 'node:child_process'
import { once } from 'node:events'
import { expoRecordDisk } from './appRecordDiskFixture.ts'
import { mobileRecordStorage } from '../src/apps/records.ts'
import { AppRecords, type RecordMutation } from '../../frontend/src/apps/records.ts'

const offline = async () => { throw Error('offline') }
const change = (changeId: string): RecordMutation => ({ changeId, collection: 'notes', id: changeId, operation: 'put', value: { text: changeId } })

test('installed Expo iOS overwrite removes its destination before moving', async () => {
  const source = await readFile(new URL('../node_modules/expo-file-system/ios/FileSystemPath.swift', import.meta.url), 'utf8')
  const move = source.slice(source.indexOf('func move('), source.indexOf('func getRenamedUrl('))
  assert.match(move, /options.overwrite[\s\S]*removeItem\(at: destinationUrl\)[\s\S]*moveItem\(at: url, to: destinationUrl\)/)
})

for (const step of ['backup-removed', 'primary-removed', 'primary-replaced', 'acknowledged']) {
  test(`phone records survive SIGKILL at Expo ${step}`, { timeout: 15000 }, async () => {
    const root = await mkdtemp(join(homedir(), 'kami-app3-crash-'))
    let child: ReturnType<typeof spawn> | undefined
    try {
      const storage = mobileRecordStorage(await expoRecordDisk(root))
      const original = new AppRecords('app', offline, storage)
      await original.mutate([change('first')])
      await original.mutate([change('second')])
      const snapshot = (await storage.read('app'))!
      await storage.write('app', { ...snapshot, position: 7 })
      const code = `
        import {expoRecordDisk} from ${JSON.stringify(new URL('./appRecordDiskFixture.ts', import.meta.url).href)};
        import {mobileRecordStorage} from ${JSON.stringify(new URL('../src/apps/records.ts', import.meta.url).href)};
        import {AppRecords} from ${JSON.stringify(new URL('../../frontend/src/apps/records.ts', import.meta.url).href)};
        const crash = point => { if (point === ${JSON.stringify(step)}) process.kill(process.pid, 'SIGKILL') };
        const storage = mobileRecordStorage(await expoRecordDisk(${JSON.stringify(root)}, crash));
        const records = new AppRecords('app', async()=>{throw Error('offline')}, storage);
        await records.mutate([${JSON.stringify(change('third'))}]);
        crash('acknowledged');`
      child = spawn(process.execPath, ['--experimental-strip-types', '--input-type=module', '-e', code], { stdio: ['ignore', 'ignore', 'pipe'] })
      let stderr = ''; child.stderr!.on('data', chunk => { stderr += chunk })
      const [exit, signal] = await once(child, 'exit')
      assert.equal(signal, 'SIGKILL', `child exited ${exit}: ${stderr}`)
      const reopenedStorage = mobileRecordStorage(await expoRecordDisk(root))
      const reopened = new AppRecords('app', offline, reopenedStorage)
      const expected = step === 'primary-replaced' || step === 'acknowledged' ? ['first', 'second', 'third'] : ['first', 'second']
      assert.equal((await reopened.status()).pending, expected.length)
      assert.equal(reopened.position, 7)
      assert.deepEqual((await reopened.list('notes')).map(row => row.id), expected)
      assert.deepEqual((await reopenedStorage.read('app'))!.queue.flatMap(batch => batch.changes.map(c => c.changeId)), expected)
      // A subsequent save also survives restart after recovery from the gap.
      await reopened.mutate([change('fourth')])
      const again = new AppRecords('app', offline, mobileRecordStorage(await expoRecordDisk(root)))
      assert.equal((await again.status()).pending, expected.length + 1)
      await again.remove()
      assert.equal(await reopenedStorage.read('app'), undefined)
    } finally { child?.kill(); await rm(root, { recursive: true, force: true }) }
  })
}

test('phone can discard a refused large delete offline and keep later saves across native disk recovery', async () => {
  const root = await mkdtemp(join(homedir(), 'kami-app3-refusal-'))
  try {
    const storage = mobileRecordStorage(await expoRecordDisk(root))
    const ids = Array.from({ length: 21 }, (_, n) => String(n))
    const rows = ids.map(id => ({ collection: 'notes', id, value: { text: 'original' }, deleted: false, position: 1, updatedAt: '' }))
    await storage.write('app', { records: rows, position: 1, queue: [] })
    let posts = 0
    const request = async <T>(_path: string, options?: RequestInit): Promise<T> => {
      if (options?.method === 'POST') {
        posts++
        throw Object.assign(Error('refused'), { status: 403, details: { error: 'app_record_approval_refused' } })
      }
      return { changes: [], position: 1, more: false } as T
    }
    const records = new AppRecords('app', request, storage)
    await records.mutate(ids.map(id => ({ changeId: 'delete-' + id, operation: 'delete', collection: 'notes', id })))
    await assert.rejects(records.sync(), /refused/)
    await records.sync()
    assert.equal(posts, 1)
    const reopened = new AppRecords('app', offline, mobileRecordStorage(await expoRecordDisk(root)))
    await reopened.mutate([{ changeId: 'later', operation: 'patch', collection: 'notes', id: '0', value: { text: 'later' } }])
    let notices = 0
    const stop = reopened.watch(() => notices++)
    await reopened.discardRefused(); stop()
    assert.equal(notices, 1)
    const recovered = new AppRecords('app', offline, mobileRecordStorage(await expoRecordDisk(root)))
    assert.equal((await recovered.list('notes')).length, 21)
    assert.deepEqual((await recovered.get('notes', '0')).value, { text: 'later' })
    assert.deepEqual((await recovered.get('notes', '1')).value, { text: 'original' })
    assert.deepEqual(await recovered.status(), { pending: 1, error: undefined, approval: undefined })
  } finally { await rm(root, { recursive: true, force: true }) }
})

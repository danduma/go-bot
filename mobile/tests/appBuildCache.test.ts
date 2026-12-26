import assert from 'node:assert/strict'
import { test } from 'node:test'
import { createServer } from 'node:http'
import { mkdtemp, readFile, mkdir, writeFile, rm } from 'node:fs/promises'
import { join } from 'node:path'
import { createHash } from 'node:crypto'
import { MobileAppCache } from '../src/apps/cache.ts'
import { AppLibrary } from '../src/apps/library.ts'
import type { BuildDisk } from '../src/apps/download.ts'
import type { AppStorage } from '../../frontend/src/apps/cache.ts'
import type { AppRequest } from '../../frontend/src/apps/bridge.ts'

async function fixture(pinned: boolean) {
  const root = await mkdtemp(join(import.meta.dirname, 'app-cache-'))
  const disk: BuildDisk = {
    read: async path => { try { return new Uint8Array(await readFile(join(root, path))) } catch (error) { if ((error as NodeJS.ErrnoException).code === 'ENOENT') return; throw error } },
    write: async (path, value) => { await mkdir(join(root, path, '..'), { recursive: true }); await writeFile(join(root, path), value) },
    remove: path => rm(join(root, path), { recursive: true, force: true }),
    folder: path => join(root, path),
  }
  const hash = (value: Uint8Array) => createHash('sha256').update(value).digest('hex')
  let version = 'one', calls: string[] = [], messages: string[] = [], refuseMessage = false
  let messageGate: Promise<void> | undefined, releaseMessage: (() => void) | undefined, messageArrived: (() => void) | undefined
  const row = () => ({ id: 'app', title: 'Synthetic app', type: 'other', projectPath: '', published: true, pinned, updatedAt: '', build: version, position: 0, chat: 'app-chat' })
  const server = createServer((req, res) => {
    const path = req.url!; calls.push(path)
    const content = new TextEncoder().encode('<html>' + version + '</html>')
    res.setHeader('content-type', 'application/json')
    if (path === '/v1/sessions/app-chat/messages') {
      let body = ''
      req.on('data', chunk => { body += chunk })
      req.on('end', async () => {
        messageArrived?.()
        await messageGate
        if (refuseMessage) { res.statusCode = 503; res.end('{}'); return }
        messages.push(JSON.parse(body).content)
        res.end(JSON.stringify({ messageId: 'accepted' }))
      })
    } else if (path === '/v1/apps/app/undo') { version = 'one'; res.end(JSON.stringify(row())) }
    else if (req.method === 'DELETE') { res.statusCode = 202; res.end(JSON.stringify({ pending: true, approval: { id: 'request' } })) }
    else if (path === '/v1/apps') res.end(JSON.stringify([row()]))
    else if (path === '/v1/apps/app/view') res.end(JSON.stringify({ app: row(), html: '<html>fixture</html>' }))
    else if (path.includes('/files/')) res.end(content)
    else if (path.includes('/builds/')) res.end(JSON.stringify({ id: path.endsWith('/current') ? version : path.split('/').at(-1), bytes: content.length, files: [{ path: 'index.html', size: content.length, sha256: hash(content) }] }))
    else if (path.startsWith('/v1/apps/app/records/changes?')) res.end(JSON.stringify({ changes: [], position: 0, more: false }))
    else { res.statusCode = 404; res.end('{}') }
  })
  await new Promise<void>(resolve => server.listen(0, '127.0.0.1', resolve))
  const base = 'http://127.0.0.1:' + (server.address() as { port: number }).port
  const request: AppRequest = async <T>(path: string, options?: RequestInit) => {
    const response = await fetch(base + path, options)
    if (!response.ok) throw Object.assign(Error('request failed'), { status: response.status })
    return response.json() as Promise<T>
  }
  const storage: AppStorage = {
    records: {
      read: async id => { const value = await disk.read('records/' + id); return value ? JSON.parse(new TextDecoder().decode(value)) : undefined },
      write: (id, value) => disk.write('records/' + id, new TextEncoder().encode(JSON.stringify(value))),
      remove: id => disk.remove('records/' + id),
    },
    read: async id => { const value = await disk.read('metadata/' + id); return value ? JSON.parse(new TextDecoder().decode(value)) : undefined },
    write: (id, value) => disk.write('metadata/' + id, new TextEncoder().encode(JSON.stringify(value))),
    remove: id => disk.remove('metadata/' + id),
  }
  const builds = new AppLibrary(disk, async (id, build, path) => new Uint8Array(await (await fetch(base + '/v1/apps/' + id + '/builds/' + build + '/files/' + path)).arrayBuffer()), hash)
  const cache = new MobileAppCache(request, storage, builds)
  const until = (predicate: () => boolean) => new Promise<void>((resolve, reject) => {
    const timer = setTimeout(() => { unsubscribe(); reject(Error('build did not arrive')) }, 3000)
    const check = () => { if (predicate()) { clearTimeout(timer); unsubscribe(); resolve() } }
    const unsubscribe = builds.subscribe('app', check)
    check()
  })
  return { root, cache, builds, disk, calls, messages, until,
    holdMessage: () => {
      messageGate = new Promise<void>(resolve => { releaseMessage = resolve })
      return new Promise<void>(resolve => { messageArrived = resolve })
    },
    releaseMessage: () => releaseMessage?.(),
    send: (content: string, chat: string) => request('/v1/sessions/' + chat + '/messages', { method: 'POST', body: JSON.stringify({ content }) }),
    refuse: (value: boolean) => { refuseMessage = value }, version: (value: string) => { version = value }, cleanup: async () => { cache.connection(false); await new Promise<void>((resolve, reject) => server.close(error => error ? reject(error) : resolve())); await rm(root, { recursive: true, force: true }) } }
}

test('a pinned app downloads in the background; its second open makes no request', async () => {
  const f = await fixture(true)
  try {
    await f.cache.apps()
    await f.until(() => f.builds.get('app').build === 'one')
    await f.cache.visit('app'); await f.cache.ensure('app')
    const count = f.calls.length
    await f.cache.visit('app')
    assert.equal(f.calls.length, count)
    assert.equal(await readFile(join(f.builds.get('app').folder!, 'index.html'), 'utf8'), '<html>one</html>')
  } finally { await f.cleanup() }
})

test('an opened unpinned app receives Host updates without interrupting its page', async () => {
  const f = await fixture(false)
  try {
    await f.cache.apps()
    assert.equal(f.calls.some(path => path.includes('/files/')), false)
    await f.cache.visit('app')
    const release = f.cache.hold('app'), releaseBuild = f.builds.hold('app')
    const old = f.builds.get('app').folder
    f.version('two')
    f.cache.changed({ app: 'app', build: 'two', position: 0 })
    await f.until(() => f.builds.get('app').ready === 'two' && !f.builds.get('app').progress)
    assert.equal(f.builds.get('app').folder, old)
    assert.equal(await readFile(join(old!, 'index.html'), 'utf8'), '<html>one</html>')
    release(); releaseBuild()
    await f.cache.visit('app')
    assert.equal(f.builds.get('app').build, 'two')
  } finally { await f.cleanup() }
})

test('a Host deletion clears both cached metadata and complete build files', async () => {
  const f = await fixture(false)
  try {
    await f.cache.visit('app'); await f.cache.ensure('app')
    f.cache.changed({ app: 'app', deleted: true })
    await f.until(() => !f.builds.get('app').folder)
    assert.equal(await f.disk.read('app/current.json'), undefined)
    assert.equal(await f.disk.read('metadata/app'), undefined)
  } finally { await f.cleanup() }
})


test('a change sent from inside the app switches the next build, once', async () => {
  const f = await fixture(false)
  try {
    await f.cache.visit('app')
    const release = f.builds.hold('app')
    assert.equal(await f.cache.requestChange('app', '  group it by day  ', f.send), true)
    assert.deepEqual(f.messages, ['group it by day'], "the app's own chat knows which app it is about")
    f.version('two')
    f.cache.changed({ app: 'app', build: 'two', position: 0 })
    await f.until(() => f.builds.get('app').build === 'two' && !f.builds.get('app').progress)
    assert.equal(f.builds.get('app').ready, undefined)
    f.version('three')
    f.cache.changed({ app: 'app', build: 'three', position: 0 })
    await f.until(() => f.builds.get('app').ready === 'three' && !f.builds.get('app').progress)
    assert.equal(f.builds.get('app').build, 'two')
    release()
  } finally { await f.cleanup() }
})

test('opening the change action without sending, or a failed send, never arms a switch', async () => {
  const f = await fixture(false)
  try {
    await f.cache.visit('app')
    const release = f.builds.hold('app')
    assert.equal(await f.cache.requestChange('app', '   ', f.send), false)
    assert.equal(f.messages.length, 0)
    f.refuse(true)
    await assert.rejects(f.cache.requestChange('app', 'group it by day', f.send), /request failed/)
    f.version('two')
    f.cache.changed({ app: 'app', build: 'two', position: 0 })
    await f.until(() => f.builds.get('app').ready === 'two' && !f.builds.get('app').progress)
    assert.equal(f.builds.get('app').build, 'one')
    f.refuse(false)
    assert.equal(await f.cache.requestChange('app', 'group it by day', f.send), true)
    f.version('three')
    f.cache.changed({ app: 'app', build: 'three', position: 0 })
    await f.until(() => f.builds.get('app').build === 'three' && !f.builds.get('app').progress)
    release()
  } finally { await f.cleanup() }
})


for (const accepted of [false, true]) test(`an update before the message response switches only after acceptance: ${accepted}`, async () => {
  const f = await fixture(false)
  try {
    await f.cache.visit('app')
    const release = f.builds.hold('app')
    const arrived = f.holdMessage()
    f.refuse(!accepted)
    const sending = f.cache.requestChange('app', 'group it by day', f.send)
    const result = sending.then(() => true, () => false)
    await arrived
    f.version('two')
    f.cache.changed({ app: 'app', build: 'two', position: 0 })
    await f.until(() => !f.builds.get('app').progress && (f.builds.get('app').ready === 'two' || f.builds.get('app').build === 'two'))
    assert.equal(f.builds.get('app').build, 'one', 'an unanswered send must not interrupt the app')
    f.releaseMessage()
    assert.equal(await result, accepted)
    assert.equal(f.builds.get('app').build, accepted ? 'two' : 'one')
    release()
  } finally { f.releaseMessage(); await f.cleanup() }
})

test('undo from the open app shows the earlier build at once, and an undone update is not offered', async () => {
  const f = await fixture(false)
  try {
    f.version('two')
    await f.cache.apps(); await f.cache.visit('app')
    const release = f.builds.hold('app'), live = () => f.cache.list.rows![0]
    await f.cache.undo(live())
    assert.equal(f.builds.get('app').build, 'one'); assert.equal(f.builds.get('app').ready, undefined)
    f.version('three'); f.cache.changed({ app: 'app', build: 'three', position: 0 })
    await f.until(() => f.builds.get('app').ready === 'three' && !f.builds.get('app').progress)
    // Undone elsewhere before the owner took it.
    f.version('one'); f.cache.changed({ app: 'app', build: 'one', position: 0 })
    await f.until(() => !f.builds.get('app').ready)
    release(); await f.cache.visit('app')
    assert.equal(f.builds.get('app').build, 'one')
    await new Promise(resolve => setTimeout(resolve, 100)) // The selection is saved after it is shown.
    assert.equal(JSON.parse(await readFile(join(f.root, 'app/current.json'), 'utf8')).ready, undefined)
  } finally { await f.cleanup() }
})

test('a deletion that waits for the owner keeps the files on the phone', async () => {
  const f = await fixture(false)
  try {
    await f.cache.apps(); await f.cache.visit('app')
    assert.equal((await f.cache.deleteApp('app'))?.id, 'request')
    assert.equal(f.cache.isDeleted('app'), false)
    assert.equal(await readFile(join(f.builds.get('app').folder!, 'index.html'), 'utf8'), '<html>one</html>')
    f.cache.changed({ app: 'app', deleted: true })
    await f.until(() => !f.builds.get('app').folder)
  } finally { await f.cleanup() }
})

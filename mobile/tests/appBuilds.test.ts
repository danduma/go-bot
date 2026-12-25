import assert from 'node:assert/strict'
import { test } from 'node:test'
import { mkdtemp, mkdir, readFile, writeFile, rm, readdir } from 'node:fs/promises'
import { join } from 'node:path'
import { createHash } from 'node:crypto'
import { AppLibrary } from '../src/apps/library.ts'
import type { BuildDisk, Build } from '../src/apps/download.ts'

const sum = (data: Uint8Array) => createHash('sha256').update(data).digest('hex')
const bytes = (text: string) => new TextEncoder().encode(text)
async function fixture() {
  const root = await mkdtemp(join(import.meta.dirname, 'kami-builds-'))
  const disk: BuildDisk = {
    read: async path => { try { return new Uint8Array(await readFile(join(root, path))) } catch (e) { if ((e as NodeJS.ErrnoException).code === 'ENOENT') return; throw e } },
    write: async (path, value) => { await mkdir(join(root, path, '..'), { recursive: true }); await writeFile(join(root, path), value) },
    remove: path => rm(join(root, path), { recursive: true, force: true }),
    folder: path => join(root, path),
  }
  let calls: string[] = [], fail = '', corrupt = false
  const content = new Map<string, Uint8Array>()
  function build(id: string, files: Record<string, string>): Build {
    const entries = Object.entries(files).map(([path, text]) => {
      const value = bytes(text); content.set(id + '/' + path, value)
      return { path, size: value.length, sha256: sum(value) }
    })
    return { id, bytes: entries.reduce((n, f) => n + f.size, 0), files: entries }
  }
  const library = new AppLibrary(disk, async (_app, build, path) => {
    calls.push(build + '/' + path)
    if (path === fail) throw Error('stopped')
    const value = content.get(build + '/' + path)!
    return corrupt ? value.map((byte, index) => index === 0 ? byte ^ 1 : byte) : value
  }, sum)
  return { root, disk, library, build, calls, stop: (path: string) => { fail = path }, corrupt: () => { corrupt = true }, cleanup: () => rm(root, { recursive: true, force: true }) }
}

test('wrong hash is refused and keeps the working folder', async () => {
  const f = await fixture()
  try {
    await f.library.update('app', f.build('one', { 'index.html': 'old' }), true)
    const folder = f.library.get('app').folder
    f.corrupt()
    await assert.rejects(f.library.update('app', f.build('two', { 'index.html': 'new' }), true), /hash/)
    assert.equal(f.library.get('app').folder, folder)
    assert.equal(await readFile(join(folder!, 'index.html'), 'utf8'), 'old')
  } finally { await f.cleanup() }
})

test('stopping at each file leaves the old build open', async () => {
  for (const path of ['index.html', 'main.js', 'style.css']) {
    const f = await fixture()
    try {
      await f.library.update('app', f.build('one', { 'index.html': 'old' }), true)
      const folder = f.library.get('app').folder
      f.library.hold('app')
      f.stop(path)
      await assert.rejects(f.library.update('app', f.build('two', { 'index.html': 'new', 'main.js': 'code', 'style.css': 'style' }), true))
      assert.equal(f.library.get('app').folder, folder)
      assert.equal(await readFile(join(folder!, 'index.html'), 'utf8'), 'old')
    } finally { await f.cleanup() }
  }
})

test('unchanged files are reused; second open and restart make no requests', async () => {
  const f = await fixture()
  try {
    await f.library.update('app', f.build('one', { 'index.html': 'old', 'nested/main.js': 'code' }), true)
    await f.library.update('app', f.build('two', { 'index.html': 'new', 'nested/main.js': 'code' }), true)
    assert.deepEqual(f.calls, ['one/index.html', 'one/nested/main.js', 'two/index.html'])
    await f.library.open('app'); await f.library.open('app')
    assert.equal(f.calls.length, 3)
    const restarted = new AppLibrary(f.disk, async () => { throw Error('airplane mode') }, sum)
    await restarted.open('app')
    assert.equal(await readFile(join(restarted.get('app').folder!, 'nested/main.js'), 'utf8'), 'code')
  } finally { await f.cleanup() }
})

test('open page waits for Update ready; inside request switches automatically', async () => {
  const f = await fixture()
  try {
    await f.library.update('app', f.build('one', { 'index.html': 'old' }), true)
    const release = f.library.hold('app'), old = f.library.get('app').folder
    await f.library.update('app', f.build('two', { 'index.html': 'new' }), true)
    assert.equal(f.library.get('app').folder, old)
    assert.equal(f.library.get('app').ready, 'two')
    await f.library.activate('app')
    assert.notEqual(f.library.get('app').folder, old)
    f.library.expectChange('app')
    await f.library.update('app', f.build('three', { 'index.html': 'inside' }), true)
    assert.equal(f.library.get('app').build, 'three')
    release()
  } finally { await f.cleanup() }
})

test('over 25 MB waits for open and reports progress', async () => {
  const f = await fixture()
  try {
    const build = f.build('large', { 'index.html': 'big' }); build.bytes = 26 * 1024 * 1024
    await f.library.update('app', build, false)
    assert.equal(f.calls.length, 0)
    let progress = false
    f.library.subscribe('app', () => { if (f.library.get('app').progress) progress = true })
    await f.library.open('app')
    assert.equal(f.calls.length, 1)
    assert.equal(progress, true)
  } finally { await f.cleanup() }
})

test('delete frees build and blob storage', async () => {
  const f = await fixture()
  try {
    await f.library.update('app', f.build('one', { 'index.html': 'old' }), true)
    await f.library.remove('app')
    assert.deepEqual(await readdir(f.root), [])
    assert.equal(f.library.get('app').folder, undefined)
  } finally { await f.cleanup() }
})

test('delete waits for an interrupted download and leaves no files behind', async () => {
  const f = await fixture()
  let release!: (value: Uint8Array) => void, started!: () => void
  const waiting = new Promise<void>(resolve => { started = resolve })
  const file = bytes('page')
  const library = new AppLibrary(f.disk, async () => {
    started()
    return new Promise<Uint8Array>(resolve => { release = resolve })
  }, sum)
  try {
    const downloading = library.update('app', { id: 'pending', bytes: file.length, files: [{ path: 'index.html', size: file.length, sha256: sum(file) }] }, true)
    await waiting
    const rejected = assert.rejects(downloading, /deleted/)
    const deleting = library.remove('app')
    release(file)
    await rejected; await deleting
    assert.deepEqual(await readdir(f.root), [])
    assert.equal(library.get('app').folder, undefined)
  } finally { await f.cleanup() }
})

test('a new process keeps Update ready and switches on the next open', async () => {
  const f = await fixture()
  try {
    await f.library.update('app', f.build('one', { 'index.html': 'old' }), true)
    f.library.hold('app')
    await f.library.update('app', f.build('two', { 'index.html': 'new' }), true)
    const restarted = new AppLibrary(f.disk, async () => { throw Error('airplane mode') }, sum)
    await restarted.open('app')
    assert.equal(restarted.get('app').build, 'two')
    assert.equal(await readFile(join(restarted.get('app').folder!, 'index.html'), 'utf8'), 'new')
  } finally { await f.cleanup() }
})

test('a mounted view opens its first build and a later visit selects the ready build', async () => {
  const f = await fixture()
  try {
    const release = f.library.hold('app')
    await f.library.update('app', f.build('one', { 'index.html': 'first' }), true)
    assert.equal(f.library.get('app').build, 'one')
    await f.library.update('app', f.build('two', { 'index.html': 'second' }), true)
    assert.equal(f.library.get('app').build, 'one')
    release()
    const releaseAgain = f.library.hold('app')
    await f.library.open('app')
    assert.equal(f.library.get('app').build, 'two')
    releaseAgain()
  } finally { await f.cleanup() }
})

test('delete also waits for a ready-build selection already being saved', async () => {
  const f = await fixture()
  let release!: () => void, started!: () => void
  let delay = false
  const waiting = new Promise<void>(resolve => { started = resolve })
  const disk = { ...f.disk, async write(path: string, value: Uint8Array) {
    if (delay && path.endsWith('/current.json')) {
      started()
      await new Promise<void>(resolve => { release = resolve })
    }
    await f.disk.write(path, value)
  } }
  const file = bytes('page')
  const library = new AppLibrary(disk, async () => file, sum)
  const build = (id: string): Build => ({ id, bytes: file.length, files: [{ path: 'index.html', size: file.length, sha256: sum(file) }] })
  try {
    await library.update('app', build('one'), true)
    library.hold('app')
    await library.update('app', build('two'), true)
    delay = true
    const activating = library.activate('app')
    await waiting
    const rejected = assert.rejects(activating, /deleted/)
    const deleting = library.remove('app')
    release()
    await rejected; await deleting
    assert.deepEqual(await readdir(f.root), [])
  } finally { await f.cleanup() }
})


test('a deferred download never blocks a stored build opening in airplane mode', async () => {
  const f = await fixture()
  try {
    await f.library.update('app', f.build('one', { 'index.html': 'stored' }), true)
    const next = f.build('large', { 'index.html': 'updated' })
    next.bytes = 26 * 1024 * 1024
    await f.library.update('app', next, false)
    let attempted!: () => void
    const downloading = new Promise<void>(resolve => { attempted = resolve })
    let fail!: (error: Error) => void
    const restarted = new AppLibrary(f.disk, async () => {
      attempted()
      return new Promise<Uint8Array>((_resolve, reject) => { fail = reject })
    }, sum)
    const opening = restarted.open('app')
    // Observe rejection even on the broken implementation, without hiding it.
    void opening.catch(() => {})
    await downloading
    const openedBeforeDownload = await Promise.race([
      opening.then(() => true),
      new Promise<false>(resolve => setImmediate(() => resolve(false))),
    ])
    fail(Error('airplane mode'))
    assert.equal(openedBeforeDownload, true, 'opening must not wait for a deferred download')
    const local = await opening
    assert.equal(local.build, 'one')
    assert.equal(await readFile(join(local.folder!, 'index.html'), 'utf8'), 'stored')
    // Wait for the failed transfer before removing its files.
    await new Promise<void>(resolve => setImmediate(resolve))
    assert.equal(restarted.get('app').error, true)
    assert.equal(restarted.get('app').deferred?.id, 'large')
  } finally { await f.cleanup() }
})

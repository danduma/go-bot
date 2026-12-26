import assert from 'node:assert/strict'
import { test } from 'node:test'
import { WaitingList, type WaitingPage } from '../src/agents/waiting.ts'
import { stillAsked } from '../src/apps/change.ts'
import { AppCache, type AppStorage, type StoredApp } from '../src/apps/cache.ts'
import type { AppRow } from '../src/apps/bridge.ts'

const approval = { id: 'request', hash: 'h', chat: 'main', kind: 'app.delete', state: 'waiting', title: 'Delete the App "Budget"?' }
const tick = () => new Promise<void>(resolve => setImmediate(resolve))
function storage(): AppStorage {
  const data = new Map<string, StoredApp>(), records = new Map()
  return {
    read: async id => structuredClone(data.get(id)), write: async (id, value) => { data.set(id, structuredClone(value)) }, remove: async id => { data.delete(id) },
    records: { read: async id => structuredClone(records.get(id)), write: async (id, value) => { records.set(id, structuredClone(value)) }, remove: async id => { records.delete(id) } },
  }
}

/** The Host's app routes, as docs/kami-apps-plan.md and api/openapi.yaml describe them. */
function host() {
  const builds = ['one', 'two', 'three'], calls: string[] = []
  let live = 2, fail = 0
  const row = (): AppRow => ({ id: 'app', title: 'Budget', type: 'finance', projectPath: '/p', published: true, pinned: false, updatedAt: 'now', position: 0, chat: 'app-chat', build: builds[live], ...(live && { undo: builds[live - 1] }) })
  const saved = storage()
  const cache = new AppCache(async <T>(path: string, options?: RequestInit) => {
    calls.push((options?.method ?? 'GET') + ' ' + path)
    if (fail) throw Object.assign(Error('refused'), { status: fail })
    if (options?.method === 'DELETE') return { pending: true, approval } as T
    if (path.endsWith('/undo')) {
      if ((JSON.parse(String(options?.body)) as { build: string }).build !== builds[live]) throw Object.assign(Error('app_build_changed'), { status: 409 })
      live--
      return row() as T
    }
    if (path === '/v1/apps') return [row()] as T
    if (path.endsWith('/view')) return { app: row(), html: '<p>' + builds[live] + '</p>' } as T
    return { changes: [], position: 0, more: false } as T
  }, saved)
  return { cache, calls, saved, row, fail: (status: number) => { fail = status }, publish: (at: number) => { live = at; cache.changed({ app: 'app', build: builds[at], position: 0 }) } }
}

test('an app whose deletion waits for the owner stays until the Host deleted it', async () => {
  const { cache, saved } = host()
  await cache.apps(); await cache.ensure('app'); await tick()
  assert.deepEqual(await cache.deleteApp('app'), approval)
  assert.equal(cache.isDeleted('app'), false)
  assert.equal(cache.list.rows?.length, 1)
  assert.ok(cache.get('app').view); assert.ok(await saved.read('app'))
  cache.changed({ app: 'app', deleted: true }); await tick(); await tick()
  assert.equal(cache.isDeleted('app'), true)
  assert.equal(cache.list.rows?.length, 0)
})

test('undo names the build that the owner saw, and the open page shows the earlier one', async () => {
  const { cache, row, calls } = host()
  await cache.apps(); await cache.ensure('app')
  const release = cache.hold('app'), seen = row()
  await cache.undo(seen)
  assert.equal(cache.get('app').view?.html, '<p>two</p>')
  assert.equal(cache.list.rows?.[0].build, 'two'); assert.equal(cache.list.rows?.[0].undo, 'one')
  // A second tap on the same picture of the app undoes nothing more.
  await assert.rejects(cache.undo(seen), /app_build_changed/)
  assert.equal(cache.get('app').view?.html, '<p>two</p>')
  assert.equal(calls.filter(call => call === 'POST /v1/apps/app/undo').length, 2)
  release()
})

test('an undo that failed leaves the page and the list as they are', async () => {
  const f = host()
  await f.cache.apps(); await f.cache.ensure('app')
  f.fail(503)
  await assert.rejects(f.cache.undo(f.row()))
  assert.equal(f.cache.get('app').view?.html, '<p>three</p>')
  assert.equal(f.cache.list.rows?.[0].build, 'three')
})

test('an open page hears of a new build, and changes by itself only when that was asked for inside', async () => {
  const { cache, publish } = host()
  publish(0); await cache.apps(); await cache.ensure('app'); await tick()
  const release = cache.hold('app')
  publish(1); await tick(); await tick()
  assert.equal(cache.get('app').view?.html, '<p>one</p>'); assert.equal(cache.get('app').newer, true)
  publish(0); await tick(); await tick()
  assert.equal(cache.get('app').newer, false, 'the Host is back at the build on screen')
  cache.expectChange('app')
  publish(1); await tick(); await tick()
  assert.equal(cache.get('app').view?.html, '<p>two</p>'); assert.equal(cache.get('app').newer, false)
  publish(2); await tick(); await tick()
  assert.equal(cache.get('app').view?.html, '<p>two</p>', 'one request switches once'); assert.equal(cache.get('app').newer, true)
  release(); await tick(); await tick()
  assert.equal(cache.get('app').view?.html, '<p>three</p>')
})

test('a request counts as waiting until a list read after it no longer has it', async () => {
  let page: WaitingPage = { approvals: [] }, offline = false
  const list = new WaitingList(async () => { const now = page; if (offline) throw Error('offline'); return now })
  await list.refresh()
  // A read that began before the request does not know of it.
  const older = list.refresh()
  page = { approvals: [approval] }
  const asked = { approval, after: list.look() }
  assert.equal(stillAsked(asked, list.get()), true)
  await older; await tick()
  assert.equal(stillAsked(asked, list.get()), true)
  offline = true; await list.refresh()
  assert.equal(stillAsked(asked, list.get()), true, 'offline is not an answer')
  offline = false; page = { approvals: [] }; await list.refresh()
  assert.equal(stillAsked(asked, list.get()), false)
})

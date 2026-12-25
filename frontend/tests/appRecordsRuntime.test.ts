import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import vm from 'node:vm'
import { test } from 'node:test'
const runtime = readFileSync(new URL('../../internal/apps/runtime.go', import.meta.url), 'utf8').split('const bridgeJS = `')[1].split('`')[0]
const tick = () => new Promise(resolve => setImmediate(resolve))
test('SDK collection writes use stable IDs, retry refused native messages, watch without polling', async () => {
  const sent: any[] = [], timers: (() => void)[] = []
  let accepted = false, receive: (e: any) => void = () => {}
  const parent = {}, window: any = { parent, addEventListener: (_: string, fn: any) => { receive = fn }, ReactNativeWebView: { postMessage: (raw: string) => { sent.push(JSON.parse(raw)); return accepted } } }
  vm.runInNewContext(runtime, { window, crypto, Uint8Array, Map, Set, Promise, Error, Object, Array, JSON, setTimeout: (fn: () => void, ms: number) => { if (ms === 100) timers.push(fn); return 1 }, clearTimeout: () => {} })
  assert.equal(window.kami.data, undefined)
  const meals = window.kami.records.collection('meals')
  const saving = meals.put({ name: 'Ramen' })
  await tick()
  const initial = sent[0]
  assert.equal(initial.method, 'records.mutate')
  assert.equal(initial.args.changes[0].operation, 'put')
  assert.ok(initial.args.changes[0].changeId)
  assert.ok(initial.args.changes[0].id)
  accepted = true; timers.shift()!()
  assert.deepEqual(sent[1], initial)
  receive({ source: parent, data: { channel: 'kami-app-result', id: initial.id, value: [{ id: initial.args.changes[0].id }] } })
  assert.equal((await saving).id, initial.args.changes[0].id)
  const heard: any[] = []
  const stop = meals.watch({ limit: 20 }, (rows: any) => heard.push(rows))
  const answer = () => { const m = sent.at(-1); receive({ source: parent, data: { channel: 'kami-app-result', id: m.id, value: [{ value: { name: 'updated' } }] } }) }
  answer(); await tick(); assert.equal(heard.length, 1)
  receive({ source: parent, data: { channel: 'kami-app-records-changed' } }); answer(); await tick()
  assert.equal(heard.length, 2)
  stop(); const count = sent.length
  receive({ source: parent, data: { channel: 'kami-app-records-changed' } }); await tick()
  assert.equal(sent.length, count)
  const saves = Array.from({ length: 60 }, (_, n) => meals.patch('one', { n }))
  await tick()
  const message = sent.at(-1)
  assert.equal(sent.length, count + 1, 'quick edits of one record are combined')
  assert.equal(message.args.changes.length, 1)
  assert.deepEqual(message.args.changes[0].value, { n: 59 })
  receive({ source: parent, data: { channel: 'kami-app-result', id: message.id, value: [{ id: 'one', value: { n: 59 } }] } })
  await Promise.all(saves)
  const imports = Array.from({ length: 201 }, (_, n) => meals.put({ n }, 'import-' + n))
  await tick()
  assert.equal(sent.length, count + 4, 'large imports use bounded batches')
  for (const m of sent.slice(-3)) {
    assert.ok(m.args.changes.length <= 100)
    receive({ source: parent, data: { channel: 'kami-app-result', id: m.id, value: m.args.changes.map((c: any) => ({ id: c.id, collection: c.collection, value: c.value })) } })
  }
  await Promise.all(imports)
})

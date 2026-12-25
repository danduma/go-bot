import assert from 'node:assert/strict'
import { test } from 'node:test'
import vm from 'node:vm'
import { readFileSync } from 'node:fs'
import { frameDocument, handleAppMessage, type AppRequest } from '../src/apps/bridge.ts'
import { nativeStartScript } from '../../mobile/src/apps/nativeBridge.ts'
const runtime = readFileSync(new URL('../../internal/apps/runtime.go', import.meta.url), 'utf8').split('const bridgeJS = `')[1].split('`')[0]
const html = '<head><script>' + runtime + '</script></head><body>Dashboard</body>'
// Some browsers and phone web views read a request's bytes, but have no Request.body.
class RequestWithoutBody extends Request {}
Object.defineProperty(RequestWithoutBody.prototype, 'body', { value: undefined })
const tick = () => new Promise(resolve => setImmediate(resolve))
for (const native of [false, true]) for (const PageRequest of [Request, RequestWithoutBody]) test((native ? 'mobile' : 'web') + (PageRequest === Request ? '' : ' without Request.body') + ' SDK fetch and ask cross the real bridge with bodies and pending approvals', async () => {
  const sent: any[] = []
  const request: AppRequest = async <T>(path: string, options?: RequestInit) => {
    const body = JSON.parse(String(options?.body)); sent.push({ path, body })
    if (body.prompt === 'denied') throw Object.assign(Error('private'), { code: 'app_market_forbidden' })
    if (body.url?.endsWith('/binary')) return { status: 403, url: body.url, headers: {}, body: 'AP+A' } as T
    if (body.method === 'HEAD') return { status: 204, url: body.url, headers: {}, body: '' } as T
    if (path.endsWith('/ask')) return { value: { weather: 'sunny' }, usage: { totalTokens: 4 } } as T
    if (body.method === 'POST') return { pending: true, approval: { id: 'waiting' } } as T
    assert.deepEqual(body.headers, { 'x-test': ['one'] })
    return { status: 200, url: body.url, headers: { 'content-type': ['application/json'] }, body: Buffer.from('{"weather":"晴"}').toString('base64') } as T
  }
  const parent: any = {}, window: any = { parent, addEventListener: () => {} }
  const dispatch = (message: any) => { void handleAppMessage(message, 'owned', request).then(reply => window.kamiReceive(reply)) }
  parent.postMessage = dispatch
  window.kamiNative = { postMessage: (text: string) => { dispatch(JSON.parse(text)); return true } }
  const context = { window, crypto, Uint8Array, Map, Set, Promise, Error, Object, Array, JSON, setTimeout, clearTimeout, Request: PageRequest, Response, Headers, TextEncoder, TextDecoder, btoa, atob }
  if (native) vm.runInNewContext(nativeStartScript(html), context)
  else {
    const doc = frameDocument(html).document
    for (const match of doc.matchAll(/<script src="data:text\/javascript;charset=utf-8,([^"]+)"><\/script>/g)) vm.runInNewContext(decodeURIComponent(match[1]), context)
  }
  assert.equal(typeof window.kami.fetch, 'function')
  const result = await window.kami.fetch('https://weather.example/today', { headers: { 'x-test': 'one' } })
  assert.equal(result.status, 200)
  assert.deepEqual(await result.json(), { weather: '晴' })
  const pending = await window.kami.fetch('https://weather.example/today', { method: 'POST', body: '✓', key: 'weather-key' })
  assert.equal(pending.pending, true); assert.equal(pending.approval.id, 'waiting')
  assert.equal(sent.at(-1).body.body, Buffer.from('✓').toString('base64'))
  assert.equal(sent.at(-1).body.key, 'weather-key')
  await window.kami.fetch('https://weather.example/today', { method: 'POST' })
  assert.equal(sent.at(-1).body.body, undefined)
  assert.deepEqual(await window.kami.ask('Weather?', { type: 'object' }), { weather: 'sunny' })
  assert.equal(sent.at(-1).path, '/v1/apps/owned/ask')
  await assert.rejects(window.kami.ask('denied', {}), { code: 'app_market_forbidden' })
  const binary = await window.kami.fetch('https://weather.example/binary')
  assert.equal(binary.ok, false)
  assert.deepEqual([...new Uint8Array(await binary.arrayBuffer())], [0, 255, 128])
  const empty = await window.kami.fetch('https://weather.example/today', { method: 'HEAD' })
  assert.equal(empty.status, 204); assert.equal(await empty.text(), '')
  assert.equal(typeof window.kami.records.collection, 'function')
  await tick()
})
test('live calls report what the Host answered through the real web client', async t => {
  const { request } = await import('../src/api/controller.ts')
  const answers = [Response.json({ error: 'app_fetch_address_refused' }, { status: 503 }), new Response(null, { status: 502 }), new Response('<h1>Bad gateway</h1>', { status: 502 })]
  t.mock.method(globalThis, 'fetch', async () => answers.shift()!)
  for (const code of ['app_fetch_address_refused', 'request_failed', 'request_failed']) {
    const reply = await handleAppMessage({ channel: 'kami-app', id: '1', method: 'fetch', args: { url: 'https://example.test' } }, 'owned', request)
    assert.deepEqual(reply, { channel: 'kami-app-result', id: '1', code, error: code })
  }
})
test('a live call that was stopped reports a text code', async () => {
  const reply = await handleAppMessage({ channel: 'kami-app', id: '1', method: 'ask', args: {} }, 'owned', async () => { throw new DOMException('Stopped', 'AbortError') })
  assert.equal(reply?.code, 'request_failed') // DOMException has a number as its code.
})
test('page bridge binds live calls to its app, preserves errors and cannot set owner permissions', async () => {
  const calls: string[] = []
  const request: AppRequest = async <T>(path: string, options?: RequestInit) => {
    calls.push(path)
    const body = JSON.parse(String(options?.body))
    assert.equal(body.appId, undefined); assert.equal(body.allowChanges, undefined); assert.equal(body.market, undefined)
    throw Object.assign(Error('private detail'), { code: 'app_market_forbidden' })
  }
  for (const method of ['fetch', 'ask']) {
    const reply = await handleAppMessage({ channel: 'kami-app', id: '1', method, args: { url: 'https://example.test', prompt: 'x', appId: 'other', market: false, allowChanges: true } }, 'owned', request)
    assert.equal(reply?.code, 'app_market_forbidden')
    assert.ok(!reply?.error?.includes('private detail'))
    assert.equal((await handleAppMessage({ channel: 'kami-app', id: '2', method }, 'owned', request, true))?.code, 'read_only')
  }
  for (const method of ['fetch-permissions', 'fetch.permissions', 'approvals.answer', 'jobs.run', 'tools.call']) assert.ok((await handleAppMessage({ channel: 'kami-app', id: '3', method }, 'owned', request))?.error)
  assert.deepEqual(calls, ['/v1/apps/owned/fetch', '/v1/apps/owned/ask'])
})

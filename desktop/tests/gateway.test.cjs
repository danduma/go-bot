const { test } = require('node:test')
const assert = require('node:assert/strict')
const { mkdtemp, readFile, writeFile, rm } = require('node:fs/promises')
const { tmpdir } = require('node:os')
const { join } = require('node:path')
const { controllerURL, externalURL, gateway, mayRequest } = require('../electron/gateway.cjs')

test('cancelling a forwarded event stream aborts the upstream request and releases its reader', async () => {
  let upstreamSignal, cancelled = false
  const run = gateway({ root: '/unused', getController: () => 'http://localhost:8080', fetchImpl: async (_url, options) => {
    upstreamSignal = options.signal
    return new Response(new ReadableStream({ start(controller) { controller.enqueue(new TextEncoder().encode(': ready\n\n')) }, cancel() { cancelled = true } }), { headers: { 'Content-Type': 'text/event-stream' } })
  } })
  const response = await run(new Request('kami://desktop/v1/host/stream'))
  const reader = response.body.getReader()
  assert.equal(new TextDecoder().decode((await reader.read()).value), ': ready\n\n')
  await reader.cancel()
  assert.equal(upstreamSignal.aborted, true)
  assert.equal(cancelled, true)
})

test('renderer request cancellation reaches an upstream request still opening', async () => {
  let upstreamSignal
  const abort = new AbortController()
  const run = gateway({ root:'/unused', getController:()=>'http://localhost:8080',fetchImpl:async (_url,options)=>{
    upstreamSignal = options.signal
    return new Promise((_resolve,reject)=>options.signal.addEventListener('abort',()=>reject(new DOMException('Aborted','AbortError')),{once:true}))
  } })
  const pending = run(new Request('kami://desktop/v1/host/stream',{signal:abort.signal}))
  abort.abort()
  await assert.rejects(pending,{name:'AbortError'})
  assert.equal(upstreamSignal.aborted,true)
})

test('Controller configuration accepts an origin and rejects credentials, remote cleartext and path ambiguity', () => {
  assert.equal(controllerURL(' http://127.0.0.1:8080/ '), 'http://127.0.0.1:8080')
  assert.equal(controllerURL('https://bot.example.com/'), 'https://bot.example.com')
  for (const value of ['http://remote.example.com', 'https://alice:secret@example.com', 'https://example.com/v1', 'https://example.com/?key=secret', 'https://example.com/#a', 'file:///tmp/a', 'javascript:alert(1)']) assert.throws(() => controllerURL(value))
})

test('external navigation permits only browser links, never file or application protocols', () => {
  assert.equal(externalURL('https://example.com/login'), 'https://example.com/login')
  for (const url of ['file:///etc/passwd', 'kami://desktop/', 'javascript:alert(1)', 'https://user:password@example.com']) assert.equal(externalURL(url), undefined)
})

test('gateway forwards multipart data, scopes headers and uses the Controller origin for OAuth', async () => {
  const form = new FormData(); form.set('content', 'hello'); form.set('files', new Blob(['attachment']), 'note.txt')
  const input = new Request('kami://desktop/v1/sessions/id/messages', { method: 'POST', body: form, headers: { 'X-User-ID': 'alice', Cookie: 'private=1', Authorization: 'untrusted', 'X-Kami-Controller-Origin': 'kami://desktop' } })
  let called = false
  const run = gateway({ root: '/unused', getController: () => 'https://controller.example', fetchImpl: async (url, options) => {
    called = true
    assert.equal(url, 'https://controller.example/v1/sessions/id/messages')
    assert.equal(options.headers.get('origin'), 'https://controller.example')
    assert.equal(options.headers.get('x-kami-controller-origin'), 'https://controller.example')
    assert.equal(options.headers.get('x-user-id'), 'alice')
    assert.equal(options.headers.has('cookie'), false)
    assert.equal(options.headers.has('authorization'), false)
    const decoded = await new Response(options.body, { headers: options.headers }).formData()
    assert.equal(decoded.get('content'), 'hello'); assert.equal(await decoded.get('files').text(), 'attachment')
    return Response.json({ messageId: 'ok' }, { status: 202, headers: { 'Content-Length': '999' } })
  } })
  const result = await run(input)
  assert.equal(result.headers.has('content-length'), false, 'upstream compressed length must not describe a decoded stream')
  assert.equal(called, true); assert.equal(result.status, 202); assert.deepEqual(await result.json(), { messageId: 'ok' })
})

test('SSE reaches the renderer before upstream closes, preserving cancellation', async () => {
  let upstream, receivedSignal
  const abort = new AbortController()
  const body = new ReadableStream({ start(controller) { upstream = controller; controller.enqueue(new TextEncoder().encode('event: host\ndata: {}\n\n')) } })
  const run = gateway({ root: '/unused', getController: () => 'http://localhost:8080', fetchImpl: async (_url, options) => { receivedSignal = options.signal; return new Response(body, { headers: { 'Content-Type': 'text/event-stream' } }) } })
  const input = new Request('kami://desktop/v1/host/stream?cursors=%7B%7D', { signal: abort.signal })
  const result = await run(input)
  assert.match(result.headers.get('content-type'), /text\/event-stream/)
  const reader = result.body.getReader()
  assert.match(new TextDecoder().decode((await reader.read()).value), /event: host/)
  abort.abort(); assert.equal(receivedSignal.aborted, true)
  upstream.close(); await reader.cancel()
})

test('redirects cannot send account headers to a second origin', async () => {
  const run = gateway({ root: '/unused', getController: () => 'https://controller.example', fetchImpl: async (_url, options) => {
    assert.equal(options.redirect, 'manual')
    return new Response(null, { status: 302, headers: { Location: 'https://another.example/' } })
  } })
  assert.equal((await run(new Request('kami://desktop/v1/accounts'))).status, 502)
})

test('the desktop signs in to existing accounts and never creates one', async () => {
  const sent = []
  const run = gateway({ root: '/unused', getController: () => 'http://localhost:8080', fetchImpl: async (url, options) => {
    sent.push(options.method + ' ' + new URL(url).pathname + ' ' + await new Response(options.body).text())
    return Response.json({ userId: 'alice', appAccess: 'key' })
  } })
  const body = '{"userId":"alice","password":"synthetic password"}'
  const post = path => run(new Request('kami://desktop' + path, { method: 'POST', body, headers: { 'Content-Type': 'application/json' } }))
  const refused = await post('/v1/accounts')
  assert.equal(refused.status, 403)
  assert.deepEqual(await refused.json(), { error: 'create_account_on_web' })
  assert.equal((await post('/v1/session')).status, 200)
  assert.deepEqual(sent, ['POST /v1/session ' + body])
})

test('local protocol serves nested app routes and enforces asset boundaries and CSP', async () => {
  const root = await mkdtemp(join(tmpdir(), 'kami-gateway-'))
  try {
    await writeFile(join(root, 'index.html'), '<main>Kami</main>')
    const run = gateway({ root, getController: () => undefined })
    // Every page of the app must also open by its address, or a reload shows an error.
    const source = await readFile(join(__dirname, '../../frontend/src/navigation/routes.ts'), 'utf8')
    const pages = (name, prefix) => JSON.parse(new RegExp(name + ': readonly string\\[\\] = (\\[.*\\])').exec(source)[1].replaceAll("'", '"')).map(page => prefix + page)
    for (const route of ['/', '/tasks', '/plugins', '/apps', '/memory', '/memory?note=people%2Fanna.md', '/chat/00000000-0000-0000-0000-000000000000', ...pages('settingsTabs', '/settings/'), ...pages('boardPages', '/')]) {
      const response = await run(new Request('kami://desktop' + route))
      assert.equal(response.status, 200)
      assert.match(response.headers.get('content-security-policy'), /script-src 'self'/)
      assert.match(await response.text(), /Kami/)
    }
    // Named here too, so the reload is checked whatever the page list says.
    assert.equal((await run(new Request('kami://desktop/settings/language'))).status, 200)
    for (const route of ['/settings/language/', '/settings/languages']) assert.equal((await run(new Request('kami://desktop' + route))).status, 404)
    assert.equal((await run(new Request('kami://wrong/index.html'))).status, 403)
    assert.equal((await run(new Request('kami://desktop/assets/missing.js'))).status, 404)
    assert.equal((await run(new Request('kami://desktop/%2e%2e%2fpackage.json'))).status, 403)
    assert.equal((await run(new Request('kami://desktop/v1/accounts'))).status, 503)
  } finally { await rm(root, { recursive: true, force: true }) }
})

test('plugin assets stream from the Controller with HEAD and byte ranges', async () => {
  const run = gateway({ root: '/unused', getController: () => 'https://controller.example', fetchImpl: async (url, options) => {
    assert.equal(url, 'https://controller.example/assets/plugins/office/1.0.0/tutorial.mp4')
    assert.equal(options.headers.get('range'), 'bytes=0-3')
    assert.equal(options.method, 'GET')
    return new Response('data', { status: 206, headers: { 'Content-Type': 'video/mp4', 'Content-Range': 'bytes 0-3/10', 'Accept-Ranges': 'bytes' } })
  } })
  const response = await run(new Request('kami://desktop/assets/plugins/office/1.0.0/tutorial.mp4', { headers: { Range: 'bytes=0-3' } }))
  assert.equal(response.status, 206)
  assert.equal(response.headers.get('content-range'), 'bytes 0-3/10')
  assert.equal(await response.text(), 'data')
  assert.equal((await run(new Request('kami://desktop/assets/plugins/office/icon.svg', { method: 'POST' }))).status, 405)
  const head = gateway({ root: '/unused', getController: () => 'https://controller.example', fetchImpl: async (_url, options) => {
    assert.equal(options.method, 'HEAD'); return new Response(null, { headers: { 'Content-Type': 'image/svg+xml' } })
  } })
  assert.equal((await head(new Request('kami://desktop/assets/plugins/office/icon.svg', { method: 'HEAD' }))).headers.get('content-type'), 'image/svg+xml')
})

test('computer name reaches the Controller stream unchanged', async () => {
  const value = encodeURIComponent(JSON.stringify({ type: 'desktop', platform: 'darwin', model: 'xyc的MacBook Air' }))
  const run = gateway({ root: '/unused', getController: () => 'http://localhost:8080', fetchImpl: async (_url, options) => {
    assert.equal(options.headers.get('x-kami-client'), value); return new Response(': ready\n\n')
  } })
  assert.equal((await run(new Request('kami://desktop/v1/host/stream', { headers: { 'X-Kami-Client': value } }))).status, 200)
})

test('App documents retain Host isolation and worker resources do not inherit a document policy', async () => {
  const run = gateway({ root: '/unused', getController: () => 'https://controller.example', fetchImpl: async url => {
    const document = url.endsWith('.html') || url.endsWith('.svg')
    return new Response('app resource', { headers: {
      'Content-Type': document ? 'text/html' : 'text/javascript',
      ...(document ? { 'Content-Security-Policy': "sandbox; default-src 'none'" } : {}),
    } })
  } })
  for (const file of ['index.html', 'active.svg']) {
    const response = await run(new Request('kami://desktop/v1/apps/owned/app/alice/' + file))
    assert.equal(response.headers.get('content-security-policy'), "sandbox; default-src 'none'")
  }
  const worker = await run(new Request('kami://desktop/v1/apps/owned/app/alice/worker.mjs'))
  assert.equal(worker.headers.has('content-security-policy'), false)
  assert.equal(worker.headers.get('x-content-type-options'), 'nosniff')
})

test('desktop shell allows the local execution inherited by srcdoc apps', async () => {
  const { CSP } = require('../electron/gateway.cjs')
  const directives = new Map(CSP.split('; ').map(part => { const [name, ...values] = part.split(' '); return [name, values] }))
  assert.ok(directives.get('script-src').includes("'unsafe-eval'"))
  for (const name of ['connect-src', 'font-src', 'media-src', 'worker-src']) {
    assert.ok(directives.get(name).includes('blob:'), name)
    assert.ok(directives.get(name).includes('data:'), name)
  }
  assert.deepEqual(directives.get('connect-src'), ["'self'", 'blob:', 'data:'])
})

test('the session goes with account requests, never with app files, and its cookie never reaches the renderer', async () => {
  let credentials
  const run = gateway({ root: '/unused', getController: () => 'https://controller.example', fetchImpl: async (_url, options) => {
    credentials = options.credentials
    return Response.json({ userId: 'alice' }, { headers: { 'Set-Cookie': 'kami_session=secret; HttpOnly' } })
  } })
  const send = async (path, options) => { const response = await run(new Request('kami://desktop' + path, options)); assert.equal(response.headers.has('set-cookie'), false); return credentials }
  assert.equal(await send('/v1/sessions'), 'include')
  assert.equal(await send('/v1/session', { method: 'POST' }), 'include')
  assert.equal(await send('/v1/apps/owned/app/key/index.html'), 'omit')
  assert.equal(await send('/v1/sessions?access=key', { method: 'POST' }), 'omit')
})

test('app frames and workers cannot act as the signed-in account', () => {
  for (const path of ['/v1/sessions', '/v1/session', '/v1/apps']) {
    assert.equal(mayRequest('kami://desktop' + path, true), true)
    assert.equal(mayRequest('kami://desktop' + path, false), false)
  }
  for (const path of ['/v1/apps/owned/app/key/index.html', '/v1/apps/owned/assets/a.png?inline=1&access=key', '/assets/index.js']) assert.equal(mayRequest('kami://desktop' + path, false), true)
})

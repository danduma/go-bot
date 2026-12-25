// Which messages the real Chat page reports as opened, in a browser.
// The server below keeps the chat; no account, model or outside service is used.
// Run: node frontend/tests/openedJourney.cjs
const assert = require('node:assert/strict')
const fs = require('node:fs/promises')
const http = require('node:http')
const os = require('node:os')
const path = require('node:path')
const { pathToFileURL } = require('node:url')
const { chromium } = require('../../desktop/node_modules/playwright')
const root = path.resolve(__dirname, '../..'), src = root + '/frontend/src'
const chat = '11111111-1111-4111-8111-111111111111'
const text = (id, value) => ({ id, type: 'text', text: value })

async function main() {
  const work = await fs.mkdtemp(path.join(os.homedir(), '.kami-opened-journey-'))
  const calls = [], problems = [], events = [], streams = new Set()
  let seq = 0, browser, server, refuse = false
  const tell = (type, data) => streams.forEach(stream => stream.write('event: host\ndata: ' + JSON.stringify({ sessionId: chat, type, data }) + '\n\n'))
  const add = (type, data) => { const event = { seq: ++seq, time: Date.now(), type, data }; events.push(event); tell('session', event) }
  const say = (turn, source, id, value) => {
    add('user/message', { id: source + turn, source, blocks: [text(source + turn + '/0', 'Request')] })
    add('turn/start', { turn })
    add('assistant/message', { turn, step: 1, message: { id, blocks: [text(id + '/0', value)] } })
    add('turn/end', { turn, reason: { kind: 'completed' } })
  }
  say(1, 'schedule', 'old', 'An old fare')
  say(2, 'user', 'asked', Array(80).fill('A long answer.').join('\n\n'))
  say(3, 'background', 'fare', 'Lisbon costs 90 euros')
  function answer(method, url) {
    const at = url.pathname
    if (at.endsWith('/transcript')) return { events, before: null, throughSeq: seq, queue: [], questions: [] }
    if (at.endsWith('/outcome')) return refuse ? [503, { error: 'outcome_failed' }] : {}
    if (at.endsWith('/permissions')) return { mode: 'read-only', approval: 'ask' }
    if (at === '/v1/settings/models') return { endpoints: {}, defaultEndpointId: '' }
    return {}
  }
  try {
    await fs.writeFile(path.join(work, 'index.html'), '<html><head><link rel="icon" href="data:,"></head><body><div id="root"></div><script type="module" src="/entry.tsx"></script></body></html>')
    await fs.writeFile(path.join(work, 'entry.tsx'), `import React from 'react';import { createRoot } from 'react-dom/client';import { LocaleProvider } from '${src}/locale.tsx';import { Chat } from '${src}/chat/Chat.tsx';import { TranscriptCache } from '${src}/chat/transcriptCache.ts';import { HostConnection } from '${src}/chat/hostConnection.ts';import { readHostStream } from '${src}/api/controller.ts';import { BrowserEvents } from '${src}/browser/store.ts';import '${src}/styles/app.css';
const cache = new TranscriptCache();new HostConnection(cache, (cursors, signal, opened, receive, traffic) => readHostStream('qa', cursors, signal, opened, receive, traffic)).start();const events = new BrowserEvents(async () => ({}));const none = () => {};
createRoot(document.getElementById('root')).render(<LocaleProvider><div className="app"><Chat onConnections={none} outgoingTaken={none} browserEvents={events} userId="qa" cache={cache} id="${chat}" drawerOpen={false} filesOverlay={false} settingsVersion={0} onOpenApp={none} onSettings={none} onPlugins={none} isMain={false} onOpenMenu={none} onAccepted={none} onUnavailable={none} onTitleRefresh={none}/></div></LocaleProvider>);`)
    const modules = await fs.realpath(path.join(root, 'frontend/node_modules'))
    const { build } = await import(pathToFileURL(path.join(modules, 'vite/dist/node/index.js')))
    await build({ configFile: false, logLevel: 'error', root: work, resolve: { alias: { 'react-dom': path.join(modules, 'react-dom'), react: path.join(modules, 'react') } }, build: { outDir: path.join(work, 'dist'), minify: false } })
    server = http.createServer(async (request, response) => {
      const url = new URL(request.url, 'http://127.0.0.1')
      if (!url.pathname.startsWith('/v1/')) {
        const file = url.pathname === '/' ? '/index.html' : url.pathname
        const data = await fs.readFile(path.join(work, 'dist', file)).catch(() => undefined)
        response.writeHead(data ? 200 : 404, { 'Content-Type': { '.html': 'text/html', '.js': 'text/javascript', '.css': 'text/css' }[path.extname(file)] ?? 'application/octet-stream' }).end(data); return
      }
      if (url.pathname === '/v1/host/stream') {
        response.writeHead(200, { 'Content-Type': 'text/event-stream' }); response.flushHeaders()
        streams.add(response); request.on('close', () => streams.delete(response))
        tell('session.cursor', { cursor: seq }); return
      }
      let raw = ''; for await (const chunk of request) raw += chunk
      const body = raw ? JSON.parse(raw) : undefined
      if (request.method !== 'GET') calls.push({ path: url.pathname, from: url.searchParams.get('from'), replyTo: url.searchParams.get('replyTo'), body })
      const result = answer(request.method, url, body), [status, value] = Array.isArray(result) ? result : [200, result]
      response.writeHead(status, { 'Content-Type': 'application/json' }).end(JSON.stringify(value))
    })
    await new Promise(resolve => server.listen(0, '127.0.0.1', resolve))
    browser = await chromium.launch({ headless: true, ...(process.env.CHROME_PATH && { executablePath: process.env.CHROME_PATH }) })
    const page = await browser.newPage({ locale: 'en-US', viewport: { width: 1280, height: 800 } })
    page.setDefaultTimeout(8000)
    page.on('pageerror', error => problems.push(String(error)))
    page.on('console', message => { if (message.type() === 'error' && !/503/.test(message.text())) problems.push(message.text()) })
    const open = () => page.goto(`http://127.0.0.1:${server.address().port}/`)
    const focus = on => page.evaluate(on => { document.hasFocus = () => on; window.dispatchEvent(new Event(on ? 'focus' : 'blur')) }, on)
    const opened = () => calls.filter(call => call.path.endsWith('/outcome')).map(call => call.path.split('/').at(-2) + ' ' + call.body.outcome)
    const until = async want => {
      for (let tries = 0; tries < 60 && opened().length < want.length; tries++) await page.waitForTimeout(50)
      await page.waitForTimeout(250) // Anything too many would come now.
      assert.deepEqual(opened(), want)
    }
    await page.addInitScript(() => { document.hasFocus = () => false })
    await open()
    await page.locator('[data-place="fare"]').waitFor()
    await until([]) // Loaded and visible, but the owner is in another window.
    refuse = true
    await focus(true)
    await until(['fare opened'])
    refuse = false
    await focus(false); await focus(true)
    await until(['fare opened', 'fare opened']) // It could not be saved the first time.
    await page.locator('.transcript-scroll').evaluate(panel => { panel.scrollTop = 0 })
    await until(['fare opened', 'fare opened', 'old opened'])
    await page.locator('.transcript-scroll').evaluate(panel => { panel.scrollTop = panel.scrollHeight })
    await focus(false)
    say(4, 'schedule', 'live', 'Porto costs 70 euros')
    await page.locator('[data-place="live"]').waitFor()
    await until(['fare opened', 'fare opened', 'old opened'])
    await focus(true)
    await until(['fare opened', 'fare opened', 'old opened', 'live opened'])
    say(5, 'schedule', 'next', 'Faro costs 60 euros') // The chat is open and in front.
    await until(['fare opened', 'fare opened', 'old opened', 'live opened', 'next opened'])
    assert.deepEqual(problems, [])
    console.log('PASS opened: only unprompted messages on the screen of a focused window, once each')
  } finally {
    await browser?.close(); streams.forEach(stream => stream.end()); server?.close()
    await fs.rm(work, { recursive: true, force: true })
  }
}
main().catch(error => { console.error(error); process.exitCode = 1 })

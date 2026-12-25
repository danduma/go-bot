// Reactions, quotes, choices and the message box in the real Chat page, in a browser.
// The server below keeps the chat and its marks; no account, model or outside service is used.
// Run: node frontend/tests/messengerJourney.cjs [folder for screenshots]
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
const offer = 'You won, **congratulations**! How do we celebrate?\n```replies\nDinner\nA trip\n```'

async function main() {
  const work = await fs.mkdtemp(path.join(os.homedir(), '.kami-messenger-journey-')), shots = process.argv[2]
  const calls = [], problems = [], events = [], streams = new Set()
  let seq = 0, browser, server, refuse = false
  const marks = { ask: { kami: '🎉' } }
  const tell = (type, data) => streams.forEach(stream => stream.write('event: host\ndata: ' + JSON.stringify({ sessionId: chat, type, data }) + '\n\n'))
  const add = (type, data) => { const event = { seq: ++seq, time: Date.now(), type, data }; events.push(event); tell('session', event) }
  const mark = (id, change) => { marks[id] = { ...marks[id], ...change }; tell('chat.marks', { marks: { [id]: marks[id] }, throughSeq: seq }) }
  add('user/message', { id: 'ask', source: 'user', blocks: [text('ask/0', 'I won the race!')] })
  add('turn/start', { turn: 1 })
  add('assistant/message', { turn: 1, step: 1, message: { id: 'first', blocks: [{ id: 'first/0', type: 'tool', name: 'web_search', callId: 'c1' }, { id: 'first/1', type: 'tool', name: 'mcp__google__calendar_list', callId: 'c2' }] } })
  for (const callId of ['c1', 'c2']) { add('tool/call', { callId }); add('tool/result', { callId, status: 'succeeded' }) }
  add('assistant/message', { turn: 1, step: 2, message: { id: 'second', blocks: [text('second/0', offer)] } })
  add('turn/end', { turn: 1, reason: { kind: 'completed' } })
  function answer(method, url, body) {
    const at = url.pathname
    if (at.endsWith('/transcript')) return { events, before: null, throughSeq: seq, queue: [], questions: [], marks }
    if (at.endsWith('/reaction')) {
      if (refuse) return [503, { error: 'reaction_failed' }]
      seq++; mark(at.split('/').at(-2), { user: body.emoji || undefined }); return {}
    }
    if (at.endsWith('/messages')) {
      const id = url.searchParams.get('id'), replyTo = url.searchParams.get('replyTo')
      add('user/message', { id, source: 'user', blocks: [text(id + '/0', body.content)], ...(replyTo && { replyTo: { messageId: replyTo, role: 'assistant', text: 'You won, **congratulations**! How do we celebrate?' } }) })
      if (!replyTo && ['Dinner', 'A trip'].includes(body.content)) mark('first', { choice: body.content })
      return { messageId: id }
    }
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
    const button = (name, where = page) => where.getByRole('button', { name, exact: true })
    const reply = page.locator('[data-place="first"]'), box = page.getByLabel('Message', { exact: true })
    await open()

    // Kami's reaction, and one plain line for what it did. The steps open on request.
    await page.locator('[data-place="ask"] .message-reaction', { hasText: '🎉' }).waitFor()
    const line = page.getByText('Searched the web · Worked with your calendar')
    assert.equal(await reply.getByText('Search the web', { exact: true }).isVisible(), false)
    await line.click(); await reply.getByText('Search the web', { exact: true }).waitFor(); await line.click()

    // The message box: attach, text and microphone. Send comes with the first word.
    assert.ok(await button('Dictate').isVisible())
    assert.equal(await button('Send message').count(), 0)
    assert.equal(await button('Chat permission').isVisible(), false)
    await button('Chat options').click(); await button('Chat permission').waitFor()
    if (shots) await page.screenshot({ path: path.join(shots, 'options.png') })
    await page.keyboard.press('Escape'); await button('Chat permission').waitFor({ state: 'hidden' })

    // A reaction shows, is taken back, and does not stay when it could not be saved.
    await reply.hover(); await button('React', reply).click(); await button('❤️', reply).click()
    const own = reply.locator('.message-reaction')
    await own.waitFor(); await own.click(); await own.waitFor({ state: 'detached' })
    refuse = true
    await reply.hover(); await button('React', reply).click(); await button('😂', reply).click()
    await page.getByRole('alert').getByText('The reaction could not be saved. Try again.').waitFor()
    assert.equal(await own.count(), 0)
    refuse = false
    await reply.hover(); await button('React', reply).click(); await button('❤️', reply).click(); await own.waitFor()
    assert.deepEqual(calls.map(call => [call.path.split('/').at(-2), call.body.emoji]), [['first', '❤️'], ['first', ''], ['first', '😂'], ['first', '❤️']])

    // One tap chooses. It is sent as words that Kami wrote, and the others are closed.
    await button('A trip').click()
    await page.locator('.quick-replies [aria-pressed="true"]', { hasText: 'A trip' }).waitFor()
    assert.ok(await button('Dinner').isDisabled())
    assert.deepEqual([calls.at(-1).body.content, calls.at(-1).from, calls.at(-1).replyTo], ['A trip', 'card', null])

    // A quote goes with the message, and is typed by the owner.
    await reply.hover(); await button('Reply', reply).click()
    await page.locator('.composer .message-quote', { hasText: 'You won, congratulations! How do we celebrate?' }).waitFor()
    await page.keyboard.type('Really?')
    assert.equal(await button('Dictate').count(), 0)
    await button('Send message').click()
    await page.locator('.user-message .message-quote', { hasText: 'congratulations' }).waitFor()
    await page.locator('.composer .message-quote').waitFor({ state: 'detached' })
    assert.equal(await box.inputValue(), '')
    assert.deepEqual([calls.at(-1).body.content, calls.at(-1).from, calls.at(-1).replyTo], ['Really?', null, 'first'])

    // All of it is there after a restart, and nowhere a marker.
    await open()
    await own.waitFor(); await page.locator('.user-message .message-quote').waitFor()
    assert.equal(await button('A trip').getAttribute('aria-pressed'), 'true')
    assert.doesNotMatch(await page.locator('.transcript').innerText(), /```|\[\[react/)
    for (const [name, width, theme] of [['wide-light', 1280, 'light'], ['phone-dark', 390, 'dark']]) {
      await page.setViewportSize({ width, height: 800 }); await page.evaluate(theme => { document.documentElement.dataset.theme = theme }, theme)
      await page.waitForTimeout(350)
      assert.equal(await page.evaluate(() => { const list = document.querySelector('.transcript-scroll'); return list.scrollWidth > list.clientWidth }), false)
      if (shots) await page.screenshot({ path: path.join(shots, name + '.png') })
    }
    assert.deepEqual(problems, [])
    console.log('PASS messenger: reactions, choices, quotes, activity line and message box, live and after a restart')
  } finally {
    await browser?.close(); streams.forEach(stream => stream.end()); server?.close()
    await fs.rm(work, { recursive: true, force: true })
  }
}
main().catch(error => { console.error(error); process.exitCode = 1 })

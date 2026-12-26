// Cards in the real Chat page, in a browser: choose, answer an event, change a task, connect, send a draft, reload.
// The server below keeps the chat, the task and the draft; no account, model or outside service is used.
// Run: node frontend/tests/cardsJourney.cjs [folder for screenshots]
const assert = require('node:assert/strict')
const fs = require('node:fs/promises')
const http = require('node:http')
const os = require('node:os')
const path = require('node:path')
const { pathToFileURL } = require('node:url')
const { chromium } = require('../../desktop/node_modules/playwright')
const root = path.resolve(__dirname, '../..'), src = root + '/frontend/src'
const chat = '11111111-1111-4111-8111-111111111111', task = 'task-1'

const cards = [
  { component: 'Choice', text: 'Window or aisle?', title: 'Which seat?', options: [{ label: 'Window', description: 'Row 12' }, { label: 'Aisle' }] },
  { component: 'Choice', text: 'What to pack?', title: 'What should I add?', multiple: true, options: [{ label: 'Hat, scarf' }, { label: 'Boots' }, { label: 'Book' }] },
  { component: 'Days', text: 'Dentist on Monday.', days: [{ date: '2026-12-28', events: [{ title: 'Dentist', start: '09:00', end: '09:30', url: 'https://calendar.example/1', replies: ['accept', 'decline'] }, { title: 'Holiday' }] }, { date: '2026-12-29', events: [] }] },
  { component: 'Schedule', text: 'Morning plan', scheduleId: task },
  { component: 'Connect', text: 'Connect Google', service: 'google', reason: 'To read your booking.' },
  { component: 'Tracks', text: 'Three songs: A, B and C.' },
  { component: 'Approval', text: 'Approval required: send the email.', id: 'request-1', hash: 'h1', options: [{ label: 'Allow once' }] },
  { component: 'Choice', text: 'Approve?', title: 'Approval required', options: [{ label: 'Allow once' }, { label: 'Deny' }] },
]

async function main() {
  const work = await fs.mkdtemp(path.join(os.homedir(), '.kami-cards-journey-')), shots = process.argv[2]
  const calls = [], problems = []
  let seq = 0, browser, server
  const streams = new Set(), tell = (type, data) => streams.forEach(stream => stream.write('event: host\ndata: ' + JSON.stringify({ sessionId: chat, type, data }) + '\n\n'))
  const events = [], add = (type, data) => { const event = { seq: ++seq, time: Date.now(), type, data }; events.push(event); tell('session', event) }
  add('turn/start', { turn: 1 })
  add('assistant/message', { turn: 1, step: 1, message: { id: 'reply', blocks: cards.map((_, index) => ({ id: 'b' + index, type: 'tool', name: 'show_card', callId: 'c' + index })) } })
  cards.forEach((card, index) => add('tool/result', { callId: 'c' + index, status: 'succeeded', card: { version: 1, ...card } }))
  add('turn/end', { turn: 1, reason: { kind: 'completed' } })
  let schedule = { record: { id: task, title: 'Morning plan', prompt: 'Plan my day', kind: 'daily', scheduledAt: '2026-12-26T07:00:00Z', time: '08:00:00', timeZone: 'Europe/Madrid' }, status: 'active', updatedAt: 'v1' }
  let approvals = []
  let drafts = [{ id: 'request-1', hash: 'h1', account: 'me@example.com', to: 'ana@example.com', subject: 'Friday', body: 'See you at 9.', attachments: ['map.pdf'] }]
  const google = { id: 'google', name: 'Google', category: 'Mail', about: 'Mail, calendar and files', methods: ['app'] }
  let connections = []
  let connectFlow = { service: 'google', status: 'setup' }
  let checkFails = false, expectedStepErrors = 0
  function answer(method, url, body) {
    const at = url.pathname
    if (at === '/v1/host/extensions/authorization') return [200, []]
    if (at === '/v1/host/mcp') return { status: { servers: [] } }
    if (at === `/v1/sessions/${chat}/transcript`) return { events, before: null, throughSeq: seq, queue: [], questions: [], drafts }
    if (at === `/v1/sessions/${chat}/messages`) { add('user/message', { id: url.searchParams.get('id'), blocks: [{ id: 't' + seq, type: 'text', text: body.content }] }); return { messageId: url.searchParams.get('id') } }
    if (at === `/v1/host/schedules/${task}/run`) return schedule
    if (at === `/v1/host/schedules/${task}`) {
      if (method === 'PATCH') {
        if (body.expectedUpdatedAt !== schedule.updatedAt) return [409, { error: 'schedule_conflict' }]
        const { active, title } = body.patch
        schedule = { ...schedule, updatedAt: schedule.updatedAt + '+', ...(active !== undefined && { status: active ? 'active' : 'paused' }), record: { ...schedule.record, ...(title && { title }) } }
      }
      return schedule
    }
    if (at === '/v1/waiting') return { approvals, questions: [], signIns: [] }
    if (at === '/v1/approvals/change-1') {
      if (body.hash !== approvals[0]?.hash) return [409, { error: 'request_changed' }]
      const answered = { ...approvals[0], state: body.allow ? 'allowed' : 'refused' }
      approvals = []; tell('approval.changed', answered); return answered
    }
    if (at === `/v1/connectors/chat/${chat}/c4`) {
      if (method === 'POST' && !connectFlow.step) connectFlow = { ...connectFlow, step: 'project' }
      return connectFlow
    }
    if (at === `/v1/connectors/chat/${chat}/c4/check`) {
      if (checkFails) return [400, { error: 'invalid_connection_request' }]
      assert.equal(body.step, connectFlow.step)
      if (body.step === 'project') connectFlow = { ...connectFlow, step: 'personal' }
      else if (body.step === 'personal') connectFlow = { ...connectFlow, step: 'credentials', redirect: 'http://127.0.0.1:9999/callback', fields: [{ id: 'clientId', label: 'Client ID' }, { id: 'clientSecret', label: 'Client secret', secret: true }] }
      else {
        assert.deepEqual(body.values, { clientId: 'synthetic-client', clientSecret: 'synthetic-secret' })
        connectFlow = { service: 'google', status: 'signin', url: 'https://accounts.example/authorize' }
      }
      return connectFlow
    }
    if (at === '/v1/connectors') return { services: [google], redirect: '', connections }
    if (at === '/v1/approvals/request-1') {
      if (body.hash !== drafts[0]?.hash) return [409, { error: 'request_changed' }]
      drafts = []; tell('drafts.state', { drafts }); return { state: 'allowed' }
    }
    if (at.endsWith('/permissions')) return { mode: 'read-only', approval: 'ask' }
    if (at === '/v1/settings/models') return { endpoints: {}, defaultEndpointId: '' }
    return {}
  }
  try {
    await fs.writeFile(path.join(work, 'index.html'), '<html><head><link rel="icon" href="data:image/svg+xml,%3Csvg%20xmlns=%22http://www.w3.org/2000/svg%22/%3E"></head><body><div id="root"></div><script type="module" src="/entry.tsx"></script></body></html>')
    await fs.writeFile(path.join(work, 'entry.tsx'), `import React, { useState } from 'react';import { createRoot } from 'react-dom/client';import { LocaleProvider } from '${src}/locale.tsx';import { Chat } from '${src}/chat/Chat.tsx';import { TranscriptCache } from '${src}/chat/transcriptCache.ts';import { HostConnection } from '${src}/chat/hostConnection.ts';import { readHostStream } from '${src}/api/controller.ts';import { BrowserEvents } from '${src}/browser/store.ts';import '${src}/styles/app.css';
const cache = new TranscriptCache();new HostConnection(cache, (cursors, signal, opened, receive, traffic) => readHostStream('qa', cursors, signal, opened, receive, traffic)).start();const events = new BrowserEvents(async () => ({}));const none = () => {};
function Journey(){const [away,setAway]=useState(false);return <LocaleProvider><div className="app">{away&&<button onClick={()=>setAway(false)}>Back to chat</button>}<Chat hidden={away} onConnections={()=>setAway(true)} outgoingTaken={none} browserEvents={events} userId="qa" cache={cache} id="${chat}" drawerOpen={false} filesOverlay={false} settingsVersion={0} onOpenApp={none} onSettings={none} onPlugins={none} isMain={false} onOpenMenu={none} onAccepted={none} onUnavailable={none} onTitleRefresh={none}/></div></LocaleProvider>}
createRoot(document.getElementById('root')).render(<Journey/>);`)
    const modules = await fs.realpath(path.join(root, 'frontend/node_modules'))
    const { build } = await import(pathToFileURL(path.join(modules, 'vite/dist/node/index.js')))
    await build({ configFile: false, logLevel: 'error', root: work, resolve: { alias: { 'react-dom': path.join(modules, 'react-dom'), react: path.join(modules, 'react') } }, build: { outDir: path.join(work, 'dist'), minify: false } })
    server = http.createServer(async (request, response) => {
      const url = new URL(request.url, 'http://127.0.0.1')
      if (!url.pathname.startsWith('/v1/')) {
        const file = url.pathname === '/' ? '/index.html' : url.pathname
        const type = { '.html': 'text/html', '.js': 'text/javascript', '.css': 'text/css' }[path.extname(file)] ?? 'application/octet-stream'
        const data = await fs.readFile(path.join(work, 'dist', file)).catch(() => undefined)
        response.writeHead(data ? 200 : 404, { 'Content-Type': type }).end(data); return
      }
      if (url.pathname === '/v1/host/stream') {
        response.writeHead(200, { 'Content-Type': 'text/event-stream' }); response.flushHeaders()
        streams.add(response); request.on('close', () => streams.delete(response))
        const after = JSON.parse(url.searchParams.get('cursors'))[chat] ?? -1
        events.filter(event => event.seq > after).forEach(event => tell('session', event)); tell('session.cursor', { cursor: seq }); return
      }
      let text = ''; for await (const chunk of request) text += chunk
      const body = text ? JSON.parse(text) : undefined
      if (url.pathname.startsWith('/v1/approvals/')) assert.equal(request.headers['x-user-id'], 'qa')
      if (request.method !== 'GET') calls.push({ method: request.method, path: url.pathname, from: url.searchParams.get('from'), body })
      const result = answer(request.method, url, body), [status, value] = Array.isArray(result) ? result : [200, result]
      response.writeHead(status, { 'Content-Type': 'application/json' }).end(JSON.stringify(value))
    })
    await new Promise(resolve => server.listen(0, '127.0.0.1', resolve))
    browser = await chromium.launch({ headless: true, ...(process.env.CHROME_PATH && { executablePath: process.env.CHROME_PATH }) })
    const page = await browser.newPage({ locale: 'en-US', viewport: { width: 1280, height: 1000 } })
    page.setDefaultTimeout(8000)
    page.on('pageerror', error => problems.push(String(error)))
    page.on('console', message => {
      if (message.type() !== 'error') return
      if (expectedStepErrors && /400 \(Bad Request\)/.test(message.text())) { expectedStepErrors--; return }
      if (!/409/.test(message.text())) problems.push(message.text())
    })
    const open = () => page.goto(`http://127.0.0.1:${server.address().port}/`)
    const card = name => page.getByRole('region', { name, exact: true })
    const button = (where, name) => where.getByRole('button', { name })
    const sent = () => calls.filter(call => call.path.endsWith('/messages')).map(call => [call.body.content, call.from])
    const settled = async check => { for (let left = 80; !await check(); left--) { assert.ok(left, 'not settled: ' + check); await page.waitForTimeout(50) } }
    await open()

    // One tap chooses, and the others are closed.
    await button(card('Which seat?'), /Window/).click()
    await card('Which seat?').getByText('Chosen').waitFor()
    assert.ok(await button(card('Which seat?'), /Aisle/).isDisabled())
    const add2 = card('What should I add?')
    await button(add2, 'Book').click(); await button(add2, 'Hat, scarf').click(); await button(add2, 'Send').click()
    await add2.getByText('Chosen').waitFor()

    const days = card('Your days')
    assert.equal(await days.getByRole('link', { name: 'Open' }).getAttribute('href'), 'https://calendar.example/1')
    await days.getByText('Nothing planned').waitFor(); await days.getByText('All day').waitFor()
    await button(days, 'Accept').click()
    await settled(() => button(days, 'Decline').isEnabled())
    assert.ok(await button(days, 'Accept').isDisabled())
    assert.deepEqual(sent(), [['Window', 'card'], ['Hat, scarf\nBook', 'card'], ['Accept “Dentist” on Monday, December 28, 9:00 AM – 9:30 AM.', 'card']])

    // The task card works on the task itself, and says so when another device was first.
    const plan = card('Morning plan')
    await button(plan, 'Pause task').click(); await button(plan, 'Resume task').waitFor()
    schedule = { ...schedule, updatedAt: 'elsewhere' }
    await button(plan, 'Resume task').click()
    await plan.getByText('The task changed. Reopen it before editing.').waitFor()
    await button(plan, 'Resume task').click(); await button(plan, 'Pause task').waitFor()
    await button(plan, 'Run now').click(); await plan.getByText('Instructions were delivered to the chat.').waitFor()
    // A run in progress blocks another run, not changes to the runs after it.
    schedule = { ...schedule, executionActive: true }
    streams.forEach(stream => stream.write('event: host\ndata: ' + JSON.stringify({ type: 'schedule/changed', data: {} }) + '\n\n'))
    await settled(() => button(plan, 'Run now').isDisabled())
    await button(plan, 'Pause task').click(); await button(plan, 'Resume task').waitFor()
    assert.equal(schedule.status, 'paused')
    await button(plan, 'Resume task').click(); await button(plan, 'Pause task').waitFor()
    // An edit starts from the version it opened with, so it cannot undo what another device did meanwhile.
    await button(plan, 'Edit task').click(); await plan.getByLabel('Task name').fill('Evening plan')
    schedule = { ...schedule, updatedAt: 'elsewhere again', record: { ...schedule.record, prompt: 'Plan my week' } }
    const reread = page.waitForResponse(response => response.url().endsWith('/schedules/' + task))
    streams.forEach(stream => stream.write('event: host\ndata: ' + JSON.stringify({ type: 'schedule/changed', data: {} }) + '\n\n'))
    await reread; await page.waitForTimeout(100)
    await button(plan, 'Save changes').click(); await plan.getByText('The task changed. Reopen it before editing.').waitFor()
    assert.equal(schedule.record.prompt, 'Plan my week')
    await button(plan, 'Cancel').click(); await button(plan, 'Edit task').click(); await plan.getByLabel('Task name').fill('Evening plan'); await button(plan, 'Save changes').click()
    await button(card('Evening plan'), 'Edit task').waitFor()

    // In-chat setup checks each step on the Host, with no Settings detour.
    const connect = card('Connect Gmail'), connected = card('Google')
    await connect.getByText('Kami can read what you tick. It never sends or permanently deletes anything without your approval.').waitFor()
    assert.deepEqual(await connect.getByRole('checkbox').evaluateAll(boxes => boxes.map(box => box.checked)), [true, false, false])
    await button(connect, 'Continue with Google').click()
    await connect.getByText('Google project', { exact: true }).waitFor()
    assert.equal(await connect.getByRole('link', { name: 'Open the setup page' }).getAttribute('href'), 'https://console.cloud.google.com/apis/library')
    checkFails = true; expectedStepErrors++
    await button(connect, 'Check this step').click()
    await connect.getByRole('alert').waitFor()
    // Reading the saved flow again keeps the step and what went wrong.
    const again = page.waitForResponse(response => response.url().endsWith(`/chat/${chat}/c4`))
    streams.forEach(stream => stream.write('event: host\ndata: ' + JSON.stringify({ type: 'extensions.changed', data: {} }) + '\n\n'))
    await again; await connect.getByRole('alert').waitFor()
    await connect.getByText('Google project', { exact: true }).waitFor()
    checkFails = false
    await button(connect, 'Check this step').click()
    await connect.getByText('Personal mode', { exact: true }).waitFor()
    // A fresh client restores the checked Host step; it does not restart setup.
    await open()
    await connect.getByText('Personal mode', { exact: true }).waitFor()
    await button(connect, 'Check this step').click()
    await page.setViewportSize({ width: 390, height: 1000 })
    await connect.getByText('http://127.0.0.1:9999/callback', { exact: true }).waitFor()
    assert.equal(await page.evaluate(() => { const list = document.querySelector('.transcript-scroll'); return list.scrollWidth > list.clientWidth }), false)
    assert.ok(await button(connect, 'Check this step').isDisabled())
    await connect.getByLabel('Client ID', { exact: true }).fill('synthetic-client')
    await connect.getByLabel('Client secret', { exact: true }).fill('synthetic-secret')
    assert.equal(await connect.getByLabel('Client secret').getAttribute('type'), 'password')
    await button(connect, 'Check this step').click()
    assert.equal(await connect.getByRole('link', { name: 'Continue in browser' }).getAttribute('href'), 'https://accounts.example/authorize')
    assert.equal(await page.evaluate(() => JSON.stringify([localStorage, sessionStorage]).includes('synthetic-secret')), false)
    // No external sign-in: the fixture delivers callback/continuation state while closed.
    await page.goto('about:blank')
    connectFlow = { service: 'google', status: 'resuming' }
    await open()
    await connected.getByText('Connected', { exact: true }).waitFor()
    connectFlow = { service: 'google', status: 'completed', account: 'synthetic@example.invalid' }
    streams.forEach(stream => stream.write('event: host\ndata: ' + JSON.stringify({ type: 'extensions.changed', data: {} }) + '\n\n'))
    await connected.getByText('synthetic@example.invalid · Connected', { exact: true }).waitFor()
    assert.equal(await connected.locator('button').count(), 0)
    await open()
    await connected.getByText('synthetic@example.invalid · Connected', { exact: true }).waitFor()
    assert.deepEqual(sent(), [['Window', 'card'], ['Hat, scarf\nBook', 'card'], ['Accept “Dentist” on Monday, December 28, 9:00 AM – 9:30 AM.', 'card']])
    assert.deepEqual(calls.filter(call => call.path === `/v1/connectors/chat/${chat}/c4`).map(call => call.body), [{ permissions: ['mail'] }])

    // An unknown card and one that imitates an approval are words without buttons. A choice that does it sends a message.
    await page.getByText('Three songs: A, B and C.').waitFor()
    const fake = page.getByText('Approval required: send the email.')
    assert.equal(await fake.locator('button').count(), 0)
    await button(card('Approval required'), 'Allow once').click(); await card('Approval required').getByText('Chosen').waitFor()
    assert.deepEqual(sent().at(-1), ['Allow once', 'card'])
    assert.deepEqual(calls.filter(call => /approvals|questions/.test(call.path)), [])
    assert.equal(drafts.length, 1)

    // Everything is still chosen after a restart.
    await open()
    await card('Which seat?').getByText('Chosen').waitFor()
    assert.equal(await button(card('Which seat?'), /Window/).getAttribute('aria-pressed'), 'true')
    assert.equal(await button(card('What should I add?'), 'Boots').getAttribute('aria-pressed'), 'false')
    assert.ok(await button(card('Your days'), 'Accept').isDisabled())
    if (shots) for (const [name, width, theme] of [['wide-light', 1280, 'light'], ['phone-dark', 390, 'dark']]) {
      await page.setViewportSize({ width, height: 2600 }); await page.evaluate(theme => { document.documentElement.dataset.theme = theme }, theme)
      await page.waitForTimeout(350); await page.screenshot({ path: path.join(shots, name + '.png') })
    }
    assert.equal(await page.evaluate(() => { const list = document.querySelector('.transcript-scroll'); return list.scrollWidth > list.clientWidth }), false)

    // Send approves the text on the screen; a version that changed meanwhile is not sent.
    const mail = card('Ready to send')
    await mail.getByLabel('Message', { exact: true }).fill('See you at 10.')
    drafts = [{ ...drafts[0], hash: 'h2' }]
    await button(mail, /^Send$/).click(); await mail.getByRole('alert').waitFor()
    tell('drafts.state', { drafts })
    await settled(async () => await mail.getByLabel('Message', { exact: true }).inputValue() === 'See you at 9.')
    await mail.getByLabel('Message', { exact: true }).fill('See you at 11.')
    await button(mail, /^Send$/).click(); await settled(() => drafts.length === 0)
    assert.deepEqual(calls.at(-1), { method: 'POST', path: '/v1/approvals/request-1', from: null, body: { allow: true, hash: 'h2', draft: { to: 'ana@example.com', subject: 'Friday', body: 'See you at 11.' } } })
    await mail.waitFor({ state: 'detached' })
    // A saved non-draft request arrives in this chat even after the turn ended.
    const held = { id: 'change-1', hash: 'v1', chat, kind: 'channel.post', state: 'waiting', title: 'Post to Work', detail: 'channel: Work\ntext: Hello <everyone>', reason: 'Share the update' }
    approvals = [held, { ...held, id: 'elsewhere', chat: 'another-chat', title: 'Another chat only' }]
    tell('approval.changed', held)
    const approval = card('Approval required').filter({ hasText: 'Post to Work' })
    await approval.getByText(held.detail, { exact: true }).waitFor()
    assert.equal(await page.getByText('Another chat only', { exact: true }).count(), 0)
    const beforeAnswer = calls.filter(call => call.path === '/v1/approvals/change-1').length
    assert.equal(beforeAnswer, 0, 'rendering never answers a request')
    // Reload reads the saved waiting list, without a live event or active turn.
    for (const width of [1280, 390]) {
      await page.setViewportSize({ width, height: 1000 })
      await open(); await approval.getByText(held.detail, { exact: true }).waitFor()
      assert.equal(await page.evaluate(() => { const list = document.querySelector('.transcript-scroll'); return list.scrollWidth > list.clientWidth }), false)
    }
    approvals = [{ ...held, hash: 'v2', detail: 'channel: Work\ntext: Updated' }]
    await button(approval, 'Allow once').click()
    await approval.getByText('Updated', { exact: false }).waitFor()
    assert.equal(calls.at(-1).body.hash, 'v1', 'a stale card submits its own hash; it cannot approve a newer request')
    await button(approval, 'Allow once').click()
    await approval.waitFor({ state: 'detached' })
    assert.deepEqual(calls.at(-1).body, { allow: true, hash: 'v2' })
    // Refusal is explicit too, and a decision elsewhere removes the controls.
    approvals = [{ ...held, hash: 'v3' }]; tell('approval.changed', approvals[0])
    await button(approval, 'Don’t allow').click(); await approval.waitFor({ state: 'detached' })
    assert.deepEqual(calls.at(-1).body, { allow: false, hash: 'v3' })
    approvals = [{ ...held, hash: 'v4' }]; tell('approval.changed', approvals[0])
    await button(approval, 'Allow once').waitFor()
    const count = calls.length
    approvals = []; tell('approval.changed', { ...held, state: 'done' })
    await approval.waitFor({ state: 'detached' })
    assert.equal(calls.length, count, 'answering elsewhere sends no second decision')
    assert.equal(expectedStepErrors, 0)
    assert.deepEqual(problems, [])
    console.log('cards journey passed')
  } finally {
    await browser?.close(); server?.closeAllConnections(); server?.close(); await fs.rm(work, { recursive: true, force: true })
  }
}
main().catch(error => { console.error(error); process.exitCode = 1 })

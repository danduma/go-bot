// The coding agents in the real app, in a browser at both widths: add two accounts, start two tasks from
// the chat, change one by telling Kami, answer the other's question, leave, reload, stop one, read the other's result.
// The server below plays the Host and the CLIs; no account, model or outside service is used.
// Run: node frontend/tests/agentsJourney.cjs [folder for screenshots]
const assert = require('node:assert/strict')
const fs = require('node:fs/promises')
const http = require('node:http')
const os = require('node:os')
const path = require('node:path')
const { pathToFileURL } = require('node:url')
const { chromium } = require('../../desktop/node_modules/playwright')
const root = path.resolve(__dirname, '..')
const main = '11111111-1111-4111-8111-111111111111', other = '22222222-2222-4222-8222-222222222222'

/** What Kami tells an agent, as the Host's record of the task has it. */
const told = text => `User: New external conversation messages:\n\n[task:x at 2026-12-26T10:00:00Z] Author: {"kind":"user","label":"Kami"}\n${text}\n`

/** A Host with one owner. It answers as docs/api.md says, and does in the chat what Kami would. */
function fakeHost() {
  const chats = { [main]: { events: [], questions: [], turn: 0 }, [other]: { events: [], questions: [], turn: 0 } }
  let approvals = []
  const streams = new Set(), accounts = [], tasks = []
  const codes = []
  let seq = 0, revision = 0, ids = 0, asked = 0
  const send = (stream, data) => stream.write('event: host\ndata: ' + JSON.stringify(data) + '\n\n')
  const tell = (type, data, sessionId) => streams.forEach(stream => send(stream, { ...(sessionId && { sessionId }), type, data }))
  const add = (chat, type, data) => { const event = { seq: ++seq, time: Date.now(), type, data }; chats[chat].events.push(event); tell('session', event, chat) }
  const version = () => ({ bootId: 'boot', revision: ++revision })
  const say = (chat, text, tools = []) => {
    const turn = ++chats[chat].turn
    add(chat, 'turn/start', { turn })
    for (const { name, run } of tools) {
      const callId = 'call-' + ++ids
      add(chat, 'assistant/message', { turn, step: ids, message: { id: 'tool-' + callId, blocks: [{ id: callId, type: 'tool', name, callId }] } })
      add(chat, 'tool/call', { turn, step: ids, call: { id: callId, name }, callId })
      run(); add(chat, 'tool/result', { callId, status: 'succeeded' })
    }
    add(chat, 'assistant/message', { turn, step: ++ids, message: { id: 'reply-' + ids, blocks: [{ id: 'b' + ids, type: 'text', text }] } })
    add(chat, 'turn/end', { turn, reason: { kind: 'completed' } })
  }
  const agent = { cli: 'codex', name: 'Codex', model: 'gpt-5-codex', effort: 'high' }
  const start = (job, description, step, more = {}) => {
    const id = 'task-' + ++ids, now = new Date().toISOString()
    tasks.push({ task: { id, job, description, parent: main, workspace: '/w', createdAt: now }, agent: { ...agent, account: accounts[0].account.id }, state: 'running', step, since: now, ...more, messages: [told(description), 'Assistant: I am starting.', 'Tool: Bash ls -la'] })
    tell('agent.task.started', { task: id, parent: main, job })
  }
  const update = (job, patch, event = 'progress') => { const task = tasks.find(item => item.task.job === job); Object.assign(task, patch); if (event) tell('agent.task.' + event, { task: task.task.id, parent: main, job }) }
  const questions = list => { chats[main].questions = list; tell('questions.state', { questions: list }, main) }
  /** Kami, as far as this journey needs it. */
  function hear(chat, text) {
    if (/two things/.test(text)) say(chat, 'Two agents are on it.', [
      { name: 'subagent', run: () => start('Researcher', 'Compare train fares to Lyon', 'Searching the web', { helpers: [{ task: { id: 'helper-1', job: 'Data analyst', description: 'Sort the fares', lead: 'x', workspace: '/w', createdAt: new Date().toISOString() }, agent: { ...agent, account: accounts[1].account.id, name: 'Codex 2' }, state: 'running', step: 'Reading a table', since: new Date().toISOString() }] }) },
      { name: 'subagent', run: () => start('Writer of the trip plan', 'Write a plan for the weekend', 'Writing plan.md') },
    ])
    else if (/Geneva/.test(text)) { update('Researcher', { step: 'Searching fares to Geneva', messages: [told('Compare train fares to Lyon'), 'Assistant: I am starting.', 'User: Updated instructions from Kami:\nYou lead a task.\n\n' + told('Look at Geneva instead.').slice(6), 'Assistant: Now I look at Geneva.'] }, 'progress'); say(chat, 'I told the researcher.') }
    else if (/Claude again/.test(text)) say(chat, 'Please sign in again.', [{ name: 'agent_account', run: () => {
      const account = accounts.find(item => item.account.id === 'claude-1')
      account.signIn = { id: 'chat-attempt-3', cli: 'claude', accountId: 'claude-1', state: 'waiting', url: 'https://claude.example/third', needsCode: true, askedAt: new Date().toISOString() }
      tell('agent.signin.started', account.signIn)
    } }])
    else if (/Claude/.test(text)) say(chat, 'Please sign in.', [{ name: 'agent_account', run: () => {
      const view = { id: 'chat-attempt', cli: 'claude', accountId: 'claude-1', state: 'waiting', url: 'https://claude.example/login', needsCode: true, askedAt: new Date().toISOString() }
      accounts.push({ account: { id: 'claude-1', cli: 'claude', name: 'Claude', enabled: true, source: 'signed-in', createdAt: new Date().toISOString() }, signedIn: false, quota: { known: false, blocked: false }, models: [], signIn: view })
      tell('agent.signin.started', view)
    } }])
    else say(chat, 'All right.')
  }
  function ask() {
    const question = { id: 'q', question: 'Which day do you leave?', options: [{ label: 'Friday' }, { label: 'Saturday' }] }
    update('Writer of the trip plan', { state: 'waiting', questions: [{ id: 'q', kind: 'question', title: question.question }] }, 'waiting')
    questions([{ callId: 'ask-1', turn: chats[main].turn, step: 1, state: 'continued', questions: [question] }])
  }
  /** A command of Kami itself that asks for permission. */
  const permit = () => questions([{ callId: 'permit-1', turn: chats[main].turn, step: 1, state: 'open', questions: [{ id: 'approval', question: 'Allow this operation?', options: [{ label: 'Allow once' }, { label: 'Deny' }] }], approval: { tool: 'shellexecute', reason: 'Write outside the workspace', detail: 'touch /tmp/x', toolCallId: 'c' } }])
  /** Questions with these texts wait in the main chat, and no others. */
  const wait = (...texts) => questions(texts.map(text => ({ callId: text, turn: chats[main].turn, step: 1, state: 'open', questions: [{ id: 'q', question: text }] })))
  const signIn = (id, patch, event) => { const account = accounts.find(item => item.signIn?.id === id); Object.assign(account.signIn, patch); if (event) tell('agent.signin.' + event, account.signIn); return account }
  function answer(method, url, body) {
    const at = url.pathname, chat = Object.keys(chats).find(id => at.startsWith('/v1/sessions/' + id + '/'))
    if (at === '/v1/host/start') return { mainSessionId: main }
    if (at === '/v1/sessions') return { sessions: [{ sessionId: other, title: 'Garden', createdAt: '2026-12-25T10:00:00Z' }] }
    if (at === '/v1/board/settings') return { look: '', name: '', shifts: true, introduced: true, personality: '' }
    if (at === '/v1/topics') return { topics: [] }
    if (at === '/v1/waiting') return { approvals, signIns: [], questions: Object.entries(chats).flatMap(([sessionId, { questions }]) => questions.map(item => ({ sessionId, ...item }))) }
    if (chat) {
      const state = chats[chat]
      if (at.endsWith('/transcript')) return { events: state.events, before: null, throughSeq: seq, queue: [], questions: state.questions, drafts: [] }
      if (at.endsWith('/messages')) {
        const id = url.searchParams.get('id')
        add(chat, 'user/message', { id, blocks: [{ id: 't' + seq, type: 'text', text: body.content }] })
        setTimeout(() => hear(chat, body.content), 40)
        return { messageId: id }
      }
      if (at.endsWith('/questions/ask-1/answer')) {
        questions([]); asked++
        update('Writer of the trip plan', { state: 'running', questions: undefined, step: 'Writing for ' + body.answers[0].selected[0] }, 'progress')
        return {}
      }
      if (at.endsWith('/questions/permit-1/answer')) { questions([]); return {} }
      if (at.endsWith('/permissions')) return { mode: 'read-only', approval: 'ask' }
    }
    if (at === '/v1/agents') return { ...version(), clis: [{ id: 'codex', name: 'Codex', version: accounts.length ? '0.150.0' : undefined, installing: accounts.some(item => item.signIn?.state === 'installing'), channels: true }, { id: 'claude', name: 'Claude Code', installing: false, channels: true }, { id: 'agy', name: 'Antigravity', installing: false, channels: false }, { id: 'opencode', name: 'OpenCode', installing: false, channels: true }], accounts }
    if (at === '/v1/agents/accounts' && method === 'POST') {
      const number = accounts.length + 1, id = 'account-' + number
      const view = { id: 'attempt-' + number, cli: body.cli, accountId: id, state: 'installing', needsCode: false, askedAt: new Date().toISOString() }
      accounts.push({ account: { id, cli: body.cli, name: number > 1 ? 'Codex ' + number : 'Codex', enabled: true, source: 'signed-in', createdAt: new Date().toISOString() }, signedIn: false, quota: { known: false, blocked: false }, models: [], signIn: view })
      return [201, view]
    }
    if (at === '/v1/agents/accounts/claude-1/sign-in') {
      const account = accounts.find(item => item.account.id === 'claude-1')
      account.signIn = { id: account.signIn.id === 'chat-attempt' ? 'chat-attempt-2' : 'chat-attempt-4', cli: 'claude', accountId: 'claude-1', state: 'waiting', url: 'https://claude.example/again', needsCode: true, askedAt: account.signIn.askedAt }
      return [201, account.signIn]
    }
    if (at === '/v1/agents/sign-ins/chat-attempt-2/code') { codes.push(body.code); signIn('chat-attempt-2', { state: 'checking' }); return accounts.find(item => item.account.id === 'claude-1').signIn }
    if (at === '/v1/approvals/change-1') { approvals = []; tell('approval.changed', { id: 'change-1', state: 'allowed' }); return { state: 'allowed' } }
    if (at === '/v1/agents/order') { accounts.sort((a, b) => body.accounts.indexOf(a.account.id) - body.accounts.indexOf(b.account.id)); return {} }
    const [, kind, id, action] = /^\/v1\/agents\/(accounts|tasks)\/([^/]+)(?:\/(\w+))?$/.exec(at) ?? []
    if (kind === 'accounts') {
      const account = accounts.find(item => item.account.id === id)
      if (method === 'DELETE') {
        if (!url.searchParams.get('stopActivity') && tasks.some(task => task.state === 'running' && task.agent.account === id)) return [409, { error: 'account_in_use', message: 'Tasks are working on it.', tasks: [] }]
        accounts.splice(accounts.indexOf(account), 1); tell('agent.account.removed', { cli: 'codex', accountId: id }); return [204]
      }
      if (method === 'PATCH') { Object.assign(account.account, body); tell('agent.account.changed', { cli: 'codex', accountId: id }) }
      return account
    }
    if (at === '/v1/agents/tasks') return { ...version(), tasks: tasks.map(({ messages, result, talk, ...status }) => status) }
    if (kind === 'tasks') {
      const task = tasks.find(item => item.task.id === id)
      if (action === 'stop') { update(task.task.job, { state: 'cancelled', step: undefined, helpers: undefined }, 'cancelled'); return {} }
      return { ...version(), ...task }
    }
    if (at === '/v1/settings/models') return { endpoints: {}, defaultEndpointId: '' }
    if (at.startsWith('/v1/host/extensions') || at.startsWith('/v1/host/schedules')) return []
    if (at === '/v1/host/mcp') return { status: { servers: [] } }
    if (at === '/v1/apps') return { apps: [] }
    return {}
  }
  say(main, 'Hello.'); say(main, 'What shall we do?'); say(other, 'The roses are fine.')
  function stream(request, response, url) {
    response.writeHead(200, { 'Content-Type': 'text/event-stream' }); response.flushHeaders()
    streams.add(response); request.on('close', () => streams.delete(response))
    const cursors = JSON.parse(url.searchParams.get('cursors'))
    for (const [id, { events, questions }] of Object.entries(chats)) {
      if (cursors[id] !== undefined) events.filter(event => event.seq > (cursors[id] ?? -1)).forEach(data => send(response, { sessionId: id, type: 'session', data }))
      send(response, { sessionId: id, type: 'session.cursor', data: { cursor: seq } }); send(response, { sessionId: id, type: 'questions.state', data: { questions } })
    }
  }
  const hold = () => { approvals = [{ id: 'change-1', hash: 'v1', chat: main, kind: 'agent.command', state: 'waiting', title: 'Run a command', detail: 'npm publish --dry-run' }]; tell('approval.changed', approvals[0]) }
  /** A reply that goes on until something else ends it. */
  const begin = () => add(main, 'turn/start', { turn: ++chats[main].turn })
  return { answer, stream, begin, hold, permit, wait, codes, accounts, tasks, signIn, update, ask, asked: () => asked }
}

async function run(browser, port, host, width, shots) {
  const context = await browser.newContext({ locale: 'en-US', viewport: { width, height: 900 } }), page = await context.newPage(), problems = []
  page.setDefaultTimeout(8000)
  page.on('pageerror', error => problems.push(String(error)))
  page.on('console', message => { if (message.type() === 'error' && !/409 \(Conflict\)/.test(message.text())) problems.push(message.text() + ' ' + message.location().url) })
  await page.addInitScript(() => localStorage.setItem('kami.web-account', JSON.stringify({ userId: 'qa', appAccess: 'x' })))
  const button = (name, where = page) => where.getByRole('button', { name, exact: typeof name === 'string' })
  const settled = async (check, what) => { for (let left = 160; !await check(); left--) { assert.ok(left, 'not settled: ' + what); await page.waitForTimeout(50) } }
  const shot = async name => { if (shots) { await page.waitForTimeout(400); await page.screenshot({ path: path.join(shots, width + '-' + name + '.png') }) } }
  const fits = async what => assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth || [...document.querySelectorAll('.transcript-scroll, .model-settings, dialog[open]')].some(item => item.scrollWidth > item.clientWidth + 1)), false, what + ' is wider than the screen')
  try {
    await page.goto(`http://127.0.0.1:${port}/settings/agents`)

    // The first account. The dialog is closed while Codex installs, and shows the code when it is opened again.
    await page.getByText('Kami needs at least one agent to do bigger work').waitFor()
    await fits('the empty page'); await shot('empty')
    await button(/^Codex/).click()
    const dialog = page.getByRole('dialog')
    await dialog.getByText('Installing Codex…').waitFor()
    await button('Close', dialog).click(); await dialog.waitFor({ state: 'detached' })
    await page.getByText('Signing in…').waitFor()
    host.signIn('attempt-1', { state: 'waiting', url: 'https://auth.example/device', userCode: 'WXYZ-1234' }, 'link')
    await button('Add account').click()
    await dialog.getByText('WXYZ-1234').waitFor()
    assert.equal(await dialog.getByRole('link', { name: 'Open sign-in page' }).getAttribute('href'), 'https://auth.example/device')
    await fits('the sign-in'); await shot('sign-in')
    // A reload does not lose it either, because it lives on the Host.
    await page.reload()
    await button('Continue sign-in').click(); await dialog.getByText('WXYZ-1234').waitFor()
    const signedIn = number => {
      const account = host.signIn('attempt-' + number, { state: 'done' })
      Object.assign(account, { signedIn: true, models: [{ id: 'gpt-5-codex', name: 'GPT-5 Codex' }], quota: { known: true, plan: 'Plus', blocked: false, windows: [{ name: '5h', usedPercent: 38, resetsAt: new Date(Date.now() + 3600e3).toISOString() }, { name: 'weekly', usedPercent: 91, resetsAt: new Date(Date.now() + 3 * 864e5).toISOString() }] } })
      account.account.login = { name: `me${number}@example.invalid`, plan: 'Plus' }
      host.signIn('attempt-' + number, {}, 'completed')
    }
    signedIn(1)
    await dialog.getByText('Signed in.').waitFor(); await button('Done', dialog).click()
    await page.getByText('Plus · Ready').waitFor()
    assert.equal(await page.getByRole('meter', { name: 'Codex · Weekly' }).getAttribute('aria-valuenow'), '91')

    await button('Add account').click(); await button(/^Codex/, dialog).click()
    await dialog.getByText('Installing Codex…').waitFor()
    signedIn(2)
    await dialog.getByText('Signed in.').waitFor(); await button('Done', dialog).click()
    await button('Move Codex 2 up').click()
    await settled(() => host.accounts[0].account.id === 'account-2', 'order')
    await page.getByText('1. Codex 2').waitFor()
    await button('Move Codex 2 down').click(); await page.getByText('2. Codex 2').waitFor(); await settled(() => host.accounts[0].account.id === 'account-1', 'order back')
    await button('Details of Codex', page).click(); await page.getByText('GPT-5 Codex').waitFor(); await page.getByText('0.150.0').waitFor()
    await page.getByLabel('When to use it').fill('For code'); await button('Save').click()
    await settled(() => host.accounts[0].account.note === 'For code', 'note')
    await fits('the accounts'); await shot('accounts')

    // Two tasks from the chat. Their cards stay below the reply that started them.
    await button(/Back/).click()
    const say = async text => { await page.locator('.composer textarea').fill(text); await page.keyboard.press('Enter') }
    const card = job => page.getByRole('region', { name: job, exact: true })
    await say('Please do two things for my trip')
    const research = card('Researcher'), plan = card('Writer of the trip plan')
    await research.getByText('Searching the web').waitFor(); await plan.getByText('Writing plan.md').waitFor()
    await research.getByText('Data analyst').waitFor(); await research.getByText('Codex · gpt-5-codex high', { exact: true }).waitFor()
    assert.equal(await page.locator('.agent-task').count(), 2)
    await button('Tasks running: 2').waitFor()
    await fits('the chat'); await shot('tasks')

    // The Host tells of no step, so an open page finds out by itself.
    await say('Let the researcher look at Geneva instead')
    await research.getByText('Searching fares to Geneva').waitFor()
    await button('Show the work', research).click(); await research.getByText('Now I look at Geneva.').waitFor()
    await research.getByText('Look at Geneva instead.').waitFor()
    assert.doesNotMatch(await research.innerText(), /New external|Author:|User:|Assistant:|Updated instructions/)
    await fits('the log'); await shot('log')

    // The question waits in the chat, on the bell and in the list of chats, wherever the owner is.
    const chats = async name => { if (await page.locator('.sidebar.drawer-open').count() === 0) await button(width > 760 ? 'Chats' : 'Open chats').first().click(); await page.locator('.chat-link', { hasText: name }).click() }
    await page.goto(`http://127.0.0.1:${port}/chat/${other}`); await page.getByText('The roses are fine.').waitFor()
    assert.equal(await page.locator('.agent-task').count(), 0)
    host.ask()
    await button('Waiting for you: 1').click()
    await fits('the bell'); await shot('bell')
    await page.getByRole('region', { name: 'Waiting for you' }).getByRole('button', { name: /Which day do you leave/ }).click()
    await plan.getByText('Waiting for an answer').waitFor()
    const question = page.locator('[data-request="ask-1"]')
    await settled(() => question.evaluate(item => item.contains(document.activeElement)), 'focus on the question')
    await question.getByText('Friday').click(); await button('Send answer', question).click()
    await plan.getByText('Writing for Friday').waitFor(); assert.equal(host.asked(), 1)
    await button('Waiting for you').waitFor()

    // To another chat and back, then a reload. Both still run.
    host.ask(); await button('Waiting for you: 1').waitFor()
    if (width > 760) { await page.locator('.rail-links > button').first().click() } else await page.locator('[aria-controls="chat-sidebar"]').locator('visible=true').first().click()
    await page.locator('.chat-row', { hasText: 'Kami' }).getByText('Answer needed').waitFor(); await shot('chats')
    await page.locator('.chat-link', { hasText: 'Garden' }).click(); await page.getByText('The roses are fine.').waitFor()
    await button('Tasks running: 2').click(); await page.getByRole('region', { name: 'Running tasks' }).getByRole('button', { name: /Researcher/ }).click()
    await research.getByText('Searching fares to Geneva').waitFor()
    await question.getByText('Friday').click(); await button('Send answer', question).click()
    await page.reload()
    await research.getByText('Working').first().waitFor(); await plan.getByText('Writing for Friday').waitFor()
    // Still in place: the later messages come after the cards.
    assert.ok(await page.evaluate(() => { const card = document.querySelector('.agent-task'), text = [...document.querySelectorAll('.message')].find(item => item.textContent.includes('I told the researcher.')); return Boolean(card.compareDocumentPosition(text) & Node.DOCUMENT_POSITION_FOLLOWING) }))

    // The bell also finds a request to allow, which its card loads on its own.
    await page.goto(`http://127.0.0.1:${port}/chat/${other}`); await page.getByText('The roses are fine.').waitFor()
    host.hold(); await button('Waiting for you: 1').click(); await button(/Run a command/).click()
    const request = page.locator('[data-request="change-1"]')
    await request.getByText('npm publish --dry-run').waitFor()
    await settled(() => request.evaluate(item => item === document.activeElement), 'focus on the request')
    await page.waitForTimeout(300) // Cards above it have loaded by now.
    assert.ok(await request.evaluate(item => { const box = item.getBoundingClientRect(), panel = item.closest('.transcript-scroll').getBoundingClientRect(); return box.top >= panel.top && box.bottom <= panel.bottom + 1 }), 'the request is in view')
    assert.ok(await request.getByRole('button', { name: 'Don’t allow' }).isVisible())
    await shot('approval'); await button('Allow once', request).click(); await request.waitFor({ state: 'detached' })

    // A command that asks for permission comes as a question of the Host, and is an approval for the owner.
    await page.goto(`http://127.0.0.1:${port}/chat/${other}`); await page.getByText('The roses are fine.').waitFor()
    host.permit(); await button('Waiting for you: 1').click()
    await page.getByRole('region', { name: 'Waiting for you' }).getByRole('button', { name: /Write outside the workspace.*Approval needed/s }).waitFor()
    await shot('permission'); await page.keyboard.press('Escape')
    if (width > 760) { await page.locator('.rail-links > button').first().click() } else await page.locator('[aria-controls="chat-sidebar"]').locator('visible=true').first().click()
    await page.locator('.chat-row', { hasText: 'Kami' }).getByText('Approval needed').waitFor()
    await page.locator('.chat-link', { hasText: 'Kami' }).click()
    await button('Allow once', page.locator('[data-request="permit-1"]')).click(); await button('Waiting for you').waitFor()

    // The bell follows a second question, an answer to one of two, and a question in place of another.
    await page.goto(`http://127.0.0.1:${port}/chat/${other}`); await page.getByText('The roses are fine.').waitFor()
    const bell = page.getByRole('region', { name: 'Waiting for you' }), waits = async (...texts) => {
      host.wait(...texts)
      await settled(async () => { const rows = await bell.getByRole('button', { name: /^Which/ }).allInnerTexts(); return rows.length === texts.length && texts.every((text, i) => rows[i].includes(text)) }, 'the bell lists ' + texts)
      await button('Waiting for you: ' + texts.length).waitFor()
    }
    host.wait('Which train?'); await button('Waiting for you: 1').click()
    await waits('Which train?', 'Which hotel?'); await fits('two questions on the bell'); await shot('bell-two')
    await waits('Which hotel?'); await waits('Which museum?')
    host.wait(); await button('Waiting for you').waitFor()

    // An account that is in use is removed only after a second question.
    await page.goto(`http://127.0.0.1:${port}/settings/agents`); await page.getByText('Plus · Ready · Tasks running: 2').waitFor()
    await button('Details of Codex').click(); await button('Remove').click(); await button('Remove').click()
    await page.getByText('Tasks are working on this account. Removing it stops them.').waitFor()
    await button('Stop them and remove').waitFor(); await button('Cancel').click()
    await button(/Back/).click(); await page.goto(`http://127.0.0.1:${port}/`)

    // Stop one; the other finishes, and its result and the messages of its agents open in the card.
    await button('Stop', research).click(); await research.getByText('Stopped').waitFor()
    assert.equal(await button('Stop', research).count(), 0)
    await button('Tasks running: 1').waitFor()
    host.update('Writer of the trip plan', { state: 'completed', step: undefined, result: { id: 'r', content: [{ type: 'text', text: 'Leave on **Friday** at 9.' }] }, messages: [told('Write a plan for the weekend'), 'Tool: Write plan.md', 'Assistant: Leave on **Friday** at 9.'], talk: [{ at: new Date().toISOString(), kind: 'message', from: 'a', fromName: 'Researcher', to: 'b', toName: 'Writer', text: 'The fare is 40 euros.', state: 'delivered' }] }, 'completed')
    await plan.getByText('Done', { exact: true }).waitFor(); await button('Show the result', plan).click()
    await plan.getByText('Leave on Friday at 9.').waitFor(); await plan.getByText('The fare is 40 euros.').waitFor()
    assert.equal(await page.getByText('Leave on Friday at 9.').count(), 1)
    assert.equal(await page.getByRole('button', { name: /^Tasks running/ }).count(), 0)
    await fits('the result'); await shot('result')

    // A sign-in that Kami begins is a card in the chat. When it ends too late, the card offers another.
    await say('Add my Claude account')
    const login = card('Sign in to Claude Code')
    await login.getByLabel('Code or address from that page').waitFor()
    host.signIn('chat-attempt', { state: 'expired' }, 'expired')
    await button('Start a new sign-in', login).click()
    assert.equal(await login.getByRole('link', { name: 'Open sign-in page' }).getAttribute('href'), 'https://claude.example/again')
    await login.getByLabel('Code or address from that page').fill(' secret-code '); await fits('the sign-in card'); await shot('sign-in-card')
    await button('Continue', login).click(); await login.getByText('Checking the sign-in…').waitFor()
    assert.deepEqual(host.codes, ['secret-code'])
    Object.assign(host.accounts.find(item => item.account.id === 'claude-1'), { signedIn: true })
    host.signIn('chat-attempt-2', { state: 'done' }, 'completed'); await login.getByText('Signed in.').waitFor()

    // The same for an account that was there before: its card stands at the message that asked, and another try and a reload keep it.
    await page.reload(); await login.getByText('Signed in.').waitFor()
    await say('Sign in to Claude again')
    await login.getByRole('link', { name: 'Open sign-in page' }).waitFor()
    assert.equal(await login.count(), 1)
    host.signIn('chat-attempt-3', { state: 'expired' }, 'expired')
    await button('Start a new sign-in', login).click()
    await login.getByLabel('Code or address from that page').waitFor()
    await page.reload(); await login.getByLabel('Code or address from that page').waitFor()
    assert.ok(await login.evaluate(card => { const text = [...document.querySelectorAll('.message')].find(item => item.textContent.includes('Please sign in again.')); return Boolean(text && !(card.compareDocumentPosition(text) & Node.DOCUMENT_POSITION_DISCONNECTED) && [...document.querySelectorAll('.message')].filter(item => item.textContent.includes('Please sign in.')).every(old => card.compareDocumentPosition(old) & Node.DOCUMENT_POSITION_PRECEDING)) }), 'the card is at the later message')
    await shot('sign-in-again')
    assert.deepEqual(problems, [])
  } catch (error) {
    if (shots) await page.screenshot({ path: path.join(shots, width + '-failed.png') })
    if (problems.length) console.error(problems)
    throw error
  } finally { await context.close() }
}

function serve(host, dist) {
  return http.createServer(async (request, response) => {
    const url = new URL(request.url, 'http://127.0.0.1')
    if (!url.pathname.startsWith('/v1/')) {
      const type = { '.js': 'text/javascript', '.css': 'text/css', '.svg': 'image/svg+xml', '.woff2': 'font/woff2' }[path.extname(url.pathname)]
      const data = await fs.readFile(path.join(dist, type ? url.pathname : 'index.html')).catch(() => undefined)
      response.writeHead(data ? 200 : 404, { 'Content-Type': type ?? 'text/html' }).end(data); return
    }
    if (url.pathname === '/v1/host/stream') { host.stream(request, response, url); return }
    let text = ''; for await (const chunk of request) text += chunk
    const body = /json/.test(request.headers['content-type']) && text ? JSON.parse(text) : undefined
    if (url.pathname.startsWith('/v1/agents')) assert.equal(request.headers['x-user-id'], 'qa')
    const result = host.answer(request.method, url, body), [status, value] = Array.isArray(result) && typeof result[0] === 'number' ? result : [200, result]
    response.writeHead(status, { 'Content-Type': 'application/json' }).end(status === 204 ? undefined : JSON.stringify(value))
  })
}

async function journey() {
  const work = await fs.mkdtemp(path.join(os.tmpdir(), 'kami-agents-journey-')), shots = process.argv[2], servers = []
  let browser
  try {
    const { build } = await import(pathToFileURL(path.join(await fs.realpath(path.join(root, 'node_modules')), 'vite/dist/node/index.js')))
    await build({ configFile: false, logLevel: 'error', root, build: { outDir: path.join(work, 'dist'), emptyOutDir: true, minify: false } })
    browser = await chromium.launch({ headless: true, ...(process.env.CHROME_PATH && { executablePath: process.env.CHROME_PATH }) })
    await Promise.all([1280, 390].map(async width => {
      const host = fakeHost(), server = serve(host, path.join(work, 'dist'))
      servers.push(server)
      await new Promise(resolve => server.listen(0, '127.0.0.1', resolve))
      await run(browser, server.address().port, host, width, shots); console.log('agents journey passed at ' + width)
    }))
  } finally {
    await browser?.close(); servers.forEach(server => { server.closeAllConnections(); server.close() }); await fs.rm(work, { recursive: true, force: true })
  }
}
// The phone's journey plays with the same Host.
if (require.main === module) journey().catch(error => { console.error(error); process.exitCode = 1 })
module.exports = { fakeHost, main }

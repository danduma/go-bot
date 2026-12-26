import test from 'node:test'
import assert from 'node:assert/strict'
import { AgentsManager } from '../src/agents/AgentsManager.ts'
import { agentCalls, type AgentAccount, type AgentsSnapshot, type AgentSignIn, type AgentTask, type AgentTaskDetail, type AgentTaskList } from '../src/api/agentCalls.ts'
import { accountState, elapsed, resetTime, taskState, windowName } from '../src/agents/text.ts'
import { placeCards } from '../src/agents/placeCards.ts'
import { taskLog } from '../src/agents/taskLog.ts'
import { WaitingList, type WaitingQuestion } from '../src/agents/waiting.ts'
import { TranscriptCache } from '../src/chat/transcriptCache.ts'
import { HostConnection } from '../src/chat/hostConnection.ts'
import { textMessage, type Message } from '../src/chat/transcript.ts'
import { CHIEF, teamLooks } from '../src/bots/looks.ts'
import { CAST } from '../src/bots/bits.ts'
import { dictionaries } from '../src/i18n/translate.ts'
import locale from '../src/i18n/languages.cjs'

const tick = () => new Promise(resolve => setTimeout(resolve, 1))
const account = (id: string, more: Partial<AgentAccount> = {}): AgentAccount => ({
  account: { id, cli: 'codex', name: id, enabled: true, source: 'signed-in', createdAt: '2026-12-26T10:00:00Z' },
  signedIn: true, quota: { known: false, blocked: false }, models: [], ...more,
})
const attempt = (id: string, accountId: string, more: Partial<AgentSignIn> = {}): AgentSignIn => ({ id, cli: 'codex', accountId, state: 'waiting', needsCode: false, askedAt: '2026-12-26T10:00:00Z', ...more })
const task = (id: string, more: Partial<AgentTask> = {}): AgentTask => ({
  task: { id, job: 'Researcher', description: id, parent: 'chat', workspace: '/w', createdAt: '2026-12-26T10:00:00Z' }, state: 'running', ...more,
})

/** A Host that answers with what the test put into it, and only when the test lets it. */
function host() {
  const state = {
    boot: 'boot-1', revision: 0, accounts: [] as AgentAccount[], tasks: [] as AgentTask[], detail: {} as Partial<AgentTaskDetail>,
    reads: [] as string[], sent: [] as [string, string, unknown][], hold: undefined as Promise<void> | undefined, answers: {} as Record<string, unknown>, fail: undefined as unknown,
  }
  const send = async (path: string, options?: RequestInit) => {
    const method = options?.method ?? 'GET'
    if (method !== 'GET') {
      state.sent.push([method, path, options?.body ? JSON.parse(String(options.body)) : undefined])
      if (state.fail) throw state.fail
      return structuredClone(state.answers[method + ' ' + path])
    }
    state.reads.push(path)
    const version = { bootId: state.boot, revision: ++state.revision }
    const answer = structuredClone(path === '/v1/agents' ? { ...version, clis: [{ id: 'codex', name: 'Codex', installing: false, channels: true }], accounts: state.accounts }
      : path === '/v1/agents/tasks' ? { ...version, tasks: state.tasks } : { ...version, ...state.tasks.find(item => path.endsWith(item.task.id)), ...state.detail })
    await state.hold
    if (state.fail) throw state.fail
    return answer
  }
  return { state, manager: new AgentsManager(agentCalls(send as Parameters<typeof agentCalls>[0]), () => true) }
}
const snapshot = (bootId: string, revision: number, accounts: AgentAccount[]): AgentsSnapshot => ({ bootId, revision, clis: [], accounts })
const names = (manager: AgentsManager) => manager.overview.accounts.map(row => row.id)

test('an older snapshot is ignored, and a new boot is always taken', () => {
  const { manager } = host()
  manager.takeSnapshot(snapshot('a', 7, [account('new')]))
  manager.takeSnapshot(snapshot('a', 6, [account('old')]))
  assert.deepEqual(names(manager), ['new'])
  manager.takeSnapshot(snapshot('b', 1, [account('restarted')]))
  assert.deepEqual(names(manager), ['restarted'])
  // An answer that the Host gave before it started again can arrive last.
  manager.takeSnapshot(snapshot('a', 9, [account('before')]))
  assert.deepEqual(names(manager), ['restarted'])
})

test('older lists of tasks are ignored too, on their own', () => {
  const { manager } = host()
  const list = (revision: number, tasks: AgentTask[]): AgentTaskList => ({ bootId: 'a', revision, tasks })
  manager.takeSnapshot(snapshot('a', 9, []))
  manager.takeTasks(list(5, [task('one')])) // The accounts were read later, which says nothing about tasks.
  manager.takeTasks(list(4, []))
  assert.equal(manager.task('one')?.state, 'running')
})

test('an event for a removed account does not bring it back', async () => {
  const { manager, state } = host()
  state.accounts = [account('one'), account('two')]
  const stop = manager.start(); await tick()
  let release!: () => void
  state.hold = new Promise(resolve => { release = resolve })
  manager.received('agent.quota.changed', { accountId: 'one' }) // Begins a read that still has the account.
  manager.received('agent.account.removed', { cli: 'codex', accountId: 'one' })
  assert.deepEqual(names(manager), ['two'])
  manager.received('agent.signin.completed', attempt('late', 'one', { state: 'done' }))
  assert.equal(manager.account('one'), undefined)
  release(); await tick(); await tick()
  assert.deepEqual(names(manager), ['two'])
  stop()
})

test('a sign-in result for a cancelled attempt is ignored', async () => {
  const { manager, state } = host()
  state.accounts = [account('one', { signedIn: false, signIn: attempt('try', 'one') })]
  const stop = manager.start(); await tick()
  assert.equal(manager.signIn('try')?.state, 'waiting')
  await manager.cancelSignIn('try')
  assert.equal(manager.signIn('try'), undefined)
  manager.received('agent.signin.completed', attempt('try', 'one', { state: 'done' }))
  await tick()
  assert.equal(manager.signIn('try'), undefined)
  assert.equal(manager.account('one')?.signIn, undefined)
  stop()
})

test('a cancel that did not reach the Host leaves the attempt open', async () => {
  const { manager, state } = host()
  state.accounts = [account('one', { signIn: attempt('try', 'one') })]
  const stop = manager.start(); await tick()
  state.fail = new Error('offline')
  await assert.rejects(manager.cancelSignIn('try'))
  assert.equal(manager.signIn('try')?.state, 'waiting')
  stop()
})

test('reconnect reads everything again and drops a read that hangs', async () => {
  const { manager, state } = host()
  const cache = new TranscriptCache()
  let open!: () => void
  const connection = new HostConnection(cache, (_cursors, signal, opened) => { open = opened; return new Promise(resolve => signal.addEventListener('abort', () => resolve())) }, undefined, undefined, manager)
  connection.start(); open()
  const stop = manager.start(); await tick()
  const before = state.reads.length
  state.hold = new Promise(() => {}) // The network went away under this one.
  manager.received('agent.task.started', { task: 'x' })
  state.hold = undefined
  state.accounts = [account('one')]; state.tasks = [task('x')]
  connection.restart(); open(); await tick()
  assert.ok(state.reads.slice(before).includes('/v1/agents'))
  assert.deepEqual(names(manager), ['one'])
  assert.equal(manager.task('x')?.state, 'running')
  connection.stop(); stop()
})

test('Host events reach the agents without touching chats', () => {
  const heard: string[] = [], cache = new TranscriptCache()
  let deliver!: (kind: string, data: unknown) => void
  const connection = new HostConnection(cache, (_c, _s, opened, event) => { opened(); deliver = event; return new Promise(() => {}) }, undefined, undefined,
    { connection: () => {}, received: type => heard.push(type) })
  connection.start()
  deliver('host', { type: 'agent.task.queued', data: { task: 't' } }); deliver('host', { type: 'sessions.changed', data: {} })
  assert.deepEqual(heard, ['agent.task.queued'])
  connection.stop()
})

test('a link shows at once, and an answer that was slower does not take it back', async () => {
  const { manager, state } = host()
  const stop = manager.start(); await tick()
  state.answers['POST /v1/agents/accounts'] = attempt('try', 'one', { state: 'installing' })
  state.accounts = [account('one', { signedIn: false, signIn: attempt('try', 'one', { url: 'https://example.com', userCode: 'AB' }) })]
  manager.received('agent.signin.link', state.accounts[0].signIn)
  await manager.addAccount({ cli: 'codex' }); await tick()
  assert.equal(manager.signIn('try')?.userCode, 'AB')
  // The replaced attempt ends after the new one has begun.
  manager.received('agent.signin.started', attempt('again', 'one', { state: 'installing' }))
  manager.received('agent.signin.failed', attempt('try', 'one', { state: 'failed', reason: 'cancelled' }))
  assert.equal(manager.account('one')?.signIn?.id, 'again')
  stop()
})

test('an open attempt whose account went while the client was away has ended', async () => {
  const { manager, state } = host()
  state.accounts = [account('one', { signedIn: false, signIn: attempt('try', 'one') })]
  const stop = manager.start(); await tick()
  state.accounts = []
  manager.connection(false); manager.connection(true); await tick()
  assert.equal(manager.signIn('try')?.state, 'expired')
  stop()
})

test('only what a component shows wakes it', async () => {
  const { manager, state } = host()
  state.accounts = [account('one'), account('two')]
  state.tasks = [task('a', { step: 'Read' }), task('b')]
  const stop = manager.start(); await tick()
  const woken: string[] = []
  for (const key of ['accounts', 'account/one', 'account/two', 'tasks', 'task/a', 'task/b']) manager.subscribe(key, () => woken.push(key))
  state.tasks = [task('a', { step: 'Write' }), task('b')]
  manager.received('agent.task.steered', { task: 'a' }); await tick()
  assert.deepEqual(woken, ['task/a'])
  woken.length = 0
  state.accounts = [account('one', { quota: { known: true, blocked: true } }), account('two')]
  manager.received('agent.quota.changed', {}); await tick()
  assert.deepEqual(woken, ['account/one'])
  stop()
})

test('a new order shows at once and is saved; a refused one is taken back', async () => {
  const { manager, state } = host()
  state.accounts = [account('one'), account('two')]
  const stop = manager.start(); await tick()
  const moved = manager.move('two', -1)
  assert.deepEqual(names(manager), ['two', 'one'])
  state.accounts.reverse(); await moved
  assert.deepEqual(state.sent, [['PUT', '/v1/agents/order', { accounts: ['two', 'one'] }]])
  assert.deepEqual(names(manager), ['two', 'one'])
  state.fail = new Error('no')
  const refused = assert.rejects(manager.move('two', 1))
  await refused; state.fail = undefined
  await manager.refresh()
  assert.deepEqual(names(manager), ['two', 'one'])
  stop()
})

test('an open log is read again when its task changes, and not after it was closed', async () => {
  const { manager, state } = host()
  state.tasks = [task('a')]; state.detail = { messages: ['First.'] }
  const stop = manager.start(); await tick()
  const close = manager.openTask('a'); await tick()
  assert.deepEqual(manager.detail('a')?.messages, ['First.'])
  state.detail = { messages: ['First.', 'Second.'], result: { id: 'r', content: [{ type: 'text', text: 'Done.' }] } }
  manager.received('agent.task.completed', { task: 'a' }); await tick()
  assert.equal(manager.detail('a')?.messages?.length, 2)
  close()
  const reads = state.reads.length
  manager.received('agent.peer.delivered', { task: 'a' }); await tick()
  assert.equal(state.reads.slice(reads).filter(path => path.endsWith('/a')).length, 0)
  stop()
})

test('removing an account in use names its tasks and needs a second yes', async () => {
  const { manager, state } = host()
  state.accounts = [account('one')]
  const stop = manager.start(); await tick()
  state.answers = {}
  await manager.removeAccount('one', true)
  assert.deepEqual(state.sent, [['DELETE', '/v1/agents/accounts/one?stopActivity=true', undefined]])
  assert.deepEqual(names(manager), [])
  stop()
})

test('cards stand after the reply whose tool made them; unfinished ones without a reply stand last', () => {
  const at = (minute: number) => Date.parse('2026-12-26T10:00:00Z') + minute * 60_000, made = (minute: number) => new Date(at(minute)).toISOString()
  const reply = (id: string, turn: number, callId: string): Message => ({ ...textMessage(id, 'ok', 'assistant'), turn, blocks: [{ id: id + '/t', type: 'tool', name: 'subagent', callId }] })
  const messages = [reply('first', 1, 'c1'), textMessage('user', 'more'), reply('second', 2, 'c2'), reply('lost', 3, 'c3')]
  const results = { c1: { startedAt: at(0), endedAt: at(1) }, c2: { startedAt: at(5) }, c3: { startedAt: at(2) } }
  const { after, last } = placeCards([{ id: 'a', createdAt: made(0.5) }, { id: 'b', createdAt: made(0.6) }, { id: 'c', createdAt: made(6) }, { id: 'd', createdAt: made(3) }], messages, results, 2)
  assert.deepEqual([...after], [['first', ['a', 'b']], ['second', ['c']]])
  assert.deepEqual(last, ['d'])
  // A sign-in belongs to one kind of tool only.
  assert.deepEqual(placeCards([{ id: 'a', createdAt: made(0.5) }], messages, results, 2, 'agent_account').last, ['a'])
})

test('signing an existing account in again has a place in the chat, which another try keeps', () => {
  const { manager } = host(), at = Date.parse('2026-12-26T12:00:00Z')
  const messages: Message[] = [{ ...textMessage('reply', 'ok', 'assistant'), turn: 1, blocks: [{ id: 't', type: 'tool', name: 'agent_account', callId: 'c' }] }]
  const places = () => [...placeCards(manager.overview.accounts.map(row => ({ id: row.id, createdAt: row.signInAt })), messages, { c: { startedAt: at, endedAt: at + 1000 } }, null, 'agent_account').after]
  const asked = '2026-12-26T12:00:00.5Z' // The account is two hours older.
  manager.takeSnapshot(snapshot('a', 1, [account('one', { signIn: attempt('try', 'one', { askedAt: asked }) }), account('two')]))
  assert.deepEqual(places(), [['reply', ['one']]])
  manager.takeSnapshot(snapshot('a', 2, [account('one', { signIn: attempt('again', 'one', { askedAt: asked }) })]))
  assert.deepEqual(places(), [['reply', ['one']]])
})

test('the log says who wrote what, without the wrapping for the agent and without the result again', () => {
  // As the Host records them: input.go, session.go, events.go, forget.go and recovery.go of the engine.
  const sent = (text: string, ref = 'task:7f1c at 2026-12-26T10:00:00Z') => `User: New external conversation messages:\n\n[${ref}] Author: {"kind":"user","label":"Kami"}\n${text}\n`
  const messages = [
    sent('Compare fares.\n\nUser: is a word here.'), 'Assistant: I am starting.', 'Tool: Bash ls -la\nsecond line', 'Tool: Read ',
    'User: Updated instructions from Kami:\nYou lead a task.\n\nMore notes.\n\n' + sent('Also Geneva.').slice('User: '.length),
    'Agent Data analyst: New external conversation messages:\n\n[agent:h] Author: {"id":"h","kind":"agent","label":"Data analyst"}\n<peer-message from_agent_id="h">Sorted.</peer-message>\n',
    'Question to Kami, id q-1: Which day?\nFriday or Saturday.',
    sent('{"id":"q-1","answers":{"q-1":["Friday"]}}', 'question:q-1'),
    'User: The account Work reached its quota. Kami moved this task to Home.\nContinue the same task in this folder. Earlier file changes are already in the folder; check them before repeating work.\n\nUser: New external',
    'Assistant: Leave on **Friday**.',
  ]
  const log = [
    { by: 'kami', text: 'Compare fares.\n\nUser: is a word here.' }, { by: 'agent', text: 'I am starting.' }, { by: 'tool', text: 'Bash ls -la\nsecond line' }, { by: 'tool', text: 'Read' },
    { by: 'kami', text: 'Also Geneva.' }, { by: 'agent', text: 'Which day?\nFriday or Saturday.' }, { by: 'kami', text: 'Friday' },
    { by: 'kami', text: 'The account Work reached its quota. Kami moved this task to Home.' },
  ]
  assert.deepEqual(taskLog(messages, 'Leave on **Friday**.'), log)
  assert.deepEqual(taskLog(messages, 'Leave on **Friday**.\nA command was stopped.'), log) // The Host adds a note to the result.
  assert.deepEqual(taskLog(messages).at(-1), { by: 'agent', text: 'Leave on **Friday**.' })
  // The Host cuts long messages.
  assert.deepEqual(taskLog(['Assistant: Done', 'Assistant: Long tex…'], 'Long text here'), [{ by: 'agent', text: 'Done' }])
  assert.deepEqual(taskLog(['User: Updated instructions from Kami:\nNotes that go on…']), [])
})

test('the job decides the shape, tip and movement; a team has different colours and none has that of Kami', () => {
  const looks = teamLooks([{ id: '1', job: 'Researcher' }, { id: '2', job: 'Editor' }, { id: '3', job: 'Bird watcher' }], 'tangerine')
  const { body, bit, verb } = CAST.researcher
  assert.deepEqual({ body: looks[0].body, bit: looks[0].bit, verb: looks[0].verb }, { body, bit, verb })
  for (let i = 0; i < 40; i++) {
    const [again, other] = teamLooks([{ id: 'x' + i, job: 'Bird watcher' }, { id: 'y' + i, job: 'Bird watcher' }], CHIEF.colour)
    assert.deepEqual([again.body, again.bit, again.verb], [looks[2].body, looks[2].bit, looks[2].verb])
    assert.notEqual(again.colour, other.colour)
    assert.notEqual(again.colour, CHIEF.colour); assert.notEqual(other.colour, CHIEF.colour)
  }
  // A helper that joins later changes no colour that is already on the screen.
  const members = Array.from({ length: 14 }, (_, i) => ({ id: 'm' + i, job: 'Editor' }))
  assert.deepEqual(teamLooks(members.slice(0, 3), 'iris'), teamLooks(members, 'iris').slice(0, 3))
})

test('states and limits are said in plain words', () => {
  const t = (text: string, values?: Record<string, string | number>) => text.replace(/\{(\w+)\}/g, (_, key: string) => String(values?.[key]))
  const now = new Date(2026, 11, 26, 10, 0)
  assert.match(resetTime(new Date(2026, 11, 26, 14, 0).toISOString(), 'en', now), /^2:00\sPM$/)
  assert.match(resetTime(new Date(2026, 11, 28, 14, 0).toISOString(), 'en', now), /Mon.*2:00\sPM/)
  assert.equal(windowName('5h', t), '5 hours'); assert.equal(windowName('weekly', t), 'Weekly'); assert.equal(windowName('weekly opus', t), 'Weekly opus')
  assert.equal(accountState(account('a'), t, 'en', now), 'Ready')
  assert.equal(accountState(account('a', { signedIn: false }), t, 'en', now), 'Sign-in needed')
  assert.equal(accountState(account('a', { account: { ...account('a').account, enabled: false } }), t, 'en', now), 'Turned off')
  assert.equal(accountState(account('a', { signedIn: false, signIn: attempt('x', 'a') }), t, 'en', now), 'Signing in…')
  assert.match(accountState(account('a', { quota: { known: true, blocked: true, windows: [{ name: '5h', usedPercent: 100, resetsAt: new Date(2026, 11, 26, 14, 0).toISOString() }] } }), t, 'en', now), /^Used up until 2:00\sPM$/)
  assert.equal(taskState(task('a', { state: 'waiting', questions: [{ id: 'q', kind: 'question', title: 'Which one?' }] }), t), 'Waiting for an answer')
  assert.equal(taskState(task('a', { state: 'waiting', helpers: [task('h')] }), t), 'Waiting for helpers')
  assert.equal(elapsed(0), '0:00'); assert.equal(elapsed(65_000), '1:05'); assert.equal(elapsed(3_725_000), '1:02:05'); assert.equal(elapsed(-5), '0:00')
})

test('the bell lists approvals, questions and sign-ins, and follows the Host', async () => {
  const cache = new TranscriptCache()
  let page: Awaited<ReturnType<ConstructorParameters<typeof WaitingList>[0]>> = { approvals: [{ id: 'r', hash: 'h', chat: 'a', kind: 'mail', state: 'waiting', title: 'Send it' }], questions: [], signIns: [{ kind: 'agent', id: 'acc', name: 'Work' }] }
  const list = new WaitingList(async () => page)
  const stop = list.follow(cache); await tick()
  assert.deepEqual(list.get().items.map(item => [item.kind, item.chat, item.title]), [['approval', 'a', 'Send it'], ['sign-in', undefined, 'Work']])
  assert.equal(list.asks('a'), 'approval')
  page = { approvals: [], questions: [{ sessionId: 'b', callId: 'call', turn: 1, step: 1, questions: [{ id: 'q', question: 'Which day?' }] }], signIns: [] }
  // The Host tells of a question only in its own chat.
  cache.receive({ sessionId: 'b', type: 'questions.state', data: { questions: [{ callId: 'call', turn: 1, step: 1, questions: [] }] } }); await tick()
  assert.deepEqual(list.get().items.map(item => [item.kind, item.chat, item.request, item.title]), [['question', 'b', 'call', 'Which day?']])
  assert.equal(list.asks('a'), undefined); assert.equal(list.asks('b'), 'question')
  // A command that asks for permission comes as a question of the Host with its approval.
  page = { approvals: [], questions: [{ sessionId: 'b', callId: 'permit', turn: 1, step: 1, questions: [{ id: 'approval', question: 'Allow this operation?', options: [{ label: 'Allow once' }, { label: 'Deny' }] }], approval: { tool: 'shellexecute', reason: 'The command writes outside the workspace.', detail: 'touch /tmp/x', toolCallId: 'x' } }], signIns: [] }
  await list.refresh()
  assert.deepEqual(list.get().items.map(item => [item.kind, item.chat, item.request, item.title]), [['approval', 'b', 'permit', 'The command writes outside the workspace.']])
  assert.equal(list.asks('b'), 'approval')
  stop()
})

test('the bell follows requests of the same kind in one chat', async () => {
  for (const approval of [undefined, { tool: 'shellexecute', reason: '', detail: 'touch /tmp/x', toolCallId: 'x' }]) {
    const cache = new TranscriptCache()
    let questions: WaitingQuestion[] = []
    const list = new WaitingList(async () => ({ approvals: [], questions, signIns: [] }))
    const stop = list.follow(cache)
    const asks = async (...calls: string[]) => {
      const pending = calls.map(callId => ({ callId, turn: 1, step: 1, questions: [{ id: 'q', question: callId }], ...(approval && { approval }) }))
      questions = pending.map(question => ({ sessionId: 'b', ...question }))
      cache.receive({ sessionId: 'b', type: 'questions.state', data: { questions: pending } }); await tick()
      assert.deepEqual(list.get().items.map(item => item.request), calls)
    }
    await asks('first')
    await asks('first', 'second') // Another is added,
    await asks('second') // one of the two is answered,
    await asks('third') // and the last is replaced.
    await asks()
    stop()
  }
})

test('the bell reads its list again only when other questions wait, and after a reconnect', () => {
  const cache = new TranscriptCache()
  let reads = 0
  cache.subscribe('@waiting', () => { reads++ })
  // The Host repeats the questions of a chat after each save, with a new throughSeq.
  let throughSeq = 0
  const saved = (chat: string, ...calls: string[]) => {
    const before = reads
    cache.receive({ sessionId: chat, type: 'questions.state', data: { throughSeq: ++throughSeq, questions: calls.map(callId => ({ callId, turn: 1, step: 1, questions: [] })) } })
    return reads - before
  }
  assert.equal(saved('a'), 0)
  assert.equal(saved('a', 'one'), 1)
  for (let i = 0; i < 12; i++) assert.equal(saved('a', 'one'), 0)
  assert.equal(saved('b'), 0) // Each chat has its own.
  assert.equal(saved('a', 'two'), 1) // Another in its place,
  assert.equal(saved('a', 'two', 'three'), 1)
  assert.equal(saved('a', 'three'), 1)
  assert.equal(saved('a'), 1)
  assert.equal(saved('a'), 0)
  // Approvals and sign-ins may have changed while the stream was away, and no event repeats them.
  cache.connection(false); reads = 0
  cache.connection(true); assert.equal(reads, 0)
  cache.connection(false); assert.equal(reads, 1)
  cache.connection(false); assert.equal(reads, 1)
})

test('every job with a designed bot is named in all languages', () => {
  for (const job of [...Object.values(CAST).map(member => member.job), 'App builder']) for (const { id } of locale.languages) {
    if (id !== 'en') assert.ok(dictionaries[id][job], id + ': ' + job)
  }
})

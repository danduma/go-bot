import assert from 'node:assert/strict'
import { test } from 'node:test'
import { HostConnection } from '../src/chat/hostConnection.ts'
import { TranscriptCache, cacheTranscript } from '../src/chat/transcriptCache.ts'
import { messageText, attemptMessage } from '../src/chat/transcript.ts'

const page = (throughSeq = 3) => ({ events: [], before: null, throughSeq, queue: [], questions: [] })
const question = { callId: 'ask', turn: 1, step: 1, questions: [{ id: 'choice', question: 'Choose?' }] }

test('Host extension events invalidate management state without touching chat or session lists', () => {
  const cache = new TranscriptCache()
  cache.keep('a', cacheTranscript(page()))
  let extensions = 0, sessions = 0, chats = 0
  cache.subscribe('@extensions', () => extensions++)
  cache.subscribe('@sessions', () => sessions++)
  cache.subscribe('a', () => chats++)
  cache.receive({ type: 'extensions.changed', data: {} })
  assert.equal(extensions, 1)
  assert.equal(sessions, 0)
  assert.equal(chats, 0)
  assert.equal(cache.get('a')?.transcript.messages.length, 0)
})

test('multiplexes sessions without loading unopened histories or sharing their questions', () => {
  const cache = new TranscriptCache()
  cache.keep('a', cacheTranscript(page()))
  cache.receive({ sessionId: 'b', type: 'questions.state', data: { questions: [question] } })
  assert.equal(cache.summary('b')?.pending, 'question')
  assert.equal(cache.get('b'), undefined)
  assert.deepEqual(cache.get('a')?.transcript.questions, [])
  cache.receive({ sessionId: 'b', type: 'questions.state', data: { questions: [] } })
  assert.equal(cache.summary('b')?.pending, null)
  assert.deepEqual(cache.cursors(), { a: 3 })
})

test('merges messages received while history loads exactly once and rejects older control snapshots', () => {
  const cache = new TranscriptCache()
  cache.beginLoad('a')
  cache.receive({ sessionId: 'a', type: 'session.state', data: { throughSeq: 1, activeTurn: 1 } })
  const event = { seq: 4, type: 'user/message', data: { id: 'new', blocks: [{ id: 'text', type: 'text', text: 'new message' }] } }
  cache.receive({ sessionId: 'a', type: 'session', data: event })
  cache.receive({ sessionId: 'a', type: 'questions.state', data: { throughSeq: 4, questions: [question] } })
  cache.finishLoad('a', page())
  assert.deepEqual(cache.get('a')?.transcript.messages.map(messageText), ['new message'])
  assert.equal(cache.get('a')?.transcript.activeTurn, null)
  assert.equal(cache.get('a')?.transcript.questions.length, 1)
  cache.receive({ sessionId: 'a', type: 'session', data: event })
  assert.equal(cache.get('a')?.transcript.messages.length, 1)
})

test('merges a live snapshot and increasing stream revisions without losing its prefix', () => {
  const cache = new TranscriptCache()
  cache.beginLoad('a')
  cache.receive({ sessionId: 'a', type: 'assistant-stream', data: { frame: {
    type: 'start', attemptId: 'one', revision: 1, turn: 1, step: 1, startedAfterSeq: 3,
  } } })
  for (const [index, text] of ['Hello', ' world'].entries()) cache.receive({ sessionId: 'a', type: 'assistant-stream', data: { frame: {
    type: 'chunk', attemptId: 'one', revision: index + 2, index, chunk: { type: 'text-delta', text },
  } } })
  const entry = cache.finishLoad('a', { ...page(), baseline: { revision: 2, activeAttempt: {
    attemptId: 'one', turn: 1, step: 1, startedAfterSeq: 3, nextIndex: 1,
    stream: [{ type: 'text-chunks', texts: ['Hello'] }],
  } } })
  assert.ok(entry.transcript.draft)
  assert.equal(messageText(attemptMessage(entry.transcript.draft)), 'Hello world')
})

test('one connection survives session changes and reconnects using all cached cursors', async () => {
  const cache = new TranscriptCache()
  let calls = 0
  let terminate: (() => void) | undefined
  const controller = new HostConnection(cache, async (cursors, signal, opened) => {
    calls++
    if (calls === 2) assert.deepEqual(cursors, { a: 3, b: 9 })
    opened()
    await new Promise<void>(resolve => { terminate = resolve; signal.addEventListener('abort', () => resolve(), { once: true }) })
  })
  controller.start()
  cache.keep('a', cacheTranscript(page()))
  cache.keep('b', cacheTranscript(page(9)))
  assert.equal(calls, 1)
  assert.equal(cache.connecting, false)
  terminate?.()
  await new Promise(resolve => setTimeout(resolve, 550))
  assert.equal(calls, 2)
  controller.stop()
})

test('title events refresh lists for unopened chats without creating chat messages', () => {
  const cache = new TranscriptCache()
  cache.keep('a', cacheTranscript(page()))
  let changes = 0
  cache.subscribe('@sessions', () => changes++)
  const data = { seq: 4, type: 'session/title', data: { title: 'Updated title', messageSeqs: [1], source: { kind: 'provider' } } }
  cache.receive({ sessionId: 'b', type: 'session', data })
  assert.equal(changes, 1)
  assert.equal(cache.get('b'), undefined)
  cache.receive({ sessionId: 'a', type: 'session', data })
  assert.equal(changes, 2)
  assert.equal(cache.get('a')?.transcript.messages.length, 0)
})


test('execution feedback is emitted only for new live events, never history or reconnect replay', () => {
  const cache = new TranscriptCache()
  const notices: string[] = []
  const unsubscribe = cache.subscribeNotices('a', message => notices.push(message))
  const end = (seq: number, code = 'AI_UNKNOWN') => ({seq,type:'turn/end',data:{turn:1,reason:{kind:'error',error:{code}}}})
  cache.finishLoad('a', {...page(),events:[end(2)]})
  assert.deepEqual(notices, [])
  assert.deepEqual(cache.get('a')?.transcript.messages, [])
  cache.connection(true)
  cache.receive({sessionId:'a',type:'session',data:end(4)})
  assert.deepEqual(notices, [], 'reconnect catch-up is silent')
  cache.receive({sessionId:'a',type:'session.cursor',data:{cursor:4}})
  cache.receive({sessionId:'a',type:'session',data:end(4)})
  assert.deepEqual(notices, [], 'overlap is silent')
  cache.receive({sessionId:'a',type:'session',data:end(5)})
  cache.receive({sessionId:'a',type:'session',data:end(5)})
  assert.deepEqual(notices, ['The agent could not finish its reply.'])
  cache.receive({sessionId:'a',type:'session',data:end(6,'AI_BILLING_OR_QUOTA_EXHAUSTED')})
  assert.deepEqual(notices, ['The agent could not finish its reply.','Insufficient model service balance.'])
  assert.deepEqual(cache.get('a')?.transcript.messages, [], 'feedback never enters the cached conversation')
  unsubscribe()
  cache.receive({sessionId:'a',type:'session',data:end(7)})
  assert.equal(notices.length,2)
})

test('a silent stream reconnects and heartbeats keep it open', async context => {
  context.mock.timers.enable({ apis: ['setTimeout', 'Date'] })
  const cache = new TranscriptCache()
  let calls = 0, traffic = () => {}
  const connection = new HostConnection(cache, (_cursors, signal, opened, _event, heard) => {
    calls++; traffic = heard; opened()
    return new Promise((_resolve, reject) => signal.addEventListener('abort', () => reject(new Error('aborted'))))
  })
  connection.start()
  context.mock.timers.tick(30_000); traffic()
  context.mock.timers.tick(30_000)
  assert.equal(calls, 1)
  context.mock.timers.tick(15_000)
  assert.equal(calls, 2)
  context.mock.timers.tick(10_000); connection.check()
  assert.equal(calls, 2, 'a stream heard recently stays')
  context.mock.timers.tick(15_000); connection.check()
  assert.equal(calls, 3)
  connection.stop()
  context.mock.timers.tick(120_000)
  assert.equal(calls, 3)
})

test('only new replies and questions ask for attention', () => {
  const cache = new TranscriptCache(), asked: string[] = []
  cache.onAttention = (id, kind) => asked.push(id + ':' + kind)
  const end = (seq: number) => cache.receive({ sessionId: 'a', type: 'session', data: { seq, type: 'turn/end', data: { turn: seq } } })
  const cursor = (value: number) => cache.receive({ sessionId: 'a', type: 'session.cursor', data: { cursor: value } })
  end(3); end(6); cursor(6)
  assert.deepEqual(asked, [], 'the opening history is old')
  end(9)
  assert.deepEqual(asked, ['a:completed'])
  cache.connection(true)
  end(6); end(9); end(12); cursor(12)
  assert.deepEqual(asked, ['a:completed', 'a:completed'], 'only the reply missed while disconnected is new')
  const approval = { callId: 'x', turn: 1, step: 1, questions: [], approval: {} }
  cache.receive({ sessionId: 'a', type: 'questions.state', data: { questions: [approval] } })
  cache.receive({ sessionId: 'a', type: 'questions.state', data: { questions: [approval] } })
  assert.equal(asked.at(-1), 'a:approval'); assert.equal(asked.length, 3)
})

test('app changes on the Host stream reach the app cache, with every connect and loss', async () => {
  const seen: unknown[] = []
  let receive!: (kind: string, data: unknown) => void
  const connection = new HostConnection(new TranscriptCache(), (_cursors, signal, opened, event) => {
    receive = event; opened()
    return new Promise((_resolve, reject) => signal.addEventListener('abort', () => reject(new Error('aborted'))))
  }, undefined, { connection: live => seen.push(live), changed: data => seen.push(data) })
  connection.start()
  const change = { app: 'one', build: 'b', position: 3 }
  receive('host', { type: 'apps.changed', data: change })
  connection.stop()
  receive('host', { type: 'apps.changed', data: change })
  assert.deepEqual(seen, [false, true, change, false])
})


test('waiting events reach both record sync and the approval list', async () => {
  const cache = new TranscriptCache()
  let receive!: (kind: string, data: unknown) => void
  let synced = 0, waiting = 0
  cache.subscribe('@waiting', () => waiting++)
  const connection = new HostConnection(cache, (_cursors, signal, opened, event) => {
    receive = event; opened()
    return new Promise(resolve => signal.addEventListener('abort', () => resolve()))
  }, undefined, { connection() {}, changed() {}, approvalsChanged() { synced++ } })
  connection.start()
  try {
    const before = waiting
    receive('host', { type: 'waiting.changed', data: {} })
    assert.equal(synced, 1)
    assert.equal(waiting, before + 1)
  } finally { connection.stop() }
})

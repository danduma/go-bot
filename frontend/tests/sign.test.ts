import assert from 'node:assert/strict'
import { after, before, test } from 'node:test'
import { createServer, type ViteDevServer } from 'vite'
import { HostConnection } from '../src/chat/hostConnection.ts'
import { awaited, currentSign } from '../src/chat/sign.ts'
import { emptyTranscript, textMessage } from '../src/chat/transcript.ts'
import { TranscriptCache, type HostEvent } from '../src/chat/transcriptCache.ts'

/** A chat that hears what the Host sends. */
function chat() {
  const cache = new TranscriptCache()
  let seq = 0
  cache.finishLoad('a', { events: [], before: null, throughSeq: null, queue: [], questions: [] })
  const hear = (type: string, data: unknown) => { cache.receive({ sessionId: 'a', type, data }); return it }
  const event = (type: string, data: unknown) => hear('session', { seq: seq++, type, data })
  const it = {
    cache, hear, event,
    get state() { return cache.get('a')!.transcript },
    sign: (messageId: string, emoji: string) => hear('chat.sign', { messageId, emoji }),
    toolSign: (callId: string, emoji: string) => hear('chat.sign', { callId, emoji }),
    start: (turn: number) => event('turn/start', { turn }),
    message: (id: string, source = 'user') => event('user/message', { ...textMessage(id, 'x'), source }),
    ask: (turn: number, id: string) => it.start(turn).message(id),
    text: (turn: number, text: string, step = 1) => event('assistant/message', { turn, step, message: textMessage(`t${turn}/${step}`, text) }),
    stream(turn: number, text: string, step = 1) {
      const frame = { attemptId: `d${turn}/${step}`, revision: 1, turn, step, startedAfterSeq: seq - 1 }
      hear('assistant-stream', { frame: { ...frame, type: 'start' } })
      return hear('assistant-stream', { frame: { ...frame, type: 'chunk', index: 0, chunk: { type: 'text-delta', text } } })
    },
    tools(turn: number, step: number, ...calls: string[]) {
      event('assistant/message', { turn, step, message: { id: `c${turn}/${step}`, blocks: calls.map(callId => ({ id: callId, type: 'tool', name: 'connected_read', callId })) } })
      for (const callId of calls) event('tool/call', { callId })
      return it
    },
    result: (callId: string) => event('tool/result', { callId, status: 'succeeded' }),
    end: (turn: number, kind = 'completed') => event('turn/end', { turn, reason: { kind } }),
  }
  return it
}
const shown = (it: ReturnType<typeof chat>, pending?: string) => currentSign(it.state, pending)?.emoji

test('the emoji takes the place of the dots, whether it comes before or after the message itself', () => {
  const late = chat().ask(1, 'm1')
  assert.equal(shown(late), undefined)
  assert.deepEqual(currentSign(late.sign('m1', '🚆').state), { emoji: '🚆', tool: false })
  const early = chat().sign('m1', '🚆')
  assert.equal(shown(early), undefined)
  assert.equal(shown(early, 'm1'), '🚆') // Sent from here, and not in the chat yet.
  assert.equal(shown(early.start(1), 'm1'), '🚆')
  assert.equal(shown(early.message('m1')), '🚆')
})

test('text that arrives first wins', () => {
  for (const write of [(it: ReturnType<typeof chat>) => it.stream(1, 'Hi'), (it: ReturnType<typeof chat>) => it.text(1, 'Hi')]) {
    assert.equal(shown(write(chat().ask(1, 'm1')).sign('m1', '🚆')), undefined)
    assert.equal(shown(write(chat().ask(1, 'm1').sign('m1', '🚆'))), undefined)
  }
  // Nothing to read yet.
  assert.equal(shown(chat().ask(1, 'm1').sign('m1', '🚆').stream(1, ' \n')), '🚆')
})

test('a late sign for an earlier message is ignored', () => {
  const it = chat().ask(1, 'm1').text(1, 'Hi').end(1)
  assert.equal(shown(it.sign('m1', '🚆')), undefined)
  assert.equal(shown(it, 'm2'), undefined)
  assert.equal(shown(it.ask(2, 'm2')), undefined)
  assert.equal(shown(it.sign('m2', '🍝').sign('m1', '🚆')), '🍝')
  // The next message can be waiting here before the Host has put it in the chat.
  const next = chat().ask(1, 'm1').end(1, 'aborted').sign('m2', '🍝').sign('m1', '🚆')
  assert.equal(shown(next, 'm2'), '🍝')
  assert.equal(shown(next.ask(2, 'm2')), '🍝')
})

test('work that nobody just asked for does not take the emoji of an older message', () => {
  const it = chat().ask(1, 'm1').sign('m1', '🚆').end(1, 'error').start(2).message('n1', 'schedule')
  assert.equal(shown(it), undefined)
})

test('a message that joins a running answer gets its own emoji', () => {
  const it = chat().ask(1, 'm1').sign('m1', '🚆').text(1, 'Looking.').message('m2')
  assert.equal(shown(it), undefined)
  assert.equal(shown(it.sign('m2', '🍝')), '🍝')
  assert.equal(shown(it.text(1, 'Pasta.', 2)), undefined)
})

test('the emoji of a tool shows only while that tool runs', () => {
  const it = chat().ask(1, 'm1').sign('m1', '🚆').tools(1, 1, 'c1')
  assert.equal(shown(it), '🚆') // Not every tool has one.
  assert.deepEqual(currentSign(it.toolSign('c1', '📅').state), { emoji: '📅', tool: true })
  assert.equal(shown(it.result('c1')), '🚆')
  it.text(1, 'I found three.', 2).toolSign('c2', '🔎').tools(1, 3, 'c2', 'c3')
  assert.equal(shown(it), '🔎')
  assert.equal(shown(it.toolSign('c3', '✉️')), '✉️')
  assert.equal(shown(it.result('c3')), '🔎')
  assert.equal(shown(it.result('c2')), undefined)
  assert.equal(shown(it.toolSign('c2', '🔎')), undefined)
  assert.equal(shown(chat().ask(1, 'm1').tools(1, 1, 'c1').toolSign('c1', '📅').end(1, 'aborted')), undefined)
})

test('a sign changes nothing but the bubble, and old ones are let go', () => {
  const it = chat().ask(1, 'm1')
  let attention = 0
  it.cache.onAttention = () => { attention++ }
  const { signs: none, ...before } = it.state, cursor = it.cache.get('a')!.cursor
  const { signs, ...rest } = it.sign('m1', '🚆').state
  assert.equal(none, undefined)
  assert.equal(signs?.length, 1)
  assert.deepEqual(rest, before)
  assert.equal(it.cache.get('a')!.cursor, cursor)
  assert.equal(attention, 0)
  for (let i = 0; i < 100; i++) it.toolSign('c' + i, '🔎')
  assert.ok(it.state.signs!.length <= 20)
  it.cache.receive({ sessionId: 'unopened', type: 'chat.sign', data: { messageId: 'm1', emoji: '🚆' } })
  assert.equal(it.cache.get('unopened'), undefined)
})

test('a sign that comes while the chat is loading is kept', () => {
  const cache = new TranscriptCache()
  cache.beginLoad('a')
  cache.receive({ sessionId: 'a', type: 'chat.sign', data: { messageId: 'm1', emoji: '🚆' } })
  const { transcript } = cache.finishLoad('a', { before: null, throughSeq: 1, queue: [], questions: [], events: [
    { seq: 0, type: 'turn/start', data: { turn: 1 } }, { seq: 1, type: 'user/message', data: { ...textMessage('m1', 'x'), source: 'user' } },
  ] })
  assert.equal(currentSign({ ...transcript, activeTurn: 1 })?.emoji, '🚆')
})

test('a reconnect leaves no emoji of an answer that ended meanwhile, and keeps the one still waited for', async () => {
  const it = chat().ask(1, 'm1').sign('m1', '🚆')
  let hear!: (event: HostEvent) => void, drop!: () => void, opened!: () => void
  const connection = new HostConnection(it.cache, (_cursors, _signal, onOpen, onEvent) => new Promise((_, reject) => {
    hear = event => onEvent('host', event)
    drop = () => reject(new Error('lost'))
    onOpen()
    opened?.()
  }))
  const reconnect = async () => { const again = new Promise<void>(resolve => { opened = resolve }); drop(); await again }
  connection.start()
  try {
    await reconnect()
    hear({ sessionId: 'a', type: 'assistant-stream-baseline', data: { baseline: { revision: 1 } } })
    hear({ sessionId: 'a', type: 'session.state', data: { activeTurn: 1, throughSeq: 1 } })
    assert.equal(shown(it), '🚆')
    await reconnect()
    hear({ sessionId: 'a', type: 'session', data: { seq: 2, type: 'turn/end', data: { turn: 1, reason: { kind: 'completed' } } } })
    hear({ sessionId: 'a', type: 'session.state', data: { activeTurn: null, throughSeq: 2 } })
    assert.equal(shown(it), undefined)
    assert.equal(shown(it.ask(2, 'm2')), undefined)
  } finally { connection.stop() }
})

test('the dots stay while the message waits in the queue of an idle Host, until its turn or its end is known', () => {
  const it = chat()
  assert.equal(awaited(it.state, ''), false)
  assert.equal(awaited(it.state, 'm1'), true)
  it.hear('queue.state', { queue: [{ ...textMessage('m1', 'x'), placement: 'queued' }] })
  assert.equal(awaited(it.state, 'm1'), true)
  assert.equal(awaited(it.start(1).state, 'm1'), false) // Now the turn itself shows them.
  assert.equal(awaited(it.message('m1').end(1).state, 'm1'), false)
})

test('nothing shows in a quiet chat', () => {
  assert.equal(currentSign(emptyTranscript()), undefined)
  assert.equal(currentSign(emptyTranscript(), ''), undefined)
})

let vite: ViteDevServer
before(async () => { vite = await createServer({ configFile: false, appType: 'custom', logLevel: 'error', server: { middlewareMode: true, ws: false }, optimizeDeps: { noDiscovery: true } }) })
after(() => vite.close())

test('a screen reader hears one sentence, whatever the bubble shows', async () => {
  const { TypingBubble } = await vite.ssrLoadModule('/src/chat/TypingBubble.tsx')
  const { createElement } = await import('react')
  const { renderToStaticMarkup } = await import('react-dom/server')
  const draw = (emoji?: string) => renderToStaticMarkup(createElement(TypingBubble, { label: 'Kami is writing', emoji }))
  /** What is left after everything hidden from screen readers. */
  const heard = (html: string) => html.replace(/<(\w+)[^>]*aria-hidden="true"[^>]*>.*?<\/\1>/g, '').replace(/<[^>]+>/g, '')
  assert.equal((draw().match(/<i>/g) ?? []).length, 3)
  assert.doesNotMatch(draw(), /🚆/)
  assert.match(draw('🚆'), /🚆/)
  assert.doesNotMatch(draw('🚆'), /<i>/)
  assert.equal(heard(draw()), 'Kami is writing')
  assert.equal(heard(draw('🚆')), 'Kami is writing')
})

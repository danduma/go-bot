import assert from 'node:assert/strict'
import { test } from 'node:test'
import { ChatTimings, Saver, summarise, TimingLog, type Part, type Screen, type Timing } from '../src/chat/timing.ts'
import { TextPlayback } from '../src/chat/textPlayback.ts'
import { applySessionEvent, applyStreamEvent, attemptMessage, emptyTranscript, textMessage, visibleQueue, type Transcript } from '../src/chat/transcript.ts'

const chat = 'chat'

/** One chat on one device: real Host events, the real playback, and frames drawn by hand. */
function device() {
  let now = 0, seq = 0
  let state: Transcript = emptyTranscript()
  const saved: Timing[] = []
  let frame: { before: () => void; after: (now: number) => void } | undefined
  const flushed: number[] = []
  const timings = new ChatTimings((before, after) => { frame = { before, after } }, timing => saved.push(timing), () => flushed.push(saved.length))
  const player = new TextPlayback()
  const view = { sign: false, emoji: false, following: true, connecting: false, typing: false, pending: [] as string[], opacity: undefined as ((part: Part) => number | undefined) | undefined }
  const event = (type: string, data: unknown) => { state = applySessionEvent(state, { seq: seq++, type, data }) }
  let revision = 0
  const it = {
    saved, flushed, timings, view,
    get state() { return state },
    at(time: number) { now = time; return it },
    tap(id: string, files = false) { timings.tap(chat, id, now, state, files); view.pending.push(id); return it },
    queue(...ids: string[]) {
      state = applyStreamEvent(state, 'queue.state', { queue: ids.map(id => ({ ...textMessage(id, 'x'), placement: 'queued' })) })
      return it
    },
    start(turn: number) { event('turn/start', { turn }); return it },
    message(id: string) { event('user/message', { ...textMessage(id, 'x'), source: 'user' }); return it },
    stream(turn: number, text: string, step = 1) {
      const attemptId = `a${turn}/${step}`
      if (state.draft?.attemptId !== attemptId) state = applyStreamEvent(state, 'assistant-stream', { frame: { type: 'start', attemptId, revision: ++revision, turn, step, startedAfterSeq: seq - 1 } })
      state = applyStreamEvent(state, 'assistant-stream', { frame: { type: 'chunk', attemptId, revision, index: state.draft!.nextIndex, chunk: { type: 'text-delta', index: 0, text } } })
      return it
    },
    answer(turn: number, text: string, step = 1) { event('assistant/message', { turn, step, message: textMessage(`m${turn}/${step}`, text) }); return it },
    tool(turn: number, step = 1) {
      event('assistant/message', { turn, step, message: { id: `m${turn}/${step}`, blocks: [{ id: 't', type: 'tool', name: 'bash', callId: 'c' }] } })
      return it
    },
    ask(turn: number) { state = applyStreamEvent(state, 'questions.state', { questions: [{ callId: 'q', turn, step: 1, questions: [] }] }); return it },
    end(turn: number, kind = 'completed') { event('turn/end', { turn, reason: { kind } }); return it },
    /** What the component does on every render. */
    commit() {
      const messages = [...state.messages, ...view.pending.filter(id => !state.messages.some(message => message.id === id)).map(id => textMessage(id, 'x'))]
      if (state.draft) messages.push(attemptMessage(state.draft))
      player.sync(messages, view.typing, 0, now)
      const screen = (): Screen => ({ transcript: state, playback: player.view(), queue: visibleQueue(state, messages), sign: view.sign, emoji: view.emoji, following: () => view.following, connecting: view.connecting, opacity: view.opacity })
      timings.look(chat, screen)
      return it
    },
    /** The next frame is on the screen at this time. */
    paint(time: number) { const drawn = frame; frame = undefined; drawn?.before(); now = time; drawn?.after(time); return it },
    /** A render that comes between drawing a frame and knowing that it is on the screen. */
    paintAround(time: number, change: () => void) { const drawn = frame; frame = undefined; drawn?.before(); change(); now = time; drawn?.after(time); return it },
    type(time: number) { now = time; player.advance(time); return it },
    get framed() { return Boolean(frame) },
  }
  return it
}
const only = (saved: Timing[]) => { assert.equal(saved.length, 1); return saved[0] }

test('a mark is the time of the frame that shows it, not of the event', () => {
  const d = device().at(1000).tap('m')
  d.view.sign = true
  d.at(1005).commit().paint(1016)
  d.at(1100).start(1).message('m').commit()
  d.at(1200).stream(1, 'Hello').commit().paint(1216)
  d.view.sign = false
  d.at(1300).answer(1, 'Hello there').end(1).commit().paint(1333)
  assert.deepEqual(only(d.saved), { kind: 'plain', end: 'finished', bubble: 16, sign: 16, text: 216, finished: 333 })
})

test('text waits for its letters, and finished waits for the last one', () => {
  const d = device()
  d.view.typing = true
  d.at(0).commit().tap('m').commit().paint(10)
  d.at(20).start(1).message('m').stream(1, 'Hello').commit().paint(30)
  assert.equal(d.timings.open, 1)
  d.type(40).commit().paint(50)
  d.at(60).answer(1, 'Hello, this is a longer answer than one frame can show.').end(1).commit().paint(70)
  assert.equal(d.saved.length, 0)
  for (let time = 80; time < 1000; time += 30) d.type(time)
  d.commit().paint(1010)
  assert.deepEqual(only(d.saved), { kind: 'plain', end: 'finished', bubble: 10, sign: 50, text: 50, finished: 1010 })
})

test('spaces and hidden reply choices are not text', () => {
  const d = device().tap('m').commit().paint(10).start(1).message('m').stream(1, '\n ').commit().paint(20)
  d.stream(1, '\n```replies\nYes').commit().paint(30)
  assert.equal(d.timings.open, 1)
  d.answer(1, '\n```replies\nYes\nNo\n```').end(1).commit().paint(40)
  assert.equal(only(d.saved).text, undefined)
})

test('an answer that only uses tools has no first text', () => {
  const d = device().tap('m').commit().paint(10)
  d.view.sign = true
  d.start(1).message('m').tool(1).commit().paint(50)
  d.view.sign = false
  d.end(1).commit().paint(90)
  assert.deepEqual(only(d.saved), { kind: 'plain', end: 'finished', bubble: 10, sign: 50, finished: 90 })
})

test('a message behind another answer takes nothing from that answer', () => {
  const d = device().start(1).message('first').stream(1, 'Old').commit()
  d.view.sign = true
  d.at(100).tap('m')
  d.view.pending = []
  d.queue('m').commit().paint(120)
  d.stream(1, ' answer').commit().paint(140)
  d.answer(1, 'Old answer').end(1).commit().paint(160)
  d.queue().start(2).commit().paint(180)
  d.message('m').commit().paint(200)
  d.stream(2, 'New').commit().paint(300)
  d.view.sign = false
  d.answer(2, 'New').end(2).commit().paint(400)
  assert.deepEqual(only(d.saved), { kind: 'queued', end: 'finished', bubble: 20, sign: 80, text: 200, finished: 300 })
})

test('text that overtakes its own message is kept', () => {
  const d = device().tap('m').commit().paint(10).start(1).stream(1, 'Hi').commit().paint(20)
  d.message('m').answer(1, 'Hi').end(1).commit().paint(30)
  assert.deepEqual(only(d.saved), { kind: 'plain', end: 'finished', bubble: 10, sign: 20, text: 20, finished: 30 })
})

test('another device got in first: its answer is not ours', () => {
  const d = device().tap('m')
  d.view.sign = true
  d.commit().paint(10)
  d.start(7).message('theirs').queue('m').stream(7, 'For them').commit().paint(20)
  d.answer(7, 'For them').end(7).start(8).message('m').queue().stream(8, 'For us').commit().paint(300)
  d.view.sign = false
  d.answer(8, 'For us').end(8).commit().paint(400)
  assert.deepEqual(only(d.saved), { kind: 'queued', end: 'finished', bubble: 10, sign: 10, text: 300, finished: 400 })
})

test('a message from another device is not measured', () => {
  const d = device().start(1).message('theirs').stream(1, 'Hi').commit()
  assert.equal(d.framed, false)
  d.answer(1, 'Hi').end(1).commit()
  assert.deepEqual(d.saved, [])
})

test('a message that joins a running answer has only its bubble', () => {
  const d = device().start(1).message('first').stream(1, 'Old').commit().at(100).tap('m')
  d.view.pending = []
  d.queue('m').commit().paint(120)
  d.tool(1).queue().message('m').commit().paint(140)
  assert.deepEqual(only(d.saved), { kind: 'queued', end: 'joined', bubble: 20 })
})

test('a stopped or failed answer never finished', () => {
  for (const kind of ['aborted', 'error', 'interrupted', 'max-tokens', 'blocked']) {
    const d = device().tap('m').commit().paint(10).start(1).message('m').stream(1, 'Hi').commit().paint(20)
    d.end(1, kind).commit().paint(30)
    assert.deepEqual(only(d.saved), { kind: 'plain', end: 'cut', bubble: 10, sign: 20, text: 20 }, kind)
  }
})

test('a turn that failed is not taken for the next one that completed', () => {
  const d = device().tap('m').commit().paint(10).start(1).message('m').commit().paint(20)
  d.end(1, 'error').start(2).message('other').answer(2, 'Hi').end(2).commit().paint(30)
  assert.equal(only(d.saved).end, 'cut')
})

test('an unsent message keeps what was seen, and its retry is not measured', () => {
  const d = device()
  d.view.sign = true
  d.tap('m').commit().paint(10)
  d.timings.failed('m')
  assert.deepEqual(only(d.saved), { kind: 'plain', end: 'unsent', bubble: 10, sign: 10 })
  // The first attempt may have reached the Host, so the answer can be ahead of this tap.
  d.at(5000).tap('m').start(1).message('m').stream(1, 'Hi').commit().paint(5001)
  assert.equal(d.timings.open, 0)
  assert.equal(d.saved.length, 1)
})

test('a lost connection ends the measurement', () => {
  const d = device().tap('m').commit().paint(10).start(1).message('m')
  d.view.connecting = true
  d.commit().paint(20)
  d.view.connecting = false
  d.stream(1, 'Late').commit().paint(9000)
  assert.deepEqual(only(d.saved), { kind: 'plain', end: 'reconnected', bubble: 10 })
})

test('leaving the chat ends the measurement, also before the frame is drawn', () => {
  const d = device().tap('m').commit().paint(10).start(1).message('m').stream(1, 'Hi').commit()
  d.timings.leave(chat)
  d.paint(9000).commit().paint(9010)
  assert.deepEqual(only(d.saved), { kind: 'plain', end: 'left', bubble: 10 })
  const other = device().tap('m').commit()
  other.timings.leave('another chat')
  assert.equal(other.timings.open, 1)
  other.timings.leave(chat) // Nothing was seen, so there is nothing to keep.
  assert.deepEqual(other.saved, [])
})

test('a deleted queued message never takes another answer', () => {
  const d = device().start(1).message('first').commit().at(100).tap('m')
  d.view.pending = []
  d.queue('m').commit().paint(120)
  d.queue().stream(1, 'Old').commit().paint(130)
  d.answer(1, 'Old').end(1).start(2).message('theirs').answer(2, 'Hi').end(2).commit().paint(140)
  d.timings.leave(chat)
  assert.deepEqual(only(d.saved), { kind: 'queued', end: 'left', bubble: 20 })
})

test('what appears below the visible part was not seen', () => {
  const d = device().tap('m').commit().paint(10).start(1).message('m')
  d.view.following = false
  d.stream(1, 'Hi').commit().paint(20)
  d.view.following = true
  d.commit().paint(5000)
  d.answer(1, 'Hi').end(1).commit().paint(5100)
  assert.deepEqual(only(d.saved), { kind: 'plain', end: 'finished', bubble: 10, finished: 5100 })
})

test('a chat that scrolls to its end before the frame is drawn was seen', () => {
  const d = device()
  d.view.following = false
  d.tap('m').commit()
  d.view.following = true
  d.paint(10)
  d.timings.leave(chat)
  assert.deepEqual(only(d.saved), { kind: 'plain', end: 'left', bubble: 10 })
})

test('a question to the owner ends the measurement: the rest waits for them', () => {
  const d = device().tap('m').commit().paint(10).start(1).message('m').tool(1).commit().paint(20)
  d.ask(1).commit().paint(30)
  assert.deepEqual(only(d.saved), { kind: 'plain', end: 'asked', bubble: 10, sign: 20 })
})

test('attachments are kept apart, since their upload counts too', () => {
  const d = device().tap('m', true).commit().paint(900).start(1).message('m').answer(1, 'Hi').end(1).commit().paint(1000)
  assert.equal(only(d.saved).kind, 'files')
})

test('nothing is computed and no frame is asked for while no message is open', () => {
  const d = device()
  let built = 0
  d.timings.look(chat, () => { built++; throw new Error('not needed') })
  assert.equal(built, 0)
  d.tap('m').commit().paint(10)
  d.commit()
  assert.equal(d.framed, false)
})

test('a saved timing names no message, chat or time of day', () => {
  const d = device().tap('m').commit().paint(10).start(1).message('m').answer(1, 'secret').end(1).commit().paint(20)
  assert.deepEqual(Object.keys(only(d.saved)).sort(), ['bubble', 'end', 'finished', 'kind', 'sign', 'text'])
})

test('the summary gives the median and the slowest of each mark', () => {
  const timings: Timing[] = [
    { kind: 'plain', end: 'finished', bubble: 10, text: 300 }, { kind: 'plain', end: 'cut', bubble: 30 },
    { kind: 'plain', end: 'finished', bubble: 20, text: 100 }, { kind: 'queued', end: 'finished', bubble: 5, text: 9000 },
  ]
  assert.deepEqual(summarise(timings), [
    { kind: 'plain', mark: 'bubble', count: 3, median: 20, slowest: 30 },
    { kind: 'plain', mark: 'text', count: 2, median: 200, slowest: 300 },
    { kind: 'queued', mark: 'bubble', count: 1, median: 5, slowest: 5 },
    { kind: 'queued', mark: 'text', count: 1, median: 9000, slowest: 9000 },
  ])
})

test('the log keeps the latest 200 on the device and survives a full disk, a broken file and a Host that is away', async () => {
  let text: string | null = '{broken'
  const sent: Timing[] = []
  const log = new TimingLog({ read: () => text, write: value => { text = value } }, async timing => { sent.push(timing); throw new Error('offline') })
  for (let bubble = 0; bubble < 205; bubble++) log.add({ kind: 'plain', end: 'left', bubble })
  await new Promise(resolve => setImmediate(resolve))
  assert.equal(sent.length, 205)
  assert.equal(log.list().length, 200)
  assert.equal(log.list()[0].bubble, 5)
  log.clear()
  assert.deepEqual(log.list(), [])
  const full = new TimingLog({ read: () => null, write: () => { throw new Error('full') } }, async () => {})
  assert.doesNotThrow(() => full.add({ kind: 'plain', end: 'left', bubble: 1 }))
})

test('a part counts from the first frame that shows more than a tenth of it', () => {
  const d = device()
  const opacity: Record<string, number> = {}
  d.view.opacity = part => part === 'sign' ? opacity.sign : 'turn' in part ? opacity.reply : opacity.bubble
  d.view.sign = true
  // The bubble and the dots are there, but the page behind the welcome fades in late.
  Object.assign(opacity, { bubble: 0, sign: 0 })
  d.tap('m').commit().paint(16)
  assert.equal(d.framed, true)
  opacity.bubble = opacity.sign = 0.1
  d.paint(33)
  opacity.bubble = 0.2
  d.paint(50)
  opacity.sign = 0.5
  d.paint(66)
  assert.equal(d.framed, false)
  // A whole answer in one render: it is not finished before it can be seen.
  d.start(1).message('m').answer(1, 'Hi').end(1)
  d.view.sign = false
  opacity.reply = 0
  d.commit().paint(100)
  assert.equal(d.saved.length, 0)
  opacity.reply = 0.4
  d.paint(116)
  assert.deepEqual(only(d.saved), { kind: 'plain', end: 'finished', bubble: 50, sign: 66, text: 116, finished: 116 })
})

test('leaving while a part still fades in stops looking', () => {
  const d = device()
  d.view.opacity = () => 0
  d.tap('m').commit().paint(16)
  d.timings.leave(chat)
  d.paint(33)
  assert.equal(d.framed, false)
  assert.deepEqual(d.saved, [])
})

test('a part that is not on the page is missing, and nobody waits for it', () => {
  const d = device()
  d.view.opacity = () => undefined
  d.tap('m').commit().paint(16)
  assert.equal(d.framed, false)
  d.timings.leave(chat)
  assert.deepEqual(d.saved, [])
})

test('an answer that turns out to be for another device while its frame is drawn is dropped', () => {
  const d = device().tap('m').commit().paint(10)
  d.start(7).message('theirs').queue('m').stream(7, 'For them').commit()
  d.paintAround(100, () => { d.answer(7, 'For them').end(7).start(8).queue().message('m').commit() })
  d.stream(8, 'For us').commit().paint(900)
  d.answer(8, 'For us').end(8).commit().paint(1000)
  assert.deepEqual(only(d.saved), { kind: 'queued', end: 'finished', bubble: 10, sign: 900, text: 900, finished: 1000 })
})

test('a running answer that the message joins while its frame is drawn is dropped', () => {
  const d = device().tap('m').commit().paint(10)
  d.start(1).message('theirs').queue('m').stream(1, 'Old').commit()
  d.paintAround(100, () => { d.tool(1).queue().message('m').commit() })
  d.paint(120)
  assert.deepEqual(only(d.saved), { kind: 'plain', end: 'joined', bubble: 10 })
})

test('text whose own message arrives while its frame is drawn is kept', () => {
  const d = device().tap('m').commit().paint(10).start(1).stream(1, 'Hi').commit()
  d.paintAround(100, () => { d.message('m').commit() })
  d.answer(1, 'Hi').end(1).commit().paint(120)
  assert.deepEqual(only(d.saved), { kind: 'plain', end: 'finished', bubble: 10, sign: 100, text: 100, finished: 120 })
})

test('dots count while an answer that is already complete is still typed out', () => {
  const d = device()
  d.view.typing = true
  d.at(0).commit().tap('m').start(1).message('m').answer(1, 'A complete answer that takes longer than one step to type out.').end(1)
  d.view.sign = true
  d.commit().paint(82)
  d.type(182).commit().paint(190)
  assert.equal(d.timings.open, 1)
  for (let time = 200; time < 1000; time += 30) d.type(time)
  d.commit().paint(1010)
  assert.deepEqual(only(d.saved), { kind: 'plain', end: 'finished', bubble: 82, sign: 82, text: 190, finished: 1010 })
})

test('a message sent while the last answer is typed out is queued', () => {
  const d = device()
  d.view.typing = true
  d.at(0).commit().start(1).message('first').answer(1, 'A long answer that takes a while to type out.').end(1).commit()
  d.view.sign = true
  d.at(20).tap('m').commit().paint(30)
  for (let time = 40; time < 1000; time += 30) d.type(time)
  d.at(1000).start(2).message('m').answer(2, 'Hi').end(2).commit()
  for (let time = 1010; time < 1500; time += 30) d.type(time)
  d.commit().paint(1520)
  assert.deepEqual(only(d.saved), { kind: 'queued', end: 'finished', bubble: 10, sign: 10, text: 1500, finished: 1500 })
})

test('while files are sent, the dots of the last answer are not a sign', () => {
  const d = device()
  d.view.typing = true
  d.at(0).commit().start(1).message('first').answer(1, 'A long answer that takes a while to type out.').end(1).commit()
  d.view.sign = true
  d.at(20).tap('m', true).commit().paint(30)
  d.timings.leave(chat)
  assert.deepEqual(only(d.saved), { kind: 'queued', end: 'left', bubble: 10 })
})

test('two answers that end in one render both finished', () => {
  const d = device().tap('m').commit().paint(10).start(1).message('m').commit().paint(20)
  d.answer(1, 'Hi').end(1).start(2).message('theirs').answer(2, 'Hi').end(2).commit().paint(30)
  assert.deepEqual(only(d.saved), { kind: 'plain', end: 'finished', bubble: 10, sign: 20 + 10, text: 30, finished: 30 })
})

test('a time before the tap is left out', () => {
  const d = device().at(100).tap('m').commit().paint(90).start(1).message('m').commit().paint(120)
  d.timings.leave(chat)
  assert.deepEqual(d.saved, [])
})

test('closing the page keeps what every chat showed so far, and saves at once', () => {
  const d = device().tap('m').commit().paint(10)
  d.timings.leave()
  assert.deepEqual(only(d.saved), { kind: 'plain', end: 'left', bubble: 10 })
  assert.deepEqual(d.flushed, [1])
})

test('timings wait a little to be saved, unless the chat or the page is left', t => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  let text = '[]'
  const sent: Timing[] = []
  const saver = new Saver(new TimingLog({ read: () => text, write: value => { text = value } }, async timing => { sent.push(timing) }))
  const timing = (bubble: number): Timing => ({ kind: 'plain', end: 'finished', bubble })
  saver.save(timing(1))
  t.mock.timers.tick(999)
  assert.equal(sent.length, 0)
  t.mock.timers.tick(1)
  assert.equal(sent.length, 1)
  saver.save(timing(2)); saver.save(timing(3)); saver.flush()
  assert.deepEqual(sent.map(item => item.bubble), [1, 2, 3])
  t.mock.timers.tick(5000)
  assert.equal(sent.length, 3)
  assert.equal(JSON.parse(text).length, 3)
})

test('times the emoji for the message apart from the dots', () => {
  const d = device()
  d.at(0).tap('a').commit()
  d.view.sign = true
  d.commit().paint(10)
  d.start(1).message('a').commit().paint(20)
  d.view.emoji = true
  d.commit().paint(600)
  d.view.sign = d.view.emoji = false
  d.answer(1, 'Hi').commit().paint(900)
  d.end(1).commit().paint(910)
  assert.deepEqual(only(d.saved), { kind: 'plain', end: 'finished', bubble: 10, sign: 10, emoji: 600, text: 900, finished: 910 })
  assert.deepEqual(summarise(d.saved).map(row => row.mark), ['bubble', 'sign', 'emoji', 'text', 'finished'])
})

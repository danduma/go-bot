import assert from 'node:assert/strict'
import { test } from 'node:test'
import { ChatTimings, type Screen, type Timing } from '../../frontend/src/chat/timing.ts'
import { emptyTranscript, textMessage, type Transcript } from '../../frontend/src/chat/transcript.ts'
import { phoneTimings, shownFrame } from '../src/timing.ts'

const settled = () => new Promise(resolve => setImmediate(resolve))

/** Frames of a phone that only come when the test draws them. */
function phone() {
  const frames: (() => void)[] = []
  let now = 0
  globalThis.requestAnimationFrame = callback => frames.push(() => callback(now))
  performance.now = () => now
  return { set now(time: number) { now = time }, draw(time: number) { now = time; for (const frame of frames.splice(0)) frame() }, frames }
}

test('a mark waits for the frame after the one that prepares it', () => {
  const screen = phone()
  const order: string[] = []
  shownFrame(() => order.push('prepared'), now => order.push('shown at ' + now))
  screen.draw(16)
  assert.deepEqual(order, ['prepared'])
  screen.draw(33)
  assert.deepEqual(order, ['prepared', 'shown at 33'])
})

test('the phone keeps a timing in its file and sends it once, long after the answer was drawn', async t => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const screen = phone()
  let file: string | null = null
  const sent: Timing[] = [], other: Timing[] = []
  const store = { read: () => file, write: (text: string) => { file = text } }
  const timings = phoneTimings(store, async timing => { sent.push(timing) })
  const base: Transcript = emptyTranscript()
  const look = (transcript: Transcript, change: Partial<Screen> = {}) => timings.look('chat', () => ({
    transcript, playback: { messages: transcript.messages, pending: false }, queue: [], sign: false, following: () => true, connecting: false, ...change }))

  timings.tap('chat', 'm', 0, base, true)
  look(base, { pending: 'm', sign: true })
  screen.draw(16); screen.draw(33)
  const answered = { ...base, completedTurns: [1], messages: [{ ...textMessage('m', 'x'), turn: 1 }, { ...textMessage('a', 'Hi', 'assistant'), turn: 1, step: 1 }] }
  look(answered)
  screen.draw(900); screen.draw(916)
  assert.deepEqual([sent, file], [[], null])
  t.mock.timers.tick(1000)
  const timing = { kind: 'files', end: 'finished', bubble: 33, sign: 33, text: 916, finished: 916 }
  assert.deepEqual(sent, [timing])
  assert.deepEqual(JSON.parse(file!), [timing])

  // The app went to the background before the frame came, and iOS draws none there.
  timings.tap('chat', 'n', 1000, answered, false)
  look(answered, { pending: 'n', sign: true })
  timings.leave('chat')
  screen.draw(60_000); screen.draw(60_016)
  t.mock.timers.tick(1000)
  assert.equal(sent.length, 1)

  // Signing in elsewhere keeps the app's timings and changes only where they go.
  assert.equal(phoneTimings(store, async timing => { other.push(timing) }), timings)
  timings.tap('chat', 'o', 70_000, base, false)
  look(base, { pending: 'o' })
  screen.draw(70_016); screen.draw(70_033)
  timings.leave('chat')
  t.mock.timers.tick(1000)
  assert.deepEqual(other, [{ kind: 'plain', end: 'left', bubble: 33 }])
  assert.equal(sent.length, 1)

  // In the background no timer runs, and the app can be ended.
  timings.tap('chat', 'p', 80_000, base, false)
  look(base, { pending: 'p' })
  screen.draw(80_016); screen.draw(80_033)
  timings.leave()
  assert.deepEqual(other.at(-1), { kind: 'plain', end: 'left', bubble: 33 })
  assert.equal(JSON.parse(file!).length, 3)
  await settled()
})

test('on the phone, what changes between preparing a frame and showing it is not mixed up', () => {
  const screen = phone()
  const saved: Timing[] = []
  const timings = new ChatTimings(shownFrame, timing => saved.push(timing))
  const base: Transcript = emptyTranscript()
  const look = (transcript: Transcript, change: Partial<Screen> = {}) => timings.look('chat', () => ({
    transcript, playback: { messages: transcript.messages, pending: false }, queue: [], sign: false, following: () => true, connecting: false, ...change }))
  const own = { ...textMessage('m', 'x'), turn: 8 }, theirs = { ...textMessage('a', 'For them', 'assistant'), turn: 7, step: 1 }

  timings.tap('chat', 'm', 0, base, false)
  look({ ...base, activeTurn: 7, messages: [theirs] })
  screen.draw(84)
  look({ ...base, activeTurn: 8, completedTurns: [7], messages: [theirs, own] })
  screen.draw(100); screen.draw(116)
  look({ ...base, completedTurns: [7, 8], messages: [theirs, own, { ...textMessage('b', 'For us', 'assistant'), turn: 8, step: 1 }] })
  screen.draw(884); screen.draw(900)
  assert.deepEqual(saved, [{ kind: 'queued', end: 'finished', bubble: 116, sign: 900, text: 900, finished: 900 }])

  // A complete answer that is still typed out: the row shows, though no turn runs.
  timings.tap('chat', 'n', 1000, base, false)
  const answered = { ...base, completedTurns: [9], messages: [{ ...textMessage('n', 'x'), turn: 9 }] }
  look(answered, { sign: true, playback: { messages: answered.messages, pending: true, pendingTurn: 9 } })
  screen.draw(1016); screen.draw(1033)
  timings.leave('chat')
  assert.deepEqual(saved[1], { kind: 'plain', end: 'left', bubble: 33, sign: 33 })

  // The last answer is still typed out.
  timings.tap('chat', 'o', 2000, answered, false)
  look(answered, { pending: 'o', sign: true, playback: { messages: answered.messages, pending: true, pendingTurn: 9 } })
  screen.draw(2016); screen.draw(2033)
  timings.leave('chat')
  assert.deepEqual(saved[2], { kind: 'queued', end: 'left', bubble: 33, sign: 33 })
})

import assert from 'node:assert/strict'
import { test } from 'node:test'
import type { Screen, Timing } from '../../frontend/src/chat/timing.ts'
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
  const answered = { ...base, completedTurn: 1, messages: [{ ...textMessage('m', 'x'), turn: 1 }, { ...textMessage('a', 'Hi', 'assistant'), turn: 1, step: 1 }] }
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
  await settled()
})

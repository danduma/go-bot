import test from 'node:test'
import assert from 'node:assert/strict'
import { messagePlaces } from '../src/chat/marks.ts'
import { mostlyShown, OpenedMessages, unpromptedReplies } from '../src/chat/opened.ts'
import { applySessionEvent, emptyTranscript, textMessage } from '../src/chat/transcript.ts'
import type { SessionEvent } from '../src/api/controller.ts'

let seq = 0
const event = (type: string, data: object) => ({ seq: ++seq, type, data }) as SessionEvent
const from = (source: string, id: string) => event('user/message', { ...textMessage(id, 'x'), source })
const reply = (turn: number, step: number, id: string) => event('assistant/message', { turn, step, message: { id, blocks: [{ id: id + '/0', type: 'text', text: 'Hello' }] } })
const found = (...events: SessionEvent[]) => {
  const { messages } = events.reduce(applySessionEvent, emptyTranscript())
  return [...unpromptedReplies(messages, messagePlaces(messages))]
}

test('only answers that the owner did not ask for are reported, each by its first step', () => {
  assert.deepEqual(found(from('user', 'u1'), reply(1, 1, 'a1'), from('schedule', 's'), reply(2, 1, 'a2'), reply(2, 2, 'a3'), from('background', 'b'), reply(3, 1, 'a4'), from('user', 'u2'), reply(4, 1, 'a5')), ['a2', 'a4'])
  // The owner joined before the answer, so it is theirs.
  assert.deepEqual(found(from('schedule', 's2'), from('user', 'u3'), reply(1, 1, 'b1')), [])
  // A turn that ended without text leaves a line that starts nothing.
  assert.deepEqual(found(from('user', 'u4'), reply(1, 1, 'c1'), event('assistant/message', { turn: 1, step: 2, message: { id: 'c2', blocks: [{ id: 'c2/0', type: 'text', text: '' }] } }),
    event('turn/end', { turn: 1, reason: { kind: 'completed' } }), reply(2, 1, 'c3')), [])
})

test('a message is seen when half of it shows, or it fills half of the view', () => {
  assert.equal(mostlyShown(550, 100, 0, 600), true)
  assert.equal(mostlyShown(560, 100, 0, 600), false)
  assert.equal(mostlyShown(-2000, 2300, 0, 600), true)
  assert.equal(mostlyShown(-2000, 2200, 0, 600), false)
  assert.equal(mostlyShown(700, 0, 0, 600), false)
})

test('each message is reported once, and again after a failure', async () => {
  const saved: string[] = []
  let refuse = true
  const opened = new OpenedMessages(async (chat, id) => { saved.push(chat + '/' + id); if (refuse) throw new Error('offline') })
  await opened.seen('s', 'a')
  assert.deepEqual(opened.left('s', ['a', 'b']), ['a', 'b'])
  refuse = false
  await Promise.all([opened.seen('s', 'a'), opened.seen('s', 'a')])
  await opened.seen('s', 'a')
  assert.deepEqual(saved, ['s/a', 's/a'])
  assert.deepEqual(opened.left('s', ['a', 'b']), ['b'])
  assert.deepEqual(opened.left('other', ['a']), ['a'])
})

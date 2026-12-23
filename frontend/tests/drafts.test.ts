import { strict as assert } from 'node:assert'
import { test } from 'node:test'
import { Drafts, MessageIds } from '../src/chat/drafts.ts'

test('sending in one chat leaves the draft of another chat', () => {
  const drafts = new Drafts<{ text: string }>()
  drafts.keep('a', { text: 'sent' })
  drafts.keep('b', { text: 'still writing' })
  drafts.sent('a', 'sent')
  assert.equal(drafts.get('a'), undefined)
  assert.deepEqual(drafts.get('b'), { text: 'still writing' })
})

test('text written while a message was being sent stays', () => {
  const drafts = new Drafts<{ text: string }>()
  drafts.keep('a', { text: 'the next message' })
  drafts.sent('a', 'the first message')
  assert.deepEqual(drafts.get('a'), { text: 'the next message' })
  drafts.keep('a', undefined)
  assert.equal(drafts.get('a'), undefined)
})

test('a chat sends one message at a time, also when it is reopened meanwhile', () => {
  const drafts = new Drafts<{ text: string }>(), seen: unknown[] = []
  drafts.keep('a', { text: 'once' })
  assert.equal(drafts.startSending('a'), true)
  // The reopened page subscribes while the message is on its way.
  const stop = drafts.subscribe((chat, sent) => seen.push([chat, sent, drafts.isSending('a')]))
  assert.equal(drafts.isSending('a'), true)
  assert.equal(drafts.startSending('a'), false)
  assert.equal(drafts.startSending('b'), true)
  drafts.stopSending('a')
  drafts.sent('a', 'once')
  assert.deepEqual(seen, [['b', undefined, true], ['a', undefined, false], ['a', 'once', false]])
  assert.equal(drafts.startSending('a'), true)
  stop()
})

test('files that were sent do not return with text written afterwards', () => {
  const drafts = new Drafts<{ text: string; files: string[] }>()
  drafts.keep('a', { text: 'the next message', files: ['photo.png'] })
  drafts.sent('a', 'the first message')
  assert.deepEqual(drafts.get('a'), { text: 'the next message', files: [] })
})

test('a message that could not be sent returns before the text written since', () => {
  const drafts = new Drafts<{ text: string; files: string[] }>(), seen: unknown[] = []
  drafts.subscribe((_chat, _sent, returned) => seen.push(returned))
  drafts.giveBack('a', { text: 'first', files: ['one.png'] })
  assert.deepEqual(drafts.get('a'), { text: 'first', files: ['one.png'] })
  drafts.keep('a', { text: 'next', files: ['two.png'] })
  drafts.giveBack('a', { text: 'first', files: ['one.png'] })
  assert.deepEqual(seen.at(-1), { text: 'first\n\nnext', files: ['one.png', 'two.png'] })
  assert.deepEqual(drafts.get('a'), seen.at(-1))
})

test('only the same content is sent again under the same ID', () => {
  const ids = new MessageIds(), file = {}
  const first = ids.next('a', 'hello', [file])
  assert.match(first, /^[\da-f]{8}-[\da-f]{4}-4[\da-f]{3}-[89ab][\da-f]{3}-[\da-f]{12}$/)
  ids.failed('a', first, 'hello', [file])
  assert.notEqual(ids.next('b', 'hello', [file]), first)
  assert.equal(ids.next('a', 'hello', [file]), first)
  assert.notEqual(ids.next('a', 'hello', [file]), first)
  ids.failed('a', first, 'hello', [file])
  assert.notEqual(ids.next('a', 'hello', [{}]), first)
  assert.notEqual(ids.next('a', 'hello', [file]), first)
})

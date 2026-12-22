import { strict as assert } from 'node:assert'
import { test } from 'node:test'
import { Drafts } from '../src/chat/drafts.ts'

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

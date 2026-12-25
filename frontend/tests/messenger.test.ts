import test from 'node:test'
import assert from 'node:assert/strict'
import source from '../src/i18n/en.json' with { type: 'json' }
import type { SessionEvent, TranscriptPage } from '../src/api/controller.ts'
import { activityLine, activityTexts } from '../src/chat/activity.ts'
import { Drafts, MessageIds } from '../src/chat/drafts.ts'
import { copiedText, messagePlaces, offeredReplies, quoteOf, sendQuery, toggleReaction } from '../src/chat/marks.ts'
import { TextPlayback } from '../src/chat/textPlayback.ts'
import { applySessionEvent, emptyTranscript, groupAssistantReplies, textMessage, type Block, type Message, type Transcript } from '../src/chat/transcript.ts'
import { cacheTranscript, prependTranscriptPage, TranscriptCache } from '../src/chat/transcriptCache.ts'

const offer = 'How do we celebrate?\n```replies\nDinner\nA trip\n```'
const step = (seq: number, turn: number, number: number, id: string, blocks: Block[]) =>
  ({ seq, type: 'assistant/message', data: { turn, step: number, message: { id, blocks } } }) as SessionEvent
const text = (id: string, value: string): Block => ({ id: id + '/0', type: 'text', text: value })
const tool = (id: string, name = 'web_search'): Block => ({ id: id + '/tool', type: 'tool', name, callId: id })
const said = (seq: number, id: string, value: string, replyTo?: object) =>
  ({ seq, type: 'user/message', data: { ...textMessage(id, value), source: 'user', ...(replyTo && { replyTo }) } }) as SessionEvent
const page = (events: SessionEvent[], more: Partial<TranscriptPage> = {}): TranscriptPage =>
  ({ events, before: null, throughSeq: events.at(-1)?.seq ?? null, queue: [], questions: [], ...more })
/** What the chat draws: playback gives saved answers an ID of its own. */
function drawn(messages: Message[]) {
  const player = new TextPlayback()
  player.sync(messages, false, 0, 0)
  return groupAssistantReplies(player.view().messages)
}
const offered = (state: Transcript, open: boolean, pending: Message[] = []) => {
  const replies = drawn([...state.messages, ...pending])
  return [...offeredReplies(replies, messagePlaces(state.messages), state.marks, open).values()]
}

test('marks of an answer in several steps are drawn on its one bubble', () => {
  const { transcript } = cacheTranscript(page([said(1, 'u1', 'Hi'), step(2, 1, 1, 'a1', [text('a1', ' '), tool('c1')]), step(3, 1, 2, 'a2', [text('a2', 'Done')])],
    { marks: { a1: { user: '❤️' }, u1: { kami: '🎉' } } }))
  const places = messagePlaces(transcript.messages)
  assert.deepEqual(drawn(transcript.messages).map(message => transcript.marks?.[places.get(message.id)!]), [{ kami: '🎉' }, { user: '❤️' }])
  // A first step without anything to draw still names the bubble.
  const empty = applySessionEvent(applySessionEvent(emptyTranscript(), step(1, 1, 1, 'a1', [text('a1', '')])), step(2, 1, 2, 'a2', [text('a2', 'Done')]))
  assert.equal(messagePlaces(empty.messages).get(drawn(empty.messages)[0].id), 'a1')
})

test('live marks replace those of the messages they name, and survive a reload and older pages', () => {
  const cache = new TranscriptCache()
  cache.finishLoad('s', page([said(5, 'u5', 'Hi')], { marks: { u5: { kami: '🎉' } }, before: 3 }))
  cache.receive({ sessionId: 's', type: 'chat.marks', data: { marks: { a2: { user: '❤️' } }, throughSeq: 6 } })
  cache.receive({ sessionId: 's', type: 'chat.marks', data: { marks: { a2: {}, u5: { kami: '🚆' } }, throughSeq: 7 } })
  cache.receive({ sessionId: 's', type: 'chat.marks', data: { marks: { u5: { kami: '💀' } }, throughSeq: 2 } }) // Older than the page.
  const entry = cache.get('s')!
  assert.deepEqual(entry.transcript.marks, { u5: { kami: '🚆' }, a2: {} })
  // A page read before the reaction was taken back must not bring it back.
  prependTranscriptPage(entry, page([step(2, 1, 1, 'a2', [text('a2', 'Old')])], { marks: { a2: { user: '❤️' }, a1: { user: '😂' } } }))
  assert.deepEqual(entry.transcript.marks, { a1: { user: '😂' }, u5: { kami: '🚆' }, a2: {} })
})

test('a reaction shows at once, a second tap takes it back, and a failure restores it', async () => {
  const cache = new TranscriptCache(), sent: string[] = []
  cache.finishLoad('s', page([step(1, 1, 1, 'a1', [text('a1', 'Hi')])], { marks: { a1: { choice: 'Dinner' } } }))
  const mark = () => cache.get('s')!.transcript.marks?.a1
  const first = toggleReaction(cache, 's', 'a1', '❤️', async emoji => { sent.push(emoji) })
  assert.deepEqual(mark(), { choice: 'Dinner', user: '❤️' })
  await first
  await toggleReaction(cache, 's', 'a1', '❤️', async emoji => { sent.push(emoji) })
  assert.deepEqual(sent, ['❤️', ''])
  assert.equal(mark()?.user, undefined)
  await assert.rejects(toggleReaction(cache, 's', 'a1', '😂', async () => { throw new Error('offline') }))
  assert.deepEqual(mark(), { choice: 'Dinner', user: undefined })
})

test('offered answers stay with the chosen one, live and after a restart', () => {
  const before = cacheTranscript(page([said(1, 'u1', 'I won'), step(2, 1, 1, 'a1', [text('a1', offer)])])).transcript
  assert.deepEqual(offered(before, true), [{ options: ['Dinner', 'A trip'], chosen: undefined }])
  assert.deepEqual(offered(before, false), [])
  // The tapped answer counts before the Host confirms it.
  assert.deepEqual(offered(before, false, [textMessage('u2', 'A trip')]), [{ options: ['Dinner', 'A trip'], chosen: 'A trip' }])
  const later = [said(1, 'u1', 'I won'), step(2, 1, 1, 'a1', [text('a1', offer)]), said(3, 'u2', 'A trip'), step(4, 2, 1, 'a2', [text('a2', 'Where to?')])]
  assert.deepEqual(offered(cacheTranscript(page(later, { marks: { a1: { choice: 'A trip' } } })).transcript, true), [{ options: ['Dinner', 'A trip'], chosen: 'A trip' }])
  // Another answer was typed, or the words were for another message: nothing was chosen.
  assert.deepEqual(offered(before, false, [textMessage('u2', 'Neither')]), [])
  assert.deepEqual(offered(before, false, [{ ...textMessage('u2', 'A trip'), replyTo: { messageId: 'u1', role: 'user', text: 'I won' } }]), [])
})

test('a quote keeps its text in the message and the queue, without markers', () => {
  const replyTo = { messageId: 'gone', role: 'assistant', text: 'Platform 4' }
  const { transcript } = cacheTranscript(page([said(1, 'u1', 'Sure?', replyTo)]))
  assert.deepEqual(transcript.messages[0].replyTo, replyTo)
  const answer: Message = { id: 'step/1/1', role: 'assistant', blocks: [text('a', 'Let me look.'), tool('c'), text('b', '**Platform 4**\n```replies\nThanks\n```')] }
  assert.deepEqual(quoteOf(answer, 'a1'), { messageId: 'a1', role: 'assistant', text: '**Platform 4**' })
  assert.equal([...quoteOf(textMessage('u', '🚆'.repeat(600)), 'u').text].length, 501)
  assert.equal(copiedText(answer), 'Let me look.\n**Platform 4**')
})

test('words that Kami offered are never sent as typed by the owner', () => {
  assert.equal(sendQuery('m1'), '?id=m1')
  assert.equal(sendQuery('m1', true), '?id=m1&from=card')
  assert.equal(sendQuery('m1', false, 'a 1&from=x'), '?id=m1&replyTo=a%201%26from%3Dx')
})

test('a quote leaves and returns with its message', () => {
  const quote = { messageId: 'a1', role: 'assistant' as const, text: 'Platform 4' }, other = { ...quote, messageId: 'a2' }
  const drafts = new Drafts<{ text: string; files: string[]; replyTo?: typeof quote }>()
  drafts.keep('a', { text: 'newer', files: [], replyTo: quote })
  drafts.sent('a', 'Sure?')
  assert.deepEqual(drafts.get('a'), { text: 'newer', files: [] })
  drafts.giveBack('a', { text: 'Sure?', files: [], replyTo: quote })
  assert.deepEqual(drafts.get('a'), { text: 'Sure?\n\nnewer', files: [], replyTo: quote })
  drafts.keep('b', { text: 'newer', files: [], replyTo: other })
  drafts.giveBack('b', { text: 'Hi', files: [], replyTo: undefined })
  assert.equal(drafts.get('b')?.replyTo, other)
  // Without its quote it is another message, so the Host must not take it for the first.
  const ids = new MessageIds(), first = ids.next('a', 'Sure?', [], 'a1')
  ids.failed('a', first, 'Sure?', [], 'a1')
  assert.notEqual(ids.next('a', 'Sure?', []), first)
  ids.failed('a', first, 'Sure?', [], 'a1')
  assert.equal(ids.next('a', 'Sure?', [], 'a1'), first)
})

test('one plain line says what Kami does, and then what it did', () => {
  const t = (key: string) => key
  const tools = [tool('1'), tool('2'), tool('3', 'mcp__google__calendar_list'), tool('4', 'brand_new_tool')].filter(block => block.type === 'tool')
  const done = { status: 'succeeded' as const }
  assert.deepEqual(activityLine(tools, { 1: done, 2: {}, 3: done, 4: done }, t), { text: 'Searching the web…', running: true, issues: 0 })
  assert.deepEqual(activityLine(tools, { 1: done, 2: { status: 'failed' }, 3: done, 4: done }, t),
    { text: 'Searched the web · Worked with your calendar · Worked on it', running: false, issues: 1 })
})

test('every activity line is in the catalogue', () => {
  assert.deepEqual(activityTexts.filter(key => !Object.hasOwn(source, key)), [])
})

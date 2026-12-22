import assert from 'node:assert/strict'
import test from 'node:test'
import { boardApi, ideaSections, postMessage, validDue } from '../src/board/board.ts'
import { splitReplies } from '../src/chat/replies.ts'

test('one-tap replies leave the message and appear once the block is complete', () => {
  assert.deepEqual(splitReplies('Which one?\n\n```replies\n- The first\nKeep looking\n```'), { text: 'Which one?', replies: ['The first', 'Keep looking'] })
  assert.deepEqual(splitReplies('Which one?\n```replies\nThe fir'), { text: 'Which one?', replies: [] })
  assert.deepEqual(splitReplies('Which one?\n```replies'), { text: 'Which one?', replies: [] })
  assert.deepEqual(splitReplies('```js\nreplies\n```'), { text: '```js\nreplies\n```', replies: [] })
  const code = 'See\n```replies\na\n```\nand then more text'
  assert.deepEqual(splitReplies(code), { text: code, replies: [] })
})

test('board requests use the page paths', async () => {
  const calls: [string, string | undefined, unknown][] = []
  const api = boardApi(async (path, init) => { calls.push([path, init?.method, init?.body]); return undefined as never })
  await api.rate('a/b', 'up')
  await api.refresh()
  assert.deepEqual(calls, [['/v1/board/feed/a%2Fb', 'PATCH', '{"feedback":"up"}'], ['/v1/board/refresh', 'POST', undefined]])
})

test('ideas keep their order in sections and dates are checked', () => {
  const idea = (id: string, category: string) => ({ id, category, title: id, detail: '', prompt: id, createdAt: 0 })
  assert.deepEqual(ideaSections([idea('1', 'For you'), idea('2', 'Health'), idea('3', 'For you')]).map(row => [row.title, row.items.length]), [['For you', 2], ['Health', 1]])
  assert.equal(validDue('2026-02-30'), false)
  assert.equal(validDue('2026-12-29'), true)
  assert.match(postMessage({ id: '1', title: 'T', body: 'a\nb', createdAt: 0 }), /> a\n> b/)
})

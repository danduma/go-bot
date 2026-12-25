import test from 'node:test'
import assert from 'node:assert/strict'
import { ChatApprovals, approvalAnswer, visibleApprovals, type SavedApproval } from '../src/chat/cards/approval.ts'
import { TranscriptCache } from '../src/chat/transcriptCache.ts'
import locale from '../src/i18n/languages.cjs'
import { dictionaries, translate, translateMobile } from '../src/i18n/translate.ts'
import { readCard } from '../src/chat/cards/card.ts'

const request: SavedApproval = { id: 'r/1', hash: 'version-1', chat: 'chat-1', kind: 'channel.post', state: 'waiting', title: 'Post to Work', detail: 'channel: Work\ntext: Hello', reason: 'Share the update' }
const tick = () => new Promise(resolve => setImmediate(resolve))

test('saved approvals load in their own chat and leave editable drafts to their own card', async () => {
  const cache = new TranscriptCache()
  const list = new ChatApprovals('chat-1', async () => ({ approvals: [request, { ...request, id: 'draft' }, { ...request, id: 'other', chat: 'chat-2' }] }))
  const stop = list.follow(cache)
  await tick()
  assert.deepEqual(visibleApprovals(list.get().requests, [{ id: 'draft' }]), [request])
  assert.deepEqual(list.get().error, false)
  stop()
})

test('Host changes and reconnect reload, including an answer from another device', async () => {
  const cache = new TranscriptCache()
  let approvals = [request], reads = 0
  const list = new ChatApprovals('chat-1', async () => { reads++; return { approvals } })
  const stop = list.follow(cache)
  await tick()
  approvals = [{ ...request, hash: 'version-2', detail: 'changed request' }]
  cache.receive({ sessionId: 'chat-1', type: 'approval.changed', data: approvals[0] })
  await tick()
  assert.equal(list.get().requests[0].hash, 'version-2')
  approvals = []
  cache.receive({ type: 'waiting.changed', data: {} })
  await tick()
  assert.deepEqual(list.get().requests, [])
  cache.receive({ type: 'sessions.changed', data: {} })
  await tick()
  assert.equal(reads, 4)
  stop()
})

test('an older load cannot replace a newer version, and read errors can be retried', async () => {
  let resolveOld!: (value: { approvals: SavedApproval[] }) => void
  let calls = 0
  const list = new ChatApprovals('chat-1', async () => {
    calls++
    if (calls === 1) return new Promise(resolve => { resolveOld = resolve })
    if (calls === 3) throw new Error('offline')
    return { approvals: [{ ...request, hash: 'new' }] }
  })
  const old = list.refresh()
  await list.refresh()
  resolveOld({ approvals: [request] }); await old
  assert.equal(list.get().requests[0].hash, 'new')
  await list.refresh(); assert.equal(list.get().error, true)
  await list.refresh(); assert.equal(list.get().error, false)
})

test('buttons answer the saved request ID and exact shown version; model cards never authorize', () => {
  assert.deepEqual(approvalAnswer(request, true), { path: '/v1/approvals/r%2F1', body: { allow: true, hash: 'version-1' } })
  assert.deepEqual(approvalAnswer(request, false).body, { allow: false, hash: 'version-1' })
  assert.deepEqual(readCard({ version: 1, component: 'Approval', text: 'Approve?', ...request }), { component: 'Text', text: 'Approve?' })
})

test('approval controls and errors are translated on both clients in all nine languages', () => {
  for (const { id } of locale.languages) {
    for (const key of ['Approval required', 'Allow once', 'Don’t allow', 'Allow once applies to this operation only.', 'Could not load approvals.', 'The decision could not be sent. Try again.', 'Retry']) {
      assert.ok(translate(id, key))
      assert.equal(translateMobile(id, key), translate(id, key))
      if (id !== 'en') {
        assert.ok(dictionaries[id][key], id + ': ' + key)
        assert.notEqual(translate(id, key), key, id + ': ' + key)
      }
    }
  }
})

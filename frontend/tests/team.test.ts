import test from 'node:test'
import assert from 'node:assert/strict'
import { mergeMessages, terminal, loadMessagePage, type Message, type TeamRequest } from '../src/team/types.ts'

const row = (id: string, seq: string): Message => ({ id, seq, at: '', sender: { id: 'owner', name: 'You', kind: 'user' }, content: [], targets: [] })
test('team message pagination merges overlap without losing sequence precision', () => {
  const first = row('first', '9007199254740992'), last = row('last', '9007199254740993')
  assert.deepEqual(mergeMessages([last], [first, last]), [first, last])
})

test('reconnect fills a multi-page gap even if a newly posted message is already visible', async () => {
  const messages = Array.from({ length: 350 }, (_, index) => row(String(index + 1), String(index + 1)))
  let calls = 0
  const request: TeamRequest = async <T>(path: string) => {
    calls++
    const before = new URL(path, 'http://fixture').searchParams.get('before')
    const end = before ? Number(before) - 1 : messages.length, start = Math.max(0, end - 100)
    return { messages: messages.slice(start, end), before: start ? String(start + 1) : '' } as T
  }
  const previous = [...messages.slice(0, 20), messages.at(-1)!]
  const update = await loadMessagePage(request, '/messages', previous)
  assert.equal(mergeMessages(previous, update.messages).length, 350)
  assert.equal(calls, 4)
})
test('an unconfirmed execution remains pending until explicitly replaced', () => {
  const run = { id: 'run', botId: 'bot', conversationId: 'group', status: 'unknown', triggers: [], cancelRequested: false }
  assert.equal(terminal(run), false)
  assert.equal(terminal({ ...run, supersededBy: 'new-attempt' }), true)
})

test('unreadable Team placeholders never enter client selectors', async () => {
  const { availableTeams } = await import('../src/team/types.ts')
  const base = { name: 'Team', createdAt: '', archived: false, instructions: '' }
  assert.deepEqual(availableTeams([{ ...base, id: 'healthy' }, { ...base, id: 'unreadable', unavailable: true }, { ...base, id: 'archived', archived: true }]).map(team => team.id), ['healthy', 'archived'])
})

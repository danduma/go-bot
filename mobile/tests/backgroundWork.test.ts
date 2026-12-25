import test from 'node:test'
import assert from 'node:assert/strict'
import { BackgroundWork } from '../src/backgroundWork.ts'
import { plainText } from '../../frontend/src/chat/plainText.ts'

const flush = async () => { for (let i = 0; i < 20; i++) await Promise.resolve() }

function setup() {
  const log: string[] = [], listeners = new Set<() => void>()
  const chats = new Map<string, { generating: boolean; pending: 'approval' | 'question' | null }>()
  let allowed = true
  const work = new BackgroundWork({
    notifier: { working: () => { log.push('working'); return allowed }, show: (key, title, text) => { log.push(['show', key, title, text].join('|')) }, clear: () => { log.push('clear') }, takeOpened: () => null },
    chats: { running: () => [...chats].filter(([, item]) => item.generating).map(([id]) => id), summary: id => chats.get(id), subscribe: (_, listener) => { listeners.add(listener); return () => { listeners.delete(listener) } } },
    connection: { start: () => { log.push('start') }, stop: () => { log.push('stop') } },
    name: () => 'Luna',
    chatReply: id => 'answer ' + id,
    text: { working: 'Working', ready: 'Ready', waiting: 'Waiting' },
  })
  return { log, work, refuse: () => { allowed = false },
    chat: (id: string, generating: boolean, pending: 'approval' | null = null) => { chats.set(id, { generating, pending }); listeners.forEach(listener => listener()) } }
}

test('leaving with nothing running closes the connection without a notification', () => {
  const { log, work } = setup()
  work.leave()
  assert.deepEqual(log, ['stop'])
})

test('a chat reply is reported once and then the connection closes', async () => {
  const { log, work, chat } = setup()
  chat('main', true)
  work.leave()
  let done = false
  void work.finished().then(() => { done = true })
  await flush()
  assert.equal(done, false)
  chat('main', false)
  await flush()
  assert.deepEqual(log, ['working', 'show|chat:main|Luna|answer main', 'stop'])
  assert.equal(done, true)
})

test('an approval is announced once while the turn keeps waiting', () => {
  const { log, work, chat } = setup()
  chat('main', true)
  work.leave()
  chat('main', true, 'approval')
  chat('main', true, 'approval')
  assert.deepEqual(log, ['working', 'show|chat:main|Luna|Waiting'])
})

test('returning to the app ends background work and clears notifications', async () => {
  const { log, work, chat } = setup()
  chat('main', true)
  work.leave()
  const finished = work.finished()
  work.enter()
  await finished
  chat('main', false)
  assert.deepEqual(log, ['working', 'clear', 'start'])
})

test('a refused background start falls back to closing the connection', () => {
  const { log, work, chat, refuse } = setup()
  refuse()
  chat('main', true)
  work.leave()
  assert.deepEqual(log, ['working', 'stop'])
})

test('notification text drops Markdown marks but keeps the words', () => {
  assert.equal(plainText('## Done\n\n**Two** files in `src`:\n\n- one\n- [two](https://example.com)'), 'Done\nTwo files in src:\n• one\n• two')
  assert.equal(plainText('2 * 3 * 4 = snake_case_name'), '2 * 3 * 4 = snake_case_name')
})

test('a service that starts after the work ended may stop at once', async () => {
  const { work, chat } = setup()
  chat('main', true)
  work.leave()
  chat('main', false)
  let done = false
  void work.finished().then(() => { done = true })
  await flush()
  assert.equal(done, true)
})

test('a message sent just before leaving still announces its reply', async () => {
  const { log, work, chat } = setup()
  const settle = work.sending('main')
  work.leave()
  settle(true)
  chat('other', false)
  assert.deepEqual(log, ['working'])
  chat('main', true)
  chat('main', false)
  await flush()
  assert.deepEqual(log, ['working', 'show|chat:main|Luna|answer main', 'stop'])
})

test('a send that fails or never starts a turn lets the connection close quietly', context => {
  context.mock.timers.enable({ apis: ['setTimeout'] })
  for (const accepted of [true, false]) {
    const { log, work } = setup()
    const settle = work.sending('main')
    work.leave()
    settle(accepted)
    if (accepted) { assert.deepEqual(log, ['working']); context.mock.timers.tick(60_000) }
    assert.deepEqual(log, ['working', 'stop'])
  }
})

test('a reply that finished before leaving is not announced', () => {
  const { log, work, chat } = setup()
  const settle = work.sending('main')
  chat('main', true)
  settle(true)
  chat('main', false)
  work.leave()
  assert.deepEqual(log, ['stop'])
})

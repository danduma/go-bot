import assert from 'node:assert/strict'
import { test } from 'node:test'
import { TopicsManager } from '../src/topics/TopicsManager.ts'
import { TranscriptCache } from '../src/chat/transcriptCache.ts'
import { Drafts, storedDrafts } from '../src/chat/drafts.ts'
import { mentionable, mentionParts } from '../src/chat/mentions.ts'
import { parseRoute, routePath, type AppRoute } from '../src/navigation/routes.ts'
import { boardApi } from '../src/board/board.ts'
import { byTopic } from '../src/topics/filter.ts'
import type { SessionRow } from '../src/api/controller.ts'

type Sent = { path: string; method: string; body: any; answer: (value: unknown) => void; fail: (error: unknown) => void }
const settle = async () => { for (let n = 0; n < 20; n++) await new Promise(resolve => setImmediate(resolve)) }
const topic = (slug: string, more = {}) => ({ slug, title: slug[0].toUpperCase() + slug.slice(1), sessionId: slug + '-chat', path: '', archived: false, duties: [], unread: 0, ...more })
const chat = (sessionId: string, day: number, more: Partial<SessionRow> = {}): SessionRow => ({ sessionId, createdAt: `2026-12-${String(day).padStart(2, '0')}T10:00:00Z`, unread: 0, ...more })

/** Holds every request until the test answers it. */
function held() {
  const waiting: Sent[] = [], sent: Sent[] = []
  const manager = new TopicsManager(<T>(path: string, options?: RequestInit) => new Promise<T>((resolve, reject) => {
    const request = { path, method: options?.method ?? 'GET', body: options?.body && JSON.parse(String(options.body)), answer: resolve as Sent['answer'], fail: reject }
    waiting.push(request); sent.push(request)
    // The browser drops a request that was given up.
    options?.signal?.addEventListener('abort', () => { const at = waiting.indexOf(request); if (at >= 0) waiting.splice(at, 1) })
  }), 0)
  const take = async (match: string, method = 'GET') => {
    for (let left = 50; left; left--) {
      const at = waiting.findIndex(item => item.path.startsWith(match) && item.method === method)
      if (at >= 0) return waiting.splice(at, 1)[0]
      await settle()
    }
    throw Error('no request for ' + method + ' ' + match)
  }
  return { manager, waiting, sent, take, async lists(topics: unknown[], sessions: SessionRow[], nextCursor?: string) {
    (await take('/v1/topics')).answer({ topics }); (await take('/v1/sessions')).answer({ sessions, nextCursor }); await settle()
  } }
}
/** Answers at once, from what `host` holds now. */
function live(host: { topics: any[]; sessions: SessionRow[] }) {
  const sent: { method: string; path: string; body: any }[] = []
  const manager = new TopicsManager(async <T>(path: string, options?: RequestInit) => {
    const body = options?.body && JSON.parse(String(options.body)), method = options?.method ?? 'GET'
    sent.push({ method, path, body })
    if (path.startsWith('/v1/topics?')) return { topics: structuredClone(host.topics) } as T
    if (path.startsWith('/v1/sessions?')) {
      const query = new URLSearchParams(path.split('?')[1]), from = query.get('cursor') ? host.sessions.findIndex(row => row.sessionId === query.get('cursor')) + 1 : 0, to = from + Number(query.get('limit'))
      return { sessions: structuredClone(host.sessions.slice(from, to)), ...(to < host.sessions.length && { nextCursor: host.sessions[to - 1].sessionId }) } as T
    }
    if (path.endsWith('/read')) return { unread: 0, readSeq: body.seq } as T
    if (method === 'POST') { const made = { ...topic('made'), title: body.title, ...(body.sessionId && { sessionId: body.sessionId }) }; host.topics.push(made); return made as T }
    if (path.startsWith('/v1/topics/')) { const row = host.topics.find(row => row.slug === path.split('/')[3]); Object.assign(row, body); return { ...row } as T }
    return { sessionId: path.split('/')[3], topic: body.topic } as T
  }, 0)
  return { manager, sent }
}

test('chats stand under their topic, side chats on their own, and the chats of apps and topics in neither', async () => {
  const { manager, lists } = held(), stop = manager.start(new TranscriptCache())
  await lists([topic('travel'), topic('old', { archived: true })], [
    chat('main', 9, { isMain: true }), chat('travel-chat', 8, { topic: 'travel', topicChat: true }), chat('trains', 7, { topic: 'travel' }),
    chat('budget', 6, { app: 'app', topic: 'travel' }), chat('roses', 5), chat('lost', 4, { topic: 'old' })])
  assert.deepEqual(manager.active().map(item => item.slug), ['travel'])
  assert.deepEqual(manager.inside('travel').map(row => row.sessionId), ['trains'])
  assert.deepEqual(manager.side().map(row => row.sessionId), ['roses'])
  assert.equal(manager.topicOf('travel-chat'), 'travel'); assert.equal(manager.topicOf('trains'), 'travel'); assert.equal(manager.topicOf('roses'), '')
  assert.equal(manager.titleOf('travel-chat'), 'Travel')
  stop()
})

test('chats made at the same time keep the order of the Host', async () => {
  const { manager, lists } = held(), stop = manager.start(new TranscriptCache())
  await lists([], [chat('c', 5), chat('a', 7), chat('b', 7)])
  assert.deepEqual(manager.side().map(row => row.sessionId), ['a', 'b', 'c'])
  manager.added(chat('0', 7))
  assert.deepEqual(manager.side().map(row => row.sessionId), ['0', 'a', 'b', 'c'])
  stop()
})

test('a list that was asked for before an event does not bring back what the event changed', async () => {
  const { manager, take, lists } = held(), cache = new TranscriptCache(), stop = manager.start(cache)
  await lists([topic('travel', { unread: 2 })], [chat('travel-chat', 8, { topic: 'travel', topicChat: true, unread: 2 }), chat('roses', 5, { unread: 1 })])
  assert.equal(manager.unread('travel-chat'), 2)
  cache.receive({ type: 'topics.changed', data: {} })
  const topics = await take('/v1/topics'), sessions = await take('/v1/sessions')
  // Read on another device, and answered meanwhile, before the old list arrives.
  cache.receive({ sessionId: 'travel-chat', type: 'chat.read', data: { readSeq: 9, unread: 0 } })
  cache.receive({ sessionId: 'roses', type: 'chat.read', data: { readSeq: 1, unread: 3 } })
  manager.removed('gone')
  topics.answer({ topics: [topic('travel', { unread: 2 })] })
  sessions.answer({ sessions: [chat('gone', 9), chat('travel-chat', 8, { topic: 'travel', topicChat: true, unread: 2 }), chat('roses', 5, { unread: 1 })] })
  await settle()
  assert.equal(manager.unread('travel-chat'), 0); assert.equal(manager.unread('roses'), 3)
  assert.deepEqual(manager.side().map(row => row.sessionId), ['roses'])
  // A list asked for later says how it is now.
  manager.refresh(); await lists([topic('travel', { unread: 5 })], [chat('gone', 9), chat('roses', 5, { unread: 0 })])
  assert.equal(manager.unread('travel-chat'), 5); assert.equal(manager.unread('roses'), 0); assert.equal(manager.side().length, 2)
  stop()
})

test('after a reconnect the lists are read again, and an answer from before is ignored', async () => {
  const { manager, take, lists, waiting } = held(), cache = new TranscriptCache(), stop = manager.start(cache)
  cache.connection(false)
  const old = await take('/v1/topics'), oldChats = await take('/v1/sessions')
  cache.connection(true); cache.connection(false)
  await lists([topic('travel')], [chat('new', 9)])
  old.answer({ topics: [] }); oldChats.answer({ sessions: [chat('stale', 1)] }); await settle()
  assert.deepEqual(manager.active().map(item => item.slug), ['travel']); assert.deepEqual(manager.side().map(row => row.sessionId), ['new'])
  while (waiting.length) await lists([topic('travel')], [chat('new', 9)])
  stop()
})

test('a list that cannot be read keeps what is shown, says so and is tried again', async () => {
  const { manager, take, lists } = held(), stop = manager.start(new TranscriptCache())
  await lists([topic('travel')], [chat('roses', 5)])
  manager.refresh()
  ;(await take('/v1/topics')).answer({ topics: [topic('travel')] }); (await take('/v1/sessions')).fail(Error('offline')); await settle()
  assert.equal(manager.failed, true); assert.equal(manager.side().length, 1)
  manager.refresh(); await lists([topic('travel')], [chat('roses', 5)])
  assert.equal(manager.failed, false)
  stop()
})

test('long lists come in pages, a refresh keeps all of them, and a quiet chat is found when it is opened', async () => {
  const host = { topics: [] as ReturnType<typeof topic>[], sessions: Array.from({ length: 300 }, (_, n) => ({ ...chat('chat-' + String(n).padStart(3, '0'), 1), ...(n === 250 && { topic: 'travel' }) })) }
  const { manager, sent } = live(host), cache = new TranscriptCache(), stop = manager.start(cache)
  await settle(); assert.equal(manager.side().length, 30); assert.equal(manager.hasMore, true)
  manager.more(); await settle(); assert.ok(manager.side().length > 30 && manager.hasMore)
  const shown = manager.side().length
  cache.receive({ type: 'sessions.changed', data: {} }); await settle(); assert.ok(manager.side().length >= shown)
  assert.equal(manager.topicOf('chat-250'), undefined, 'not known yet')
  manager.open('chat-250'); await settle(); assert.equal(manager.topicOf('chat-250'), 'travel')
  // With a topic all chats are read: only the whole list tells which are in it.
  host.topics.push(topic('travel'))
  const other = live(host), end = other.manager.start(new TranscriptCache()); await settle()
  assert.equal(other.manager.inside('travel').length, 1); assert.equal(other.manager.hasMore, false)
  assert.ok(sent.length < 30, 'requests: ' + sent.length)
  stop(); end()
})

test('after a reload a folded topic still has the unread mark of an old chat', async () => {
  const host = { topics: [topic('travel')], sessions: Array.from({ length: 170 }, (_, n) => ({ ...chat('chat-' + String(n).padStart(3, '0'), 1), ...(n === 169 && { topic: 'travel', unread: 2 }) })) }
  for (const visit of ['first', 'reload']) {
    const { manager, sent } = live(host), stop = manager.start(new TranscriptCache()); await settle()
    assert.deepEqual(manager.inside('travel').map(row => manager.unread(row.sessionId)), [2], visit); assert.equal(manager.anyUnread(), true, visit)
    assert.equal(sent.filter(item => item.path.startsWith('/v1/sessions?')).length, 3, 'each page is read once')
    stop()
  }
})

test('an archived topic and its chats are not counted as unread, also after a reload', async () => {
  const chats = [chat('travel-chat', 8, { topic: 'travel', topicChat: true, unread: 1 }), chat('trains', 7, { topic: 'travel', unread: 2 }), chat('roses', 5)]
  const host = { topics: [topic('travel', { unread: 1 })], sessions: chats }, { manager } = live(host), cache = new TranscriptCache(), stop = manager.start(cache)
  await settle(); assert.equal(manager.anyUnread(), true)
  const archiving = manager.archive('travel', true)
  // The Host leaves out the chats of an archived topic.
  host.sessions = [chats[2]]
  await archiving; assert.equal(manager.anyUnread(), false, 'at once'); await settle(); assert.equal(manager.anyUnread(), false, 'after the lists are read')
  cache.receive({ sessionId: 'trains', type: 'chat.read', data: { readSeq: 1, unread: 3 } }); assert.equal(manager.anyUnread(), false, 'after an event')
  const again = live(host), end = again.manager.start(new TranscriptCache()); await settle(); assert.equal(again.manager.anyUnread(), false, 'after a reload')
  cache.receive({ sessionId: 'roses', type: 'chat.read', data: { readSeq: 1, unread: 1 } }); assert.equal(manager.anyUnread(), true, 'other chats still count')
  host.sessions = chats; await manager.archive('travel', false); await settle()
  cache.receive({ sessionId: 'roses', type: 'chat.read', data: { readSeq: 2, unread: 0 } }); assert.equal(manager.anyUnread(), true, 'brought back')
  stop(); end()
})

test('the chat of an app in an archived topic still counts as unread, since Apps still shows it', async () => {
  const host = { topics: [topic('travel', { archived: true })], sessions: [chat('budget', 6, { app: 'app', topic: 'travel', unread: 2 })] }
  const { manager } = live(host), stop = manager.start(new TranscriptCache()); await settle()
  assert.equal(manager.unread('budget'), 2); assert.equal(manager.anyUnread(), true)
  stop()
})

test('topics are made, renamed, archived and brought back, and chats move in and out', async () => {
  const host = { topics: [topic('travel')], sessions: [chat('roses', 5, { title: 'Roses' })] }, { manager, sent } = live(host), stop = manager.start(new TranscriptCache())
  await settle()
  await manager.move('roses', 'travel')
  assert.equal(manager.topicOf('roses'), 'travel'); assert.deepEqual(manager.inside('travel').map(row => row.sessionId), ['roses'])
  await manager.move('roses', ''); assert.deepEqual(manager.side().map(row => row.sessionId), ['roses'])
  const made = await manager.create('Garden', 'roses')
  assert.equal(made.sessionId, 'roses'); assert.equal(manager.side().length, 0); assert.equal(manager.titleOf('roses'), 'Garden')
  await manager.rename('travel', 'Trips'); assert.equal(manager.title('travel'), 'Trips')
  await manager.archive('travel', true); assert.deepEqual(manager.active().map(item => item.slug), ['made'])
  await manager.archive('travel', false); assert.equal(manager.active().length, 2)
  assert.deepEqual(sent.filter(item => item.method !== 'GET').map(item => [item.method, item.path, item.body]), [
    ['PATCH', '/v1/sessions/roses', { topic: 'travel' }], ['PATCH', '/v1/sessions/roses', { topic: '' }], ['POST', '/v1/topics', { title: 'Garden', sessionId: 'roses' }],
    ['PATCH', '/v1/topics/travel', { title: 'Trips' }], ['PATCH', '/v1/topics/travel', { archived: true }], ['PATCH', '/v1/topics/travel', { archived: false }]])
  stop()
})

test('a request for an app finds the Development topic, brings it back or makes it again, and never takes another chat', async () => {
  const asked = async (topics: any[], read = true) => {
    const { manager, sent } = live({ topics, sessions: [] }), stop = read ? manager.start(new TranscriptCache()) : () => {}
    await settle(); sent.length = 0
    const { sessionId, archived } = await manager.development()
    await settle(); stop()
    assert.equal(archived, false)
    return [sessionId, ...sent.filter(item => item.method !== 'GET').map(item => item.method + ' ' + item.path + ' ' + JSON.stringify(item.body))]
  }
  assert.deepEqual(await asked([topic('work'), topic('development')]), ['development-chat'])
  assert.deepEqual(await asked([topic('work'), topic('development')], false), ['development-chat'], 'before the list was read')
  assert.deepEqual(await asked([topic('development', { title: 'Code' })]), ['development-chat'], 'a renamed topic keeps its slug')
  assert.deepEqual(await asked([topic('development', { archived: true }), topic('development-2', { title: 'Development' })]), ['development-2-chat'])
  assert.deepEqual(await asked([topic('development', { archived: true })]), ['development-chat', 'PATCH /v1/topics/development {"archived":false}'])
  assert.deepEqual(await asked([topic('work')]), ['made-chat', 'POST /v1/topics {"title":"Development"}'])
  const offline = held(), answer = offline.manager.development()
  ;(await offline.take('/v1/topics')).fail(Error('offline'))
  await assert.rejects(answer, /offline/)
})

test('only what is on the screen is reported as read, once, and tried again after a failure', async () => {
  const { manager, take, lists, waiting } = held(), cache = new TranscriptCache(), stop = manager.start(cache)
  await lists([], [chat('roses', 5, { unread: 2 })])
  assert.equal(manager.anyUnread(), true); assert.equal(waiting.length, 0)
  manager.watch('roses', 7)
  assert.equal(manager.unread('roses'), 0, 'what is being read has no mark')
  const first = await take('/v1/sessions/roses/read', 'PUT'); assert.deepEqual(first.body, { seq: 7 })
  first.fail(Error('offline')); await settle()
  manager.watch('roses', 7)
  const again = await take('/v1/sessions/roses/read', 'PUT')
  // A new message arrives while the answer is on its way. The answer is older than the event.
  cache.receive({ sessionId: 'roses', type: 'chat.read', data: { readSeq: 7, unread: 1 } })
  again.answer({ readSeq: 7, unread: 0 }); await settle()
  manager.watch('', 0)
  assert.equal(manager.unread('roses'), 1)
  manager.watch('roses', 7); await settle(); assert.equal(waiting.length, 0, 'nothing further has been seen')
  manager.watch('roses', 12); assert.deepEqual((await take('/v1/sessions/roses/read', 'PUT')).body, { seq: 12 })
  stop()
})

test('a chat with nothing unread is not reported', async () => {
  const { manager, lists, waiting } = held(), stop = manager.start(new TranscriptCache())
  await lists([], [chat('roses', 5)]); manager.watch('roses', 7); await settle()
  assert.equal(waiting.length, 0); assert.equal(manager.anyUnread(), false)
  stop()
})

test('tags in a message are found as the Host finds them', () => {
  const all = mentionable([{ id: 'b', title: 'Travel budget', type: 'finance' }] as never, [topic('travel'), topic('client-work', { title: 'Client Work' }), topic('old', { archived: true })])
  const names = (text: string) => mentionParts(text, all).filter(part => typeof part !== 'string').map(part => part.kind + ':' + part.id)
  assert.deepEqual(names('How is @Travel budget, and @travel?'), ['app:b', 'topic:travel'])
  assert.deepEqual(names('@Client Work. mail a@travel.com @travels @travel.com @old @@travel'), ['topic:client-work'])
  assert.deepEqual(mentionParts('Ask @travel now', all).map(part => typeof part === 'string' ? part : '[' + part.text + ']'), ['Ask ', '[@travel]', ' now'])
  assert.deepEqual(mentionParts('nothing', all), ['nothing'])
})

test('a draft survives a reload without its files, and is gone once it was sent or given up', () => {
  const kept = new Map<string, string>()
  const storage = { getItem: (key: string) => kept.get(key) ?? null, setItem: (key: string, value: string) => { kept.set(key, value) }, removeItem: (key: string) => { kept.delete(key) }, key: (at: number) => [...kept.keys()][at] ?? null, get length() { return kept.size } }
  const open = () => new Drafts<{ text: string; files: unknown[]; replyTo?: unknown }>(storedDrafts('draft/', () => storage))
  const first = open(), quote = { messageId: 'm', role: 'user', text: 'x' }
  first.keep('qa/a', { text: 'pack the', files: [{}], replyTo: quote }); first.keep('qa/b', { text: 'other', files: [] }); first.keep('else/a', { text: 'not mine', files: [] })
  assert.deepEqual(open().get('qa/a'), { text: 'pack the', files: [], replyTo: quote })
  first.sent('qa/a', 'pack the'); assert.equal(open().get('qa/a'), undefined)
  first.giveBack('qa/a', { text: 'pack the', files: [] }); assert.equal(open().get('qa/a')?.text, 'pack the')
  first.keep('qa/a', undefined); assert.equal(open().get('qa/a'), undefined)
  first.forget('qa/'); assert.equal(first.get('qa/b'), undefined); assert.equal(open().get('qa/b'), undefined); assert.equal(open().get('else/a')?.text, 'not mine')
  kept.set('draft/qa/c', '{broken'); assert.equal(open().get('qa/c'), undefined)
  const blocked = new Drafts<{ text: string; files: unknown[] }>(storedDrafts('draft/', () => { throw Error('storage is off') }))
  blocked.keep('qa/a', { text: 'still here', files: [] }); assert.equal(blocked.get('qa/a')?.text, 'still here')
})

test('goals and tasks open filtered by a topic, and keep the filter in their address', () => {
  for (const route of [{ section: 'tasks', topic: 'travel' }, { section: 'board', page: 'goals', topic: 'työ & muut' }, { section: 'tasks' }, { section: 'board', page: 'goals' }] as AppRoute[]) assert.deepEqual(parseRoute(routePath(route)), route)
  assert.deepEqual(parseRoute('/feed?topic=travel'), { section: 'board', page: 'feed' })
  const rows = [{ id: 1, topic: 'travel' }, { id: 2 }, { id: 3, topic: 'work' }]
  assert.deepEqual(byTopic(rows, 'travel').map(row => row.id), [1]); assert.equal(byTopic(rows, undefined), rows)
})

test('a goal is saved with its topic', async () => {
  const sent: unknown[] = []
  const api = boardApi(async (path, init) => { sent.push([init?.method, path, JSON.parse(String(init?.body))]); return {} as never })
  await api.createGoal({ title: 'See Lisbon', topic: 'travel' }); await api.updateGoal('g', { topic: '' })
  assert.deepEqual(sent, [['POST', '/v1/board/goals', { title: 'See Lisbon', topic: 'travel' }], ['PATCH', '/v1/board/goals/g', { topic: '' }]])
})

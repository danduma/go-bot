import assert from 'node:assert/strict'
import { test } from 'node:test'
import { AppCache, type AppStorage } from '../src/apps/cache.ts'
import { handleAppMessage, type AppRequest, type AppRow } from '../src/apps/bridge.ts'
import { Places } from '../src/apps/places.ts'
import { placeText, type PlaceKey } from '../src/apps/placeText.ts'
import { insertMention, mentionable, mentionAt, mentionChoices } from '../src/chat/mentions.ts'
import { TranscriptCache } from '../src/chat/transcriptCache.ts'
import locale from '../src/i18n/languages.cjs'

const storage: AppStorage = { read: async () => undefined, write: async () => {}, remove: async () => {} }
const row = (id: string, changes: Partial<AppRow> = {}): AppRow => ({ id, title: id, type: 'other', projectPath: '', published: true, pinned: false, updatedAt: 'now', build: 'b1', position: 0, ...changes })
const topic = (slug: string, title: string, sessionId = slug + '-chat', archived = false) => ({ slug, title, sessionId, path: '', archived, duties: [] })
const settle = async () => { for (let n = 0; n < 10; n++) await new Promise(resolve => setImmediate(resolve)) }

test("a page's live line shows at once, waits for the Host and survives a list read meanwhile", async () => {
  let away = true
  const sent: string[] = [], host = row('a', { tile: 'old' })
  const cache = new AppCache(async <T>(path: string, options?: RequestInit) => {
    if (path === '/v1/apps') return [{ ...host }] as T
    assert.equal(path, '/v1/apps/a/tile'); assert.equal(options?.method, 'PUT')
    sent.push(JSON.parse(String(options?.body)).text)
    if (away) throw Error('offline')
    host.tile = sent.at(-1)!.trim()
    return { ...host } as T
  }, storage)
  await cache.apps()
  const write = (text: string) => handleAppMessage({ channel: 'kami-app', id: '1', method: 'tile.set', args: { text } }, 'a', cache.pageRequest('a'))
  assert.deepEqual(await write('62 €'), { channel: 'kami-app-result', id: '1', value: null })
  assert.equal(cache.list.rows?.[0].tile, '62 €')
  await cache.apps(true)
  assert.equal(cache.list.rows?.[0].tile, '62 €', 'the older line on the Host does not come back')
  away = false
  cache.connection(true); await settle()
  assert.equal(host.tile, '62 €')
  await Promise.all([write('1'), write('2'), write(' 3 ')])
  await settle()
  assert.equal(host.tile, '3'); assert.equal(cache.list.rows?.[0].tile, '3')
  assert.deepEqual(sent, ['62 €', '62 €', '1', ' 3 '], 'only the newest of several lines follows the one on its way')
  cache.connection(false)
})

test('a preview keeps no live line, and a page cannot write that of another app', async () => {
  const none: AppRequest = async () => { throw Error('nothing is asked of the Host') }
  const cache = new AppCache(none, storage)
  const message = { channel: 'kami-app', id: '1', method: 'tile.set', args: { text: 'x' } }
  assert.equal((await handleAppMessage(message, 'a', cache.previewRequest, true))?.value, null)
  await assert.rejects(cache.pageRequest('a')('/v1/apps/b/tile', { method: 'PUT', body: '{"text":"x"}' }), /Unsupported/)
  await assert.rejects(cache.pageRequest('a', true)('/v1/apps/a/tile', { method: 'PUT', body: '{"text":"x"}' }), /Unsupported/)
  await assert.rejects(cache.pageRequest('a')('/v1/apps/a', { method: 'PATCH', body: '{"topic":"x"}' }), /Unsupported/)
})

test('a chosen topic is in the list at once', async () => {
  const cache = new AppCache(async <T>(path: string, options?: RequestInit) => (path === '/v1/apps' ? [row('a')] : row('a', { topic: JSON.parse(String(options?.body)).topic })) as T, storage)
  await cache.apps()
  await cache.request('/v1/apps/a', { method: 'PATCH', body: '{"topic":"travel"}' })
  assert.equal(cache.list.rows?.[0].topic, 'travel')
})

test('the topic of a chat is found on a later page and follows a move', async () => {
  let place = 'travel'
  const asked: string[] = [], events = new TranscriptCache()
  const places = new Places(async <T>(path: string) => {
    asked.push(path)
    if (path.startsWith('/v1/topics')) return { topics: [topic('travel', 'Travel'), topic('old', 'Old', 'old-chat', true)] } as T
    return (path.includes('cursor=next') ? { sessions: [{ sessionId: 'side', topic: place }] } : { sessions: [{ sessionId: 'first' }], nextCursor: 'next' }) as T
  })
  const stop = places.start(events)
  await settle()
  assert.deepEqual(asked, ['/v1/topics?archived=true'], 'chats are not listed before one is open')
  places.open('travel-chat')
  assert.equal(places.topicOf('travel-chat'), 'travel')
  assert.equal(asked.length, 1)
  places.open('side'); await settle()
  assert.equal(places.topicOf('side'), 'travel'); assert.equal(places.topicOf('first'), '')
  place = ''
  events.receive({ sessionId: 'side', type: 'sessions.changed', data: { sessionId: 'side', topic: '' } }); await settle()
  assert.equal(places.topicOf('side'), '')
  assert.deepEqual(places.active().map(item => item.slug), ['travel'])
  assert.equal(places.title('old'), 'Old'); assert.equal(places.title('gone'), 'gone')
  stop()
})

test('a side chat moved while another place is open is shown in its new topic', async () => {
  for (const [elsewhere, name] of [['', 'the main chat'], ['travel-chat', 'a topic']]) {
    let place = 'travel'
    const events = new TranscriptCache()
    const places = new Places(async <T>(path: string) => (path.startsWith('/v1/topics') ? { topics: [topic('travel', 'Travel'), topic('work', 'Work')] } : { sessions: [{ sessionId: 'side', topic: place }] }) as T)
    const stop = places.start(events)
    places.open('side'); await settle()
    assert.equal(places.topicOf('side'), 'travel')
    places.open(elsewhere)
    place = 'work'
    events.receive({ sessionId: 'side', type: 'sessions.changed', data: { sessionId: 'side', topic: 'work' } }); await settle()
    places.open('side'); await settle()
    assert.equal(places.topicOf('side'), 'work', 'from ' + name)
    stop()
  }
})

/** Chats on two pages, where every answer waits until the test lets it through. */
function heldPlaces(place: () => string) {
  const waiting: { path: string; answer: () => void }[] = [], events = new TranscriptCache()
  const places = new Places(<T>(path: string) => new Promise<T>(resolve => {
    const value = path.startsWith('/v1/topics') ? { topics: [topic('travel', 'Travel'), topic('work', 'Work')] }
      : path.includes('cursor=next') ? { sessions: [{ sessionId: 'far', topic: place() }, { sessionId: 'other', topic: 'work' }] } : { sessions: [{ sessionId: 'first' }], nextCursor: 'next' }
    waiting.push({ path, answer: () => resolve(value as T) })
  }))
  const next = async (at = 0) => { waiting.splice(at, 1)[0].answer(); await settle() }
  return { places, events, waiting, next, all: async () => { while (waiting.length) await next() } }
}

test('a late lookup for a chat that was left does not lose the topic of the one on screen', async () => {
  {
    const { places, events, all } = heldPlaces(() => 'travel'), stop = places.start(events)
    await all()
    places.open('far'); await all()
    assert.equal(places.topicOf('far'), 'travel')
    places.open('unknown'); places.open('far'); await all()
    assert.equal(places.topicOf('far'), 'travel', 'back in a known chat')
    stop()
  }
  // Two lookups at once, and the one that was left answers last.
  const { places, events, waiting, next, all } = heldPlaces(() => 'travel'), stop = places.start(events)
  await all()
  places.open('unknown'); places.open('far')
  assert.equal(waiting.length, 2)
  await next(1); await next(1)
  assert.equal(places.topicOf('far'), 'travel')
  await all()
  assert.equal(places.topicOf('far'), 'travel', 'answered out of order')
  stop()
})

test('a chat that moved is looked up again when it was left before its new topic was read', async () => {
  let place = 'travel'
  const { places, events, next, all } = heldPlaces(() => place)
  const stop = places.start(events)
  await all()
  places.open('far'); await all()
  place = 'work'
  events.receive({ sessionId: 'far', type: 'sessions.changed', data: { sessionId: 'far', topic: 'work' } })
  await next()
  assert.equal(places.topicOf('far'), 'travel', 'it keeps its place until it is read again')
  places.open(''); await all()
  places.open('far'); await all()
  assert.equal(places.topicOf('far'), 'work')
  stop()
})

test('a tag is offered where the Host would read one', () => {
  const at = (text: string) => mentionAt(text, text.length)?.query
  assert.equal(at('@'), ''); assert.equal(at('look at @Travel bu'), 'Travel bu'); assert.equal(at('(@tr'), 'tr'); assert.equal(at('旅行。@预'), '预')
  for (const text of ['me@work', '@@work', 'a_@work', 'é@work', '@line\nnext', 'no tag']) assert.equal(at(text), undefined, text)
  assert.equal(mentionAt('@Travel now', 4)?.query, 'Tra')
})

test('tags complete by the beginning of a name or word, and end after a whole name', () => {
  const all = mentionable([row('1', { title: 'Travel budget' }), row('2', { title: 'Budget' }), row('3', { title: ' ' })], [topic('travel', 'Travel'), topic('old', 'Old', 'c', true)])
  const names = (query: string) => mentionChoices(all, query).map(item => item.kind + ':' + item.name)
  assert.deepEqual(names(''), ['app:Travel budget', 'app:Budget', 'topic:Travel'])
  assert.deepEqual(names('BUD'), ['app:Budget', 'app:Travel budget'])
  assert.deepEqual(names('travel b'), ['app:Travel budget'])
  assert.deepEqual(names('travel '), [], 'the topic is written; Enter sends the message')
  assert.deepEqual(names('nothing'), []); assert.deepEqual(names('old'), [])
  assert.deepEqual(insertMention('See @tra please', 8, all[0]), { text: 'See @Travel budget please', caret: 19 })
  assert.deepEqual(insertMention('@', 1, all[2]), { text: '@Travel ', caret: 8 })
})

test('every text has all nine languages and keeps the name', () => {
  const keys: PlaceKey[] = ['all', 'filter', 'topic', 'noTopic', 'ask', 'draft', 'pinned', 'tag', 'app', 'empty', 'choose', 'topicMissing']
  assert.equal(locale.languages.length, 9)
  for (const { id } of locale.languages) for (const key of keys) {
    const text = placeText(id, key, 'Bit$&')
    assert.ok(text.trim(), id + ' ' + key); assert.ok(!text.includes('{'), id + ' ' + key)
    assert.equal(text.includes('Bit$&'), ['ask', 'choose'].includes(key), id + ' ' + key)
    if (id !== 'en' && !['app', 'topic'].includes(key)) assert.notEqual(text, placeText('en', key, 'Bit$&'), id + ' ' + key)
  }
})

import assert from 'node:assert/strict'
import { test } from 'node:test'
import type { AssistantSettings } from '../src/board/board.ts'
import { CHIEF } from '../src/bots/looks.ts'
import { ChiefStore } from '../src/bots/chiefStore.ts'
import { greetedBy } from '../src/chat/welcome.ts'
import { textMessage } from '../src/chat/transcript.ts'

const settle = () => new Promise(resolve => setTimeout(resolve, 0))
const rose = { ...CHIEF, colour: 'rose' } as const
/** An account on a server. Calls wait while it is `held` and fail while it is `down`. */
function server(saved: Partial<AssistantSettings> = {}) {
  const account = { name: '', look: '', introduced: false, personality: '', ...saved } as AssistantSettings
  const waiting: (() => void)[] = []
  const it = {
    account, sent: [] as Partial<AssistantSettings>[], down: false, held: false,
    release() { it.held = false; waiting.splice(0).forEach(go => go()) },
    calls: {
      async settings() { const answer = { ...account }; if (it.held) await new Promise<void>(go => waiting.push(go)); if (it.down) throw new Error('down'); return answer },
      async configure(change: Partial<AssistantSettings>) { if (it.held) await new Promise<void>(go => waiting.push(go)); if (it.down) throw new Error('down'); it.sent.push(change); Object.assign(account, change) },
    },
  }
  return it
}
function device(saved: string | null = null) {
  const disk = { text: saved }
  return { disk, store: new ChiefStore(saved, text => { disk.text = text }) }
}

test('a name and look chosen on one device appear on another', async () => {
  const host = server(), web = device(), phone = device()
  web.store.connect('ana', host.calls); await settle()
  assert.equal(web.store.snapshot().account, 'ready')
  web.store.save({ name: ' Luna ', look: rose, introduced: true, personality: 'Be brief.' }); await settle()
  assert.deepEqual(host.account, { name: 'Luna', look: 'bit:square.dot.sort.rose', introduced: true, personality: 'Be brief.' })
  phone.store.connect('ana', host.calls); await settle()
  const { name, look, introduced, personality } = phone.store.snapshot()
  assert.deepEqual({ name, look, introduced, personality }, { name: 'Luna', look: rose, introduced: true, personality: 'Be brief.' })
  assert.equal(new ChiefStore(phone.disk.text, () => {}).snapshot().name, 'Luna', 'drawn at once next time')
  assert.doesNotMatch(phone.disk.text!, /brief/, 'the device keeps no copy of a saved personality')
})

test('a choice made while the server is away is sent later, also after a restart', async () => {
  const host = server({ name: 'Old', personality: 'Theirs' }), first = device()
  host.down = true
  first.store.connect('ana', host.calls); await settle()
  assert.equal(first.store.snapshot().account, 'failed')
  first.store.save({ name: 'Luna' }); await settle()
  host.down = false
  const again = device(first.disk.text)
  again.store.connect('ana', host.calls); await settle(); await settle()
  assert.equal(host.account.name, 'Luna'); assert.equal(again.store.snapshot().name, 'Luna')
  assert.equal(again.store.snapshot().personality, 'Theirs', 'what was not touched comes from the account')
  assert.deepEqual(host.sent, [{ name: 'Luna' }]); assert.doesNotMatch(again.disk.text!, /unsent/)
})

test('a read that began before a change does not undo it', async () => {
  const host = server({ name: 'Old' }), { store } = device()
  store.connect('ana', host.calls); await settle()
  host.held = true
  const read = store.load(); store.save({ name: 'New' })
  host.release(); await read; await settle()
  assert.equal(store.snapshot().name, 'New'); assert.equal(host.account.name, 'New')
  store.save({ name: 'A' }); store.save({ name: 'B' }); store.save({ name: 'C' }); await settle()
  assert.equal(host.account.name, 'C'); assert.equal(host.sent.at(-1)!.name, 'C')
})

test('another account on the same device starts with its own', async () => {
  const ana = server(), ben = server(), { store, disk } = device()
  const leave = store.connect('ana', ana.calls); await settle()
  store.save({ name: 'Luna', look: rose, introduced: true }); await settle()
  leave(); assert.equal(store.snapshot().name, 'Luna', 'the sign-in page still shows it')
  store.connect('ben', ben.calls)
  assert.equal(store.snapshot().name, ''); await settle()
  assert.deepEqual([store.snapshot().look, store.snapshot().introduced, ben.sent.length], [CHIEF, false, 0])
  assert.match(disk.text!, /"account":"ben"/)
})

test('a look from before accounts kept it moves to the first account, unless that has one', async () => {
  const old = '{"look":"bit:square.dot.sort.rose","shifts":false}', host = server(), { store } = device(old)
  store.connect('ana', host.calls); await settle(); await settle()
  assert.deepEqual([host.account.look, host.account.shifts], ['bit:square.dot.sort.rose', false])
  const other = server({ look: 'bit:star.dot.sort.sky' }), second = device(old)
  second.store.connect('ben', other.calls); await settle()
  assert.equal(second.store.snapshot().look.body, 'star'); assert.equal(other.sent.length, 0)
})

test('the stored greeting uses the chosen name, and stays the same object', () => {
  const messages = [textMessage('w', 'Hi, I\'m Kami, your assistant. Kami!', 'assistant'), textMessage('u', 'Hello Kami', 'user')]
  assert.equal(greetedBy(messages, 'Kami'), messages)
  const named = greetedBy(messages, '$& Luna')
  assert.equal((named[0].blocks[0] as { text: string }).text, 'Hi, I\'m $& Luna, your assistant. Kami!')
  assert.equal(named[1], messages[1]); assert.equal(greetedBy(messages, '$& Luna')[0], named[0])
  const short = greetedBy([...messages, messages[1]], 'Luna', 'Hi, I\'m Luna!')
  assert.equal((short[0].blocks[0] as { text: string }).text, 'Hi, I\'m Luna!', 'an older, longer greeting gives way')
  assert.equal(short[1], messages[1]); assert.equal(greetedBy(messages, 'Luna', 'Hi, I\'m Luna!')[0], short[0])
  const merged = [{ ...messages[0], blocks: [...messages[0].blocks, { id: 'n', type: 'text' as const, text: 'Kami has news' }] }]
  assert.equal(greetedBy(merged, 'Luna', 'Hi!')[0].blocks[1], merged[0].blocks[1], 'what was said after it stays')
  const reply = [{ ...textMessage('a', 'I am Kami', 'assistant'), turn: 1 }]
  assert.equal(greetedBy(reply, 'Luna'), reply, 'only the greeting, never a reply')
  assert.equal(greetedBy(reply, 'Luna', 'Hi!'), reply)
})

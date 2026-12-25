import assert from 'node:assert/strict'
import { test } from 'node:test'
import { applySessionEvent, emptyTranscript, textMessage } from '../src/chat/transcript.ts'
import { Actor, BODIES, CAST, COLOURS, STATES, decode, encode, makeBot, morph, sample, shapeOf, type Character } from '../src/bots/bits.ts'
import { CHIEF, bodyIds, chiefState, bodyNames, colourIds, colourNames, readChief, surprise, tidyName, tipNames, verbNames } from '../src/bots/looks.ts'
import { crew, goals, mannerOf, manners, mannerText, steps } from '../src/onboarding/steps.ts'
import { dictionaries, translate } from '../src/i18n/translate.ts'

const outline = (actor: Actor, t: number) => actor.frame(t).layers.find(layer => layer.d.length > 1000 && layer.fill !== 'bit' && layer.fill !== 'none')!.d.match(/-?\d+(\.\d+)?/g)!.map(Number)
const jump = (a: number[], b: number[]) => Math.max(...a.map((value, i) => Math.abs(value - b[i])))

test('the chief of staff is a square bot by default and keeps what the user chose', () => {
  assert.equal(CHIEF.body, 'square')
  const radii = BODIES.square
  assert.ok(Math.abs(radii[0] - radii[18]) < 1e-9, 'as wide as it is tall')
  assert.deepEqual(readChief(null), { look: CHIEF, shifts: true, name: '' })
  assert.deepEqual(readChief('{"look":"bit:star.dot.sort.rose","shifts":false,"name":"Luna"}'), { look: { ...CHIEF, body: 'star', colour: 'rose' }, shifts: false, name: 'Luna' })
  for (const damaged of ['', 'orange-cat', 'null', '[]', '{"look":"bit:none.dot.sort.sky"}']) assert.deepEqual(readChief(damaged).look, CHIEF)
})

test('designed looks are all different, and unreadable ones are ignored', () => {
  assert.equal(new Set(Object.values(CAST).map(bot => bot.body)).size, Object.keys(CAST).length)
  for (const value of ['bit:', 'bit:toString.dot.type.sky', 'bit:block.dot.type.sky.extra', undefined, 4]) assert.equal(decode(value), undefined)
})

test('every shape draws in every state, and any shape morphs into any other', () => {
  assert.deepEqual([...bodyIds].sort(), Object.keys(BODIES).sort())
  assert.deepEqual([...colourIds].sort(), Object.keys(COLOURS).sort())
  for (const body of bodyIds) for (const state of STATES) for (const t of [0, .4, 1.9]) {
    for (const layer of sample({ ...CHIEF, body }, t, { state, since: 0 }).layers) assert.doesNotMatch(layer.d + (layer.transform ?? ''), /NaN|undefined|Infinity/)
  }
  for (const from of bodyIds) for (const to of bodyIds) {
    const a = shapeOf({ ...CHIEF, body: from }), b = shapeOf({ ...CHIEF, body: to, colour: 'rose' })
    const middle = morph(a, b, .5)
    assert.ok(middle.r.every(radius => radius > .3 && radius < 2), from + ' to ' + to)
    assert.match(middle.fill, /^#[0-9a-f]{6}$/)
    assert.equal(morph(a, b, 1), b)
    assert.ok(jump(morph(a, b, 0).r, a.r) < 1e-9)
  }
})

test('a new look flows into place, also when it interrupts another change', () => {
  const actor = new Actor(CHIEF, 'thinking')
  let before = outline(actor, 5)
  const step = (t: number) => { const next = outline(actor, t), size = jump(before, next); before = next; return size }
  actor.bot = { ...CHIEF, body: 'star' }
  let largest = 0
  for (let t = 5.01; t < 5.3; t += .01) largest = Math.max(largest, step(t))
  actor.bot = { ...CHIEF, body: 'heart' }
  for (let t = 5.3; t < 7; t += .01) largest = Math.max(largest, step(t))
  assert.ok(largest < 3, 'largest step ' + largest)
  const settled = new Actor({ ...CHIEF, body: 'heart' }, 'thinking')
  assert.ok(jump(outline(actor, 7), outline(settled, 7)) < .01)
})

test('the chief takes other shapes while working and its own again afterwards', () => {
  const rest = (shifts: boolean, state: 'working' | 'idle', t: number) => {
    const actor = new Actor(CHIEF, 'idle', shifts)
    actor.set('working', 1)
    for (let at = 1; at < 13; at += .1) actor.frame(at)
    actor.set(state, 13)
    for (let at = 13; at < t; at += .1) actor.frame(at)
    const plain = new Actor(CHIEF, 'idle')
    plain.set('working', 1); plain.frame(1); plain.set(state, 13); plain.frame(13)
    return jump(outline(actor, t), outline(plain, t))
  }
  assert.ok(rest(true, 'working', 13.5) > 2, 'another shape while working')
  assert.ok(rest(false, 'working', 13.5) < .01, 'unless the user turned it off')
  assert.ok(rest(true, 'idle', 16) < .01, 'its own shape at rest')
})

test('done celebrates once, then rests; a still bot never moves', () => {
  const actor = new Actor(CHIEF, 'working')
  actor.set('done', 1); const party = JSON.stringify(actor.frame(1.5))
  actor.frame(4); actor.set('done', 5)
  const once = new Actor(CHIEF, 'working')
  once.set('done', 1); once.frame(1.5); once.frame(4)
  assert.equal(JSON.stringify(actor.frame(8)), JSON.stringify(once.frame(8)))
  const idle = new Actor(CHIEF, 'idle')
  assert.notEqual(party, JSON.stringify(idle.frame(1.5)))
  assert.equal(JSON.stringify(idle.frame(1, { still: true })), JSON.stringify(idle.frame(9, { still: true })))
})

test('the chief thinks until content arrives, works, and asks while a question is open', () => {
  const state = emptyTranscript()
  state.messages.push({ ...textMessage('old', 'Earlier reply', 'assistant'), turn: 1 })
  assert.equal(chiefState(state), 'idle')
  assert.equal(chiefState(state, true), 'thinking')
  state.activeTurn = 2
  state.messages.push({ ...textMessage('empty', '', 'assistant'), turn: 2 })
  assert.equal(chiefState(state), 'thinking')
  state.draft = { attemptId: 'a', revision: 0, turn: 2, step: 0, startedAfterSeq: 0, nextIndex: 1, texts: { 0: 'H' } }
  assert.equal(chiefState(state), 'working')
  state.draft = null
  assert.equal(chiefState(state, false, true), 'working')
  state.questions.push({ callId: 'question', turn: 2, step: 1, questions: [] })
  assert.equal(chiefState(state, false, true), 'waiting')
})

test('looks for new bots follow the job, stay the same for one id and leave the chief its colour', () => {
  for (let i = 0; i < 300; i++) assert.notEqual(makeBot('Assistant', 'id' + i).colour, CHIEF.colour)
  assert.deepEqual(makeBot('Finance assistant', 'x'), makeBot('Finance assistant', 'x'))
  assert.equal(makeBot('Finance assistant').verb, 'stamp')
})

test('only a turn that completed counts as done', () => {
  const end = (kind: string) => applySessionEvent({ ...emptyTranscript(), activeTurn: 3 }, { seq: 1, time: 1, type: 'turn/end', data: { turn: 3, reason: { kind } } } as unknown as Parameters<typeof applySessionEvent>[1])
  assert.deepEqual(end('completed').completedTurns, [3])
  for (const kind of ['aborted', 'interrupted', 'error']) { assert.equal(end(kind).activeTurn, null); assert.equal(end(kind).completedTurns, undefined) }
})

test('the introduction uses real looks and has words in every language', () => {
  assert.equal(new Set(steps.map(step => step.as?.body).filter(Boolean)).size, 4)
  for (const step of steps) if (step.as) assert.ok(decode(encode({ ...CHIEF, ...step.as })), step.id)
  for (const id of crew) assert.ok(CAST[id], id)
  const words = [...steps.flatMap(step => [step.title, step.text, ...step.cards?.flatMap(card => [card.title, card.detail]) ?? []]), ...goals.flatMap(goal => [goal.label, goal.prompt]), ...manners.flatMap(manner => [manner.label, manner.sample, manner.text]),
    ...Object.values(tipNames), ...Object.values(verbNames), ...Object.values(colourNames), ...Object.values(bodyNames)].filter(word => word !== undefined && word !== '') as string[]
  for (const word of words) for (const [id, dictionary] of Object.entries(dictionaries)) assert.ok(id === 'en' || dictionary[word], id + ': ' + word)
})

test('a surprise is always a valid look with another shape and colour', () => {
  let look = CHIEF
  for (let i = 0; i < 200; i++) { const next = surprise(look); assert.notEqual(next.body, look.body); assert.notEqual(next.colour, look.colour); assert.ok(decode(encode(next))); look = next }
})

test('a new activity eases out of the old one', () => {
  const actor = new Actor({ ...CHIEF, verb: 'scribble' }, 'working'); actor.begin(0)
  const at = (t: number) => JSON.stringify(actor.frame(t, {}).layers), before = at(2)
  actor.bot = { ...CHIEF, verb: 'orbit' }
  assert.equal(at(2), before, 'nothing jumps when the activity changes'); assert.notEqual(at(3), before)
})

test('the user names it: one line, not too long, and Kami is no name of its own', () => {
  assert.equal(tidyName('  Lu\n na '), 'Lu na')
  assert.equal(tidyName(' Kami '), '')
  assert.equal([...tidyName('🦊'.repeat(60))].length, 40)
})

test('a way to talk is recognised by its text in the language of the app', () => {
  for (const language of ['en', 'de', 'ja'] as const) {
    const t = (key: string) => translate(language, key)
    for (const manner of manners) assert.equal(mannerOf(mannerText(manner, t), t), manner)
    assert.equal(mannerOf('Talk like a pirate.', t), undefined)
  }
})

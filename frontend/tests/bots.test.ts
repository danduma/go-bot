import assert from 'node:assert/strict'
import fs from 'node:fs'
import { test } from 'node:test'
import { applySessionEvent, emptyTranscript, textMessage } from '../src/chat/transcript.ts'
import { Actor, BODIES, CAST, COLOURS, STATES, decode, encode, makeBot, morph, sample, shapeOf, type Character } from '../src/bots/bits.ts'
import { CHIEF, bodyIds, botLook, botState, chiefState, bodyNames, colourIds, colourNames, defaultLook, distinctLooks, keepLook, readChief, surprise, tipNames, verbNames, writeChief } from '../src/bots/looks.ts'
import { crew, goals, steps } from '../src/onboarding/steps.ts'
import { dictionaries } from '../src/i18n/translate.ts'
import type { Run } from '../src/team/types.ts'

const run = (botId: string, status: string) => ({ id: botId + status, botId, conversationId: 'c', status, triggers: [], cancelRequested: false }) as Run
const outline = (actor: Actor, t: number) => actor.frame(t).layers.find(layer => layer.d.length > 1000 && layer.fill !== 'bit' && layer.fill !== 'none')!.d.match(/-?\d+(\.\d+)?/g)!.map(Number)
const jump = (a: number[], b: number[]) => Math.max(...a.map((value, i) => Math.abs(value - b[i])))

test('the chief of staff is a square bot by default and keeps what the user chose', () => {
  assert.equal(CHIEF.body, 'square')
  const radii = BODIES.square
  assert.ok(Math.abs(radii[0] - radii[18]) < 1e-9, 'as wide as it is tall')
  assert.deepEqual(readChief(null), { look: CHIEF, shifts: true })
  const chosen = { look: { ...CHIEF, body: 'star', colour: 'rose' } as Character, shifts: false }
  assert.deepEqual(readChief(writeChief(chosen)), chosen)
  for (const damaged of ['', 'orange-cat', 'null', '[]', '{"look":"bit:none.dot.sort.sky"}']) assert.deepEqual(readChief(damaged).look, CHIEF)
})

test('every built-in definition has its own designed look', () => {
  const files = fs.readdirSync(new URL('../../internal/team/definitions/builtin/bots/', import.meta.url)).map(name => name.replace('.json', '')).sort()
  assert.deepEqual(files, Object.keys(CAST).sort())
  assert.equal(new Set(Object.values(CAST).map(bot => bot.body)).size, files.length)
  assert.equal(botLook({ id: 'builtin:coder' }).body, 'block')
  assert.equal(botLook({ id: 'some-instance', originDefinitionId: 'builtin:analyst' }).body, 'hex')
})

test('a chosen look wins, is stored in avatarId and invalid values fall back', () => {
  const bot = { id: 'b1', title: 'Backend engineer', avatarId: 'bit:cloud.dot.stack.rose' }
  assert.equal(botLook(bot).body, 'cloud')
  assert.deepEqual(botLook({ ...bot, avatarId: 'orange-cat' }), defaultLook(bot))
  assert.equal(keepLook(bot).avatarId, bot.avatarId)
  const copy = keepLook({ id: 'b2', title: 'Travel planner' })
  assert.equal(encode(botLook({ ...copy, id: 'another' })), encode(botLook({ id: 'b2', title: 'Travel planner' })))
  assert.ok(copy.avatarId!.length <= 160)
  for (const value of ['bit:', 'bit:toString.dot.type.sky', 'bit:block.dot.type.sky.extra', undefined, 4]) assert.equal(decode(value), undefined)
})

test('copies of one bot in a team stay distinguishable', () => {
  const looks = distinctLooks(Array.from({ length: 4 }, () => ({ id: 'builtin:coder' }))).map(bot => bot.avatarId)
  assert.equal(new Set(looks).size, 4)
  assert.equal(looks[0], encode(CAST.coder))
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

test('member states follow their latest attempts', () => {
  assert.equal(botState('a', []), 'idle')
  assert.equal(botState('a', [run('a', 'failed'), run('a', 'running')]), 'working')
  assert.equal(botState('a', [run('a', 'running'), run('a', 'waiting_input')]), 'waiting')
  assert.equal(botState('a', [run('a', 'failed'), run('a', 'completed'), run('b', 'running')]), 'done')
  assert.equal(botState('a', [run('a', 'cancelled')]), 'idle')
  assert.equal(botState('a', [{ ...run('a', 'running'), supersededBy: 'x' }]), 'idle')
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
  assert.equal(end('completed').completedTurn, 3)
  for (const kind of ['aborted', 'interrupted', 'error']) { assert.equal(end(kind).activeTurn, null); assert.equal(end(kind).completedTurn, undefined) }
})

test('the introduction uses real looks and has words in every language', () => {
  assert.equal(new Set(steps.map(step => step.as?.body).filter(Boolean)).size, 4)
  for (const step of steps) if (step.as) assert.ok(decode(encode({ ...CHIEF, ...step.as })), step.id)
  for (const id of crew) assert.ok(CAST[id], id)
  const words = [...steps.flatMap(step => [step.title, step.text, ...step.cards?.flatMap(card => [card.title, card.detail]) ?? []]), ...goals.flatMap(goal => [goal.label, goal.prompt]),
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

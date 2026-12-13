import test from 'node:test'
import assert from 'node:assert/strict'
import { actorState, connectionPath, connectionPoint, transferPoint, flowLayout } from '../src/team/flow.ts'
import type { Run, TeamFlow } from '../src/team/types.ts'

const run = (status: string, botId = 'a'): Run => ({ id: status, status, botId, conversationId: 'group', triggers: [], cancelRequested: false })
const question: TeamFlow = { id: 'q', conversationId: 'group', from: 'a', to: 'coordinator', kind: 'ask', state: 'applied', questionState: 'pending', at: '2026-12-11T08:00:00Z' }

test('flow nodes distinguish ongoing execution, queued input, unanswered questions and failures', () => {
  assert.equal(actorState('a', [run('running')], []), 'working')
  assert.equal(actorState('a', [run('queued')], []), 'queued')
  assert.equal(actorState('a', [run('completed')], [question]), 'waiting')
  assert.equal(actorState('a', [run('completed')], [{ ...question, questionState: 'answered' }]), 'ready')
  assert.equal(actorState('a', [run('waiting_input')], []), 'waiting')
  assert.equal(actorState('a', [run('failed')], []), 'attention')
  assert.equal(actorState('a', [run('failed'), run('completed')], []), 'ready')
  assert.equal(actorState('a', [{ ...run('running'), supersededBy: 'new' }], []), 'ready')
  assert.equal(actorState('b', [run('running')], [question]), 'ready')
})

test('horizontal map keeps me and the room left of a vertical agent column', () => {
  for (const count of [0, 1, 2, 3, 8, 9, 32]) {
    const members = Array.from({ length: count }, (_, i) => 'bot-' + i)
    const { nodes, height } = flowLayout(members)
    assert.equal(nodes.length, count + 3)
    assert.equal(new Set(nodes.map(node => node.id)).size, count + 3)
    const user = nodes.find(node => node.id === 'user')!, room = nodes.find(node => node.id === 'room')!
    const actors = nodes.filter(node => !['user', 'room'].includes(node.id))
    assert(user.x < room.x && actors.every(node => node.x > room.x))
    assert.equal(user.y, room.y)
    assert(room.y < 400, 'room remains visible on initial scroll with many members')
    assert.equal(actors[0].id, 'coordinator')
    assert(actors.every(node => node.x === actors[0].x))
    assert(actors.slice(1).every((node, index) => node.y - actors[index].y >= 80))
    for (const node of nodes) {
      assert(node.x - node.radius >= 0 && node.x + node.radius <= 320)
      assert(node.y - node.radius >= 0 && node.y + node.radius + 30 <= height)
    }
  }
})

test('each actor has one fixed room spoke whose endpoints support either traffic direction', () => {
  const { nodes } = flowLayout(['a', 'b'])
  const room = nodes.find(node => node.id === 'room')!
  const actors = nodes.filter(node => node !== room)
  for (const actor of actors) {
    const values = connectionPath(room, actor).match(/-?\d+(?:\.\d+)?/g)!.map(Number)
    const direction = Math.sign(actor.x - room.x)
    assert.equal(values.length, 8)
    assert.deepEqual(values.slice(0, 2), [room.x + direction * room.radius, room.y])
    assert.deepEqual(values.slice(-2), [actor.x - direction * actor.radius, actor.y])
  }
  assert.equal(new Set(actors.map(actor => connectionPath(room, actor))).size, actors.length)
})


test('native dots sample the visible SVG curve and reverse the sender spoke', () => {
  const { nodes } = flowLayout(['a', 'b'])
  const room = nodes.find(node => node.id === 'room')!
  const actors = nodes.filter(node => node !== room)
  for (const from of actors) for (const to of actors) {
    if (from === to) continue
    const start = transferPoint(room, from, to, 0), end = transferPoint(room, from, to, 1)
    const senderEnd = connectionPoint(room, from, 1), recipientEnd = connectionPoint(room, to, 1)
    assert.deepEqual([start.x,start.y],[senderEnd.x,senderEnd.y])
    assert.deepEqual([end.x,end.y],[recipientEnd.x,recipientEnd.y])
    for (const progress of [.1,.25,.45,.5,.75,.9]) {
      const actor = progress < .5 ? from : to
      const curve = connectionPath(room, actor).match(/-?\d+(?:\.\d+)?/g)!.map(Number)
      const t = progress < .5 ? 1-progress*2 : progress*2-1, u = 1-t
      const expected = [u**3*curve[0]+3*u*u*t*curve[2]+3*u*t*t*curve[4]+t**3*curve[6],u**3*curve[1]+3*u*u*t*curve[3]+3*u*t*t*curve[5]+t**3*curve[7]]
      const actual=transferPoint(room,from,to,progress)
      assert(Math.abs(actual.x-expected[0])<1e-8&&Math.abs(actual.y-expected[1])<1e-8)
      assert(Number.isFinite(actual.angle))
    }
  }
})

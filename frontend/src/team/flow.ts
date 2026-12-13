import { terminal, type Run, type TeamFlow } from './types.ts'

export type FlowNode = { id: string; x: number; y: number; radius: number }
export type ActorState = 'ready' | 'working' | 'queued' | 'waiting' | 'attention'
export const flowKinds = { input: 'Message', send: 'Send', ask: 'Question', reply: 'Reply', post: 'Public reply', handoff: 'Handoff', status: 'Execution status' }
export const actorStates: Record<ActorState, string> = { ready: 'Ready', working: 'Working', queued: 'Queued', waiting: 'Waiting for reply', attention: 'Needs attention' }

// The room is a visual junction only. Flow.from/to still identify the actual
// sender and recipient; nothing here changes message delivery or routing.
export function flowLayout(ids: string[]) {
  const actors = ['coordinator', ...ids]
  const height = Math.max(240, (actors.length - 1) * 88 + 112), center = Math.min(height, 400) / 2
  const nodes: FlowNode[] = [
    { id: 'user', x: 32, y: center, radius: 19 },
    { id: 'room', x: 126, y: center, radius: 26 },
    ...actors.map((id, index) => ({ id, x: 252, y: height / 2 + (index - (actors.length - 1) / 2) * 88, radius: 19 })),
  ]
  return { nodes, height }
}

// One stable spoke per actor, oriented from the room to that actor. Traffic
// references this exact SVG path and reverses its progress for incoming mail.
function connectionGeometry(room: FlowNode, actor: FlowNode) {
  const direction = Math.sign(actor.x - room.x)
  const start = { x: room.x + direction * room.radius, y: room.y }
  const end = { x: actor.x - direction * actor.radius, y: actor.y }
  return { start, end, middle: (start.x + end.x) / 2 }
}

export function connectionPath(room: FlowNode, actor: FlowNode) {
  const { start, end, middle } = connectionGeometry(room, actor)
  return `M ${start.x} ${start.y} C ${middle} ${start.y} ${middle} ${end.y} ${end.x} ${end.y}`
}

// Native animations sample the same cubic used by the visible SVG spoke.
export function connectionPoint(room: FlowNode, actor: FlowNode, progress: number) {
  const { start, end, middle } = connectionGeometry(room, actor)
  const t = Math.max(0, Math.min(1, progress)), u = 1 - t
  const x = u ** 3 * start.x + 3 * u ** 2 * t * middle + 3 * u * t ** 2 * middle + t ** 3 * end.x
  const y = u ** 3 * start.y + 3 * u ** 2 * t * start.y + 3 * u * t ** 2 * end.y + t ** 3 * end.y
  const dx = 3 * u ** 2 * (middle - start.x) + 3 * t ** 2 * (end.x - middle)
  const dy = 6 * u * t * (end.y - start.y)
  return { x, y, angle: Math.atan2(dy, dx) * 180 / Math.PI }
}

export function transferPoint(room: FlowNode, from: FlowNode, to: FlowNode, progress: number) {
  const t = Math.max(0, Math.min(1, progress)), incoming = t < .5
  const point = connectionPoint(room, incoming ? from : to, incoming ? 1 - t * 2 : t * 2 - 1)
  return { ...point, angle: point.angle + (incoming ? 180 : 0) }
}

export function actorState(id: string, runs: Run[], flow: TeamFlow[]): ActorState {
  const own = runs.filter(run => run.botId === id && !run.supersededBy), active = own.filter(run => !terminal(run))
  if (active.some(run => ['preparing', 'submitting', 'admitted', 'running'].includes(run.status))) return 'working'
  if (active.some(run => run.status === 'waiting_input')) return 'waiting'
  if (active.some(run => ['blocked', 'unknown'].includes(run.status)) || own.at(-1)?.status === 'failed') return 'attention'
  if (active.some(run => run.status === 'queued')) return 'queued'
  if (flow.some(item => item.from === id && item.kind === 'ask' && item.questionState === 'pending')) return 'waiting'
  return 'ready'
}

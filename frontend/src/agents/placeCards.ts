import type { Message, Transcript } from '../chat/transcript.ts'

type Made = { id: string; createdAt?: string }

/** Finds the place of cards for things that a tool made. The history does not say which call made
 *  what, but the Host's clock does: a task is made while the call that starts it is running.
 *  `last` are those that no loaded reply made. */
export function placeCards(items: readonly Made[], replies: readonly Message[], results: Transcript['toolResults'], activeTurn: number | null, tool?: string) {
  const after = new Map<string, string[]>(), last: string[] = []
  if (!items.length) return { after, last }
  const calls = replies.flatMap(message => message.role !== 'assistant' ? [] : message.blocks.flatMap(block => {
    const result = block.type === 'tool' && (!tool || block.name === tool) ? results[block.callId] : undefined
    if (result?.startedAt === undefined) return []
    // Without an end the call is still running, or its turn broke off.
    return [{ message: message.id, from: result.startedAt, to: result.endedAt ?? (message.turn === activeTurn ? Infinity : result.startedAt) }]
  }))
  for (const { id, createdAt } of items) {
    const at = Date.parse(createdAt ?? ''), call = calls.find(({ from, to }) => at >= from && at <= to)
    if (!call) last.push(id)
    else if (after.has(call.message)) after.get(call.message)!.push(id)
    else after.set(call.message, [id])
  }
  return { after, last }
}

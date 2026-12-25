import { splitReplies } from './replies.ts'
import type { Transcript } from './transcript.ts'

/** An emoji for the typing bubble, sent by the Host as `chat.sign`. It belongs to one message,
 *  or to one call of a tool, so it can arrive before, after or long after what it is about. */
export type Sign = { messageId: string; emoji: string } | { callId: string; emoji: string }
export type ShownSign = { emoji: string; tool: boolean }

const kept = 20 // Enough for the tools of one step. Older ones are never looked up again.
/** The newest comes first. */
export const addSign = (signs: Sign[] | undefined, sign: Sign) => [sign, ...signs ?? []].slice(0, kept)

/** The emoji that takes the place of the dots, if any. `pending` is a message sent from this
 *  device that the chat does not have yet. */
export function currentSign(state: Transcript, pending?: string): ShownSign | undefined {
  const { activeTurn: turn, messages, signs } = state
  if (!signs?.length) return
  const asked = turn === null ? -1 : messages.map(message => message.role === 'user' && message.turn === turn).lastIndexOf(true)
  if (turn !== null) {
    const calls = messages.flatMap(message => message.turn === turn
      ? message.blocks.flatMap(block => block.type === 'tool' ? [block.callId] : []) : [])
    const running = calls.filter(call => state.toolResults[call] && !state.toolResults[call].status)
      .flatMap(call => signs.find(sign => 'callId' in sign && sign.callId === call) ?? [])
    if (running.length) return { emoji: running.at(-1)!.emoji, tool: true }
    const written = [
      ...messages.slice(asked + 1).flatMap(message => message.role === 'assistant' && message.turn === turn
        ? message.blocks.flatMap(block => block.type === 'text' ? [block.text] : []) : []),
      ...state.draft?.turn === turn ? Object.values(state.draft.texts) : [],
    ]
    if (written.some(text => splitReplies(text).text.trim())) return
  }
  const id = asked < 0 ? pending : messages[asked].id
  const sign = id && signs.find(sign => 'messageId' in sign && sign.messageId === id)
  return sign ? { emoji: sign.emoji, tool: false } : undefined
}

/** Whether a message sent from this device still waits for its turn to start. It can already be in the
 *  queue of the Host then, which nobody sees while no turn runs. */
export function awaited(state: Transcript, id: string | undefined) {
  return Boolean(id) && state.activeTurn === null && !state.messages.some(message => message.id === id)
}

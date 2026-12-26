import { splitReplies } from './replies.ts'
import { messageKey } from './textPlayback.ts'
import { messageText, type Message, type Transcript } from './transcript.ts'
import type { TranscriptCache } from './transcriptCache.ts'

/** The earlier message that a message answers. The Host keeps its text, because it can be on a page that is not loaded. */
export type MessageQuote = { messageId: string; role: 'user' | 'assistant'; text: string }
/** The message in a topic that a line in the main chat is about. The Host sets it. */
export type MessageLink = { topic: string; title: string; sessionId: string; messageId?: string; seq: number }
/** The later message in the same chat that corrects an answer or adds to it. */
export type MessageUpdate = { messageId: string; seq: number }
/** Everything drawn on one message: the owner's emoji, Kami's, the offered answer that was picked, its link, and its correction. */
export type ChatMark = { user?: string; kami?: string; choice?: string; link?: MessageLink; updated?: MessageUpdate }
export type ChatMarks = Readonly<Record<string, ChatMark>>

export const quickReactions = ['❤️', '😂', '🎉', '👍', '😮', '😢']

/** The Host's ID for each bubble, by the ID it is drawn with. An answer of several steps is
 *  one bubble, named by its first step, also when that step has nothing to draw. */
export function messagePlaces(messages: Message[]) {
  const places = new Map<string, string>()
  let previous: Message | undefined, bubble = ''
  for (const message of messages) {
    if (message.role !== 'assistant' || previous?.role !== 'assistant' || previous.turn !== message.turn) bubble = message.id
    if (message.role !== 'notice') places.set(message.role === 'assistant' ? messageKey(message) : message.id, bubble)
    previous = message
  }
  return places
}

/** Older marks come first. An empty mark stays, so that an older page cannot bring back what was removed. */
export const mergeMarks = (older: ChatMarks | undefined, newer: ChatMarks | undefined) => older && newer ? { ...older, ...newer } : newer ?? older

/** Shows a reaction at once. The same emoji again takes it back. */
export async function toggleReaction(cache: TranscriptCache, chat: string, messageId: string, emoji: string, save: (emoji: string) => Promise<unknown>) {
  const current = () => cache.get(chat)?.transcript.marks?.[messageId]?.user
  const before = current(), next = before === emoji ? undefined : emoji
  cache.mark(chat, messageId, { user: next })
  try { await save(next ?? '') } catch (error) {
    if (current() === next) cache.mark(chat, messageId, { user: before })
    throw error
  }
}

export type OfferedReplies = { options: string[]; chosen?: string }
// The same message and choice give back the same object, so that its row can skip rendering.
const known = new WeakMap<Message, OfferedReplies>()
function offerOf(message: Message, picked: string) {
  const last = known.get(message), options = last?.options ?? splitReplies(messageText(message)).replies
  const chosen = options.includes(picked) ? picked : undefined
  if (last && last.chosen === chosen) return last
  const offer = { options, chosen }
  known.set(message, offer)
  return offer
}

/** The one-tap answers to draw below each reply: those of the last one while the chat is `open`
 *  for an answer, and those that were answered. An offer that was passed by goes away. */
export function offeredReplies(replies: Message[], places: ReadonlyMap<string, string>, marks: Transcript['marks'], open: boolean) {
  const offers = new Map<string, OfferedReplies>()
  replies.forEach((reply, index) => {
    if (reply.role !== 'assistant' || reply.streaming) return
    const next = replies[index + 1]
    // The Host counts the next message the same way. This shows it before the Host has answered.
    const said = next?.role === 'user' && !next.replyTo ? messageText(next).trim() : ''
    const offer = offerOf(reply, marks?.[places.get(reply.id) ?? '']?.choice ?? said)
    if (offer.options.length && (offer.chosen !== undefined || open && !next)) offers.set(reply.id, offer)
  })
  return offers
}

const visibleTexts = (message: Message) => message.blocks.flatMap(block => {
  const text = block.type !== 'text' ? '' : message.role === 'assistant' ? splitReplies(block.text).text : block.text
  return text.trim() ? [text.trim()] : []
})
export const copiedText = (message: Message) => visibleTexts(message).join('\n')

const quoted = 500 // What the Host keeps.
/** Of an answer in several steps the last text is quoted, which is the answer itself. */
export function quoteOf(message: Message, messageId: string): MessageQuote {
  const text = [...(message.role === 'assistant' ? visibleTexts(message).at(-1) ?? '' : copiedText(message))]
  return { messageId, role: message.role === 'assistant' ? 'assistant' : 'user', text: text.length > quoted ? text.slice(0, quoted).join('') + '…' : text.join('') }
}

/** The query of a new message. `fromCard` marks words that Kami offered. The owner did not type
 *  them, so the Host never takes them as an approval. */
export function sendQuery(messageId: string, fromCard = false, replyTo?: string) {
  return '?id=' + messageId + (fromCard ? '&from=card' : '') + (replyTo ? '&replyTo=' + encodeURIComponent(replyTo) : '')
}

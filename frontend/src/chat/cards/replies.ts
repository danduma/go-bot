import type { CardDay, CardEvent, ChatCard, ChoiceCard, EventReply } from './card.ts'
import { messageText, type Message, type QueueItem, type Transcript } from '../transcript.ts'

type Translate = (text: string, values?: Record<string, string | number>) => string

/** What a choice says in the chat. One label a line, because a label can contain a comma. */
export const choiceText = (labels: string[]) => labels.join('\n')

/** The options a message chose, if it is an answer to this card. */
export function chosenLabels(card: ChoiceCard, text: string) {
  const labels = text.split('\n').map(label => label.trim())
  if (!card.multiple && labels.length !== 1 || new Set(labels).size !== labels.length) return
  return labels.every(label => card.options.some(option => option.label === label)) ? labels : undefined
}

// Card dates and times have no zone, so they are formatted as they are.
const asUTC = (date: string, time = '00:00') => new Date(date + 'T' + time.padStart(5, '0') + ':00Z')
export const dayLabel = (date: string, language: string) =>
  asUTC(date).toLocaleDateString(language, { timeZone: 'UTC', weekday: 'long', day: 'numeric', month: 'long' })
export function eventTime(day: CardDay, event: CardEvent, t: Translate, language: string) {
  const clock = (time: string) => asUTC(day.date, time).toLocaleTimeString(language, { timeZone: 'UTC', hour: 'numeric', minute: '2-digit' })
  return event.start ? [event.start, event.end].filter(time => time !== undefined).map(clock).join(' – ') : t('All day')
}

const replyTexts: Record<EventReply, string> = {
  accept: 'Accept “{title}” on {when}.', decline: 'Decline “{title}” on {when}.', remove: 'Remove “{title}” on {when}.',
}
/** The message a button on an event sends. Kami then does it, and asks first where the change needs approval. */
export function eventReply(reply: EventReply, day: CardDay, event: CardEvent, t: Translate, language: string) {
  const when = dayLabel(day.date, language) + (event.start ? ', ' + eventTime(day, event, t, language) : '')
  return t(replyTexts[reply], { title: event.title, when })
}

function answers(card: ChatCard, text: string, t: Translate, language: string) {
  if (card.component === 'Choice') return chosenLabels(card, text) !== undefined
  return card.component === 'Days' && card.days.some(day => day.events.some(event =>
    event.replies.some(reply => eventReply(reply, day, event, t, language) === text)))
}

/** The messages that answered each card, by its tool call, oldest first. The chat itself is
 *  the only record of a choice, so it stays chosen after a restart and on every device. */
export function cardReplies(messages: Message[], queue: QueueItem[], results: Transcript['toolResults'], t: Translate, language: string) {
  const cards: { callId: string; card: ChatCard }[] = [], replies = new Map<string, string[]>()
  for (const message of [...messages, ...queue]) {
    if ('role' in message && message.role !== 'user') {
      for (const block of message.blocks) {
        const card = block.type === 'tool' && block.name === 'show_card' && results[block.callId]?.card
        if (card) cards.push({ callId: block.callId, card })
      }
    } else if (cards.length) {
      const text = messageText(message).trim()
      const answered = cards.filter(({ card }) => answers(card, text, t, language)).at(-1)
      if (answered) replies.set(answered.callId, [...replies.get(answered.callId) ?? [], text])
    }
  }
  return replies
}

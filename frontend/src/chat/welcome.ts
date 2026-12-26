import type { Message } from './transcript.ts'

/** Only the greeting stands outside a turn at the start of the main chat. A reply never does. */
export const isGreeting = (message?: Message) => message?.role === 'assistant' && message.turn === undefined &&
  message.blocks.some(block => block.type === 'text' && block.text.includes('Kami'))

const named = new WeakMap<Message, { key: string; message: Message }>()
/** The main chat begins with a stored greeting that says "Kami". Shows it with the
 *  name the user chose, or in the words of `greeting`, which takes the place of what an
 *  older Host stored. The same greeting and name give back the same object. */
export function greetedBy(messages: Message[], name: string, greeting?: string): Message[] {
  const [first, ...rest] = messages
  if (!isGreeting(first) || (name === 'Kami' && !greeting)) return messages
  const key = greeting ?? name
  let known = named.get(first)
  if (known?.key !== key) {
    let done = false
    known = { key, message: { ...first, blocks: first.blocks.map(block => {
      if (done || block.type !== 'text' || !block.text.includes('Kami')) return block
      done = true
      return { ...block, text: greeting ?? block.text.replace('Kami', () => name) }
    }) } }
    named.set(first, known)
  }
  return [known.message, ...rest]
}

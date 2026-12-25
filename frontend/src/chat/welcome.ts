import type { Message } from './transcript.ts'

const named = new WeakMap<Message, { name: string; message: Message }>()
/** The main chat begins with a stored greeting that says "Kami". Shows it with the
 *  name the user chose. The same greeting and name give back the same object. */
export function greetedBy(messages: Message[], name: string): Message[] {
  const [first, ...rest] = messages
  if (first?.role !== 'assistant' || first.turn !== undefined || name === 'Kami') return messages
  let known = named.get(first)
  if (known?.name !== name) {
    let done = false
    known = { name, message: { ...first, blocks: first.blocks.map(block => {
      if (done || block.type !== 'text' || !block.text.includes('Kami')) return block
      done = true
      return { ...block, text: block.text.replace('Kami', () => name) }
    }) } }
    named.set(first, known)
  }
  return [known.message, ...rest]
}

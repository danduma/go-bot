import type { Message } from './transcript.ts'

/** What the owner did with a message on this device. */
export type Outcome = 'opened' | 'dismissed'

/** The Host's IDs of the answers that no message of the owner started, so a task or background work did. */
export function unpromptedReplies(messages: Message[], places: ReadonlyMap<string, string>) {
  const found = new Set<string>(), bubbles = new Set(places.values())
  let unprompted = false
  for (const message of messages) {
    if (message.role === 'user') unprompted = false
    else if (message.role === 'notice') unprompted ||= !message.id.startsWith('turn-end/')
    else if (unprompted && bubbles.has(message.id)) found.add(message.id) // Its later steps are drawn in the same bubble.
  }
  return found
}

/** A message counts as seen once half of it is in view, or it fills half of the view. */
export function mostlyShown(top: number, height: number, viewTop: number, viewHeight: number) {
  const shown = Math.min(top + height, viewTop + viewHeight) - Math.max(top, viewTop)
  return shown > 0 && shown >= Math.min(height, viewHeight) / 2
}

/** Reports each message that was on the screen once. One that could not be reported is tried again when it is next seen. */
export class OpenedMessages {
  private readonly reported = new Set<string>()
  private readonly save: (chat: string, messageId: string) => Promise<unknown>
  constructor(save: (chat: string, messageId: string) => Promise<unknown>) { this.save = save }

  left(chat: string, places: Iterable<string>) { return [...places].filter(place => !this.reported.has(chat + '/' + place)) }

  async seen(chat: string, messageId: string) {
    const key = chat + '/' + messageId
    if (this.reported.has(key)) return
    this.reported.add(key)
    try { await this.save(chat, messageId) } catch { this.reported.delete(key) }
  }
}

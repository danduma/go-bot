type Listener<T> = (chat: string, sent?: string, returned?: T) => void

/** Unsent messages, kept with their chat while the app is open.
 *  They outlive the page of the chat, and so does the sending of one. */
export class Drafts<T extends { text: string; files?: unknown[]; replyTo?: unknown }> {
  private readonly saved = new Map<string, T>()
  private readonly sending = new Set<string>()
  private readonly listeners = new Set<Listener<T>>()
  get(chat: string) { return this.saved.get(chat) }
  keep(chat: string, draft: T | undefined) {
    if (draft) this.saved.set(chat, draft)
    else this.saved.delete(chat)
  }
  /** Tells the page that shows a chat when sending starts or ends, which text left, and which draft came back. */
  subscribe(listener: Listener<T>) {
    this.listeners.add(listener)
    return () => { this.listeners.delete(listener) }
  }
  isSending(chat: string) { return this.sending.has(chat) }
  /** Claims the chat for one message. False while another is on its way. */
  startSending(chat: string) {
    if (this.sending.has(chat)) return false
    this.sending.add(chat)
    this.listeners.forEach(listener => listener(chat))
    return true
  }
  stopSending(chat: string) {
    this.sending.delete(chat)
    this.listeners.forEach(listener => listener(chat))
  }
  /** Drops a draft that was just sent. Text written since then stays, without the sent files and quote. */
  sent(chat: string, text: string) {
    const draft = this.saved.get(chat)
    if (draft?.text === text) this.saved.delete(chat)
    else if (draft?.files?.length || draft?.replyTo) {
      const { replyTo, ...rest } = draft
      this.saved.set(chat, { ...rest, ...(rest.files && { files: [] }) } as unknown as T)
    }
    this.listeners.forEach(listener => listener(chat, text))
  }
  /** Gives back a message that could not be sent, before anything written since. */
  giveBack(chat: string, message: T) {
    const newer = this.saved.get(chat)
    const draft = newer ? { ...message, text: joinText(message.text, newer.text), files: [...message.files ?? [], ...newer.files ?? []],
      ...(newer.replyTo && !message.replyTo ? { replyTo: newer.replyTo } : {}) } : message
    this.saved.set(chat, draft)
    this.listeners.forEach(listener => listener(chat, undefined, draft))
  }
}

export function joinText(first: string, second: string) {
  return first.trim() && second.trim() ? first.trimEnd() + '\n\n' + second : first.trim() ? first : second
}

/** Message IDs chosen here, so that a message can be shown before the Host answers.
 *  The same content keeps its ID after a failure: the Host may have received it. */
export class MessageIds {
  private readonly failures = new Map<string, { id: string; text: string; files: readonly unknown[]; replyTo?: string }>()
  next(chat: string, text: string, files: readonly unknown[], replyTo?: string) {
    const failed = this.failures.get(chat)
    this.failures.delete(chat)
    const same = failed?.text === text && failed.replyTo === replyTo && failed.files.length === files.length && failed.files.every((file, index) => file === files[index])
    return same ? failed.id : messageId()
  }
  failed(chat: string, id: string, text: string, files: readonly unknown[], replyTo?: string) { this.failures.set(chat, { id, text, files, replyTo }) }
}

// Phones and self-hosted pages without HTTPS lack crypto.randomUUID. The ID
// only separates messages of one chat; it is not a secret.
function messageId() {
  return 'xxxxxxxx-xxxx-4xxx-yxxx-xxxxxxxxxxxx'.replace(/[xy]/g, digit => {
    const value = Math.floor(Math.random() * 16)
    return (digit === 'x' ? value : value & 3 | 8).toString(16)
  })
}

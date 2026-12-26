type Listener<T> = (chat: string, sent?: string, returned?: T) => void

/** Where drafts outlive the app. */
export type DraftStore<T> = { read(chat: string): T | undefined; write(chat: string, draft: T | undefined): void; forget(prefix: string): void }

/** Keeps the words of drafts in the browser, one entry for each chat, so that two windows do not
 *  replace each other's. Files cannot be kept there. */
export function storedDrafts<T extends { text: string; files?: unknown[]; replyTo?: unknown }>(prefix: string, storage: () => Pick<Storage, 'getItem' | 'setItem' | 'removeItem' | 'key' | 'length'>): DraftStore<T> {
  // Storage can be disabled or full. Drafts then last as long as the window.
  const attempt = <R,>(action: () => R) => { try { return action() } catch { return undefined } }
  return {
    read: chat => attempt(() => {
      const saved = JSON.parse(storage().getItem(prefix + chat) ?? 'null') as T | null
      return typeof saved?.text === 'string' ? { ...saved, files: [] } : undefined
    }),
    write: (chat, draft) => attempt(() => {
      if (draft?.text || draft?.replyTo) storage().setItem(prefix + chat, JSON.stringify({ text: draft.text, replyTo: draft.replyTo }))
      else storage().removeItem(prefix + chat)
    }),
    forget: chats => attempt(() => {
      const kept = storage(), keys = Array.from({ length: kept.length }, (_, at) => kept.key(at) ?? '')
      for (const key of keys) if (key.startsWith(prefix + chats)) kept.removeItem(key)
    }),
  }
}

/** Unsent messages, kept with their chat.
 *  They outlive the page of the chat, and so does the sending of one. */
export class Drafts<T extends { text: string; files?: unknown[]; replyTo?: unknown }> {
  private readonly saved = new Map<string, T>()
  private readonly sending = new Set<string>()
  private readonly listeners = new Set<Listener<T>>()
  private readonly store?: DraftStore<T>
  constructor(store?: DraftStore<T>) { this.store = store }
  get(chat: string) {
    const draft = this.saved.get(chat) ?? this.store?.read(chat)
    if (draft) this.saved.set(chat, draft)
    return draft
  }
  keep(chat: string, draft: T | undefined) {
    if (draft) this.saved.set(chat, draft)
    else this.saved.delete(chat)
    this.store?.write(chat, draft)
  }
  /** Drops the drafts of the chats that begin with `prefix`. */
  forget(prefix: string) {
    for (const chat of [...this.saved.keys()]) if (chat.startsWith(prefix)) this.saved.delete(chat)
    this.store?.forget(prefix)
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
    if (draft?.text === text) this.keep(chat, undefined)
    else if (draft?.files?.length || draft?.replyTo) {
      const { replyTo, ...rest } = draft
      this.keep(chat, { ...rest, ...(rest.files && { files: [] }) } as unknown as T)
    }
    this.listeners.forEach(listener => listener(chat, text))
  }
  /** Gives back a message that could not be sent, before anything written since. */
  giveBack(chat: string, message: T) {
    const newer = this.saved.get(chat)
    const draft = newer ? { ...message, text: joinText(message.text, newer.text), files: [...message.files ?? [], ...newer.files ?? []],
      ...(newer.replyTo && !message.replyTo ? { replyTo: newer.replyTo } : {}) } : message
    this.keep(chat, draft)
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

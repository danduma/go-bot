/** Unsent messages, kept with their chat while the app is open.
 *  They outlive the page of the chat, and so does the sending of one. */
export class Drafts<T extends { text: string; files?: unknown[] }> {
  private readonly saved = new Map<string, T>()
  private readonly sending = new Set<string>()
  private readonly listeners = new Set<(chat: string, sent?: string) => void>()
  get(chat: string) { return this.saved.get(chat) }
  keep(chat: string, draft: T | undefined) {
    if (draft) this.saved.set(chat, draft)
    else this.saved.delete(chat)
  }
  /** Tells the page that shows a chat when sending starts or ends, and which text was sent. */
  subscribe(listener: (chat: string, sent?: string) => void) {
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
  /** Drops a draft that was just sent. Text written since then stays, without the sent files. */
  sent(chat: string, text: string) {
    const draft = this.saved.get(chat)
    if (draft?.text === text) this.saved.delete(chat)
    else if (draft?.files?.length) this.saved.set(chat, { ...draft, files: [] })
    this.listeners.forEach(listener => listener(chat, text))
  }
}

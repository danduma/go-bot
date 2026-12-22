/** Unsent messages, kept with their chat while the app is open. */
export class Drafts<T extends { text: string }> {
  private readonly saved = new Map<string, T>()
  get(chat: string) { return this.saved.get(chat) }
  keep(chat: string, draft: T | undefined) {
    if (draft) this.saved.set(chat, draft)
    else this.saved.delete(chat)
  }
  /** Drops a draft that was just sent. Text written since then stays. */
  sent(chat: string, text: string) {
    if (this.saved.get(chat)?.text === text) this.saved.delete(chat)
  }
}

/** Unsent messages, kept with their chat while the app is open. */
export class Drafts<T extends { text: string; files?: unknown[] }> {
  private readonly saved = new Map<string, T>()
  get(chat: string) { return this.saved.get(chat) }
  keep(chat: string, draft: T | undefined) {
    if (draft) this.saved.set(chat, draft)
    else this.saved.delete(chat)
  }
  /** Drops a draft that was just sent. Text written since then stays, without the sent files. */
  sent(chat: string, text: string) {
    const draft = this.saved.get(chat)
    if (!draft) return
    if (draft.text === text) this.saved.delete(chat)
    else if (draft.files?.length) this.saved.set(chat, { ...draft, files: [] })
  }
}

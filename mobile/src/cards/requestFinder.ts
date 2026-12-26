// Cards above it may still be loading, and would push it away.
const holding = 2000

/** Brings the card of a request into view once it has come, and keeps it there while the chat settles. */
export class RequestFinder {
  private known = new Map<string, number>()
  private wanted?: string
  private held?: { id: string; until: number }
  private show: (y: number) => void
  private found: () => void
  private now: () => number
  constructor(show: (y: number) => void, found: () => void, now = Date.now) { this.show = show; this.found = found; this.now = now }
  want(id?: string) { this.wanted = id; if (id) this.look(id) }
  placed(id: string, y: number) { this.known.set(id, y); this.look(id) }
  gone(id: string) { this.known.delete(id) }
  /** The person moves the chat, which must not be pulled back. */
  release() { this.held = undefined }
  private look(id: string) {
    const y = this.known.get(id)
    if (y === undefined) return
    if (id === this.wanted) { this.wanted = undefined; this.held = { id, until: this.now() + holding }; this.found() }
    else if (this.held?.id !== id || this.now() > this.held.until) return
    this.show(y)
  }
}

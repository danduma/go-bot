import type { TranscriptCache } from '../transcriptCache.ts'

/** Only the signed-in Host waiting endpoint supplies these; tool cards never do. */
export type SavedApproval = {
  id: string; hash: string; chat: string; kind: string; state: string
  title: string; detail?: string; reason?: string; connection?: string
}
export type WaitingApprovals = { approvals: SavedApproval[] }

export function approvalAnswer(request: SavedApproval, allow: boolean) {
  return { path: '/v1/approvals/' + encodeURIComponent(request.id), body: { allow, hash: request.hash } }
}

export function visibleApprovals(requests: SavedApproval[], drafts: readonly { id: string }[] = []) {
  const ids = new Set(drafts.map(draft => draft.id))
  return requests.filter(request => !ids.has(request.id))
}

/** Reload saved requests after Host events, including reconnect. A slower old read
 *  must not put a request back after another device has answered it. */
export class ChatApprovals {
  private snapshot: { requests: SavedApproval[]; error: boolean } = { requests: [], error: false }
  private revision = 0
  private listeners = new Set<() => void>()
  private chat: string
  private load: () => Promise<WaitingApprovals>
  constructor(chat: string, load: () => Promise<WaitingApprovals>) { this.chat = chat; this.load = load }
  get = () => this.snapshot
  subscribe = (listener: () => void) => { this.listeners.add(listener); return () => { this.listeners.delete(listener) } }
  refresh = async () => {
    const revision = ++this.revision
    try {
      const page = await this.load()
      if (revision !== this.revision) return
      this.snapshot = { requests: (page.approvals ?? []).filter(request => request.chat === this.chat && request.state === 'waiting'), error: false }
    } catch {
      if (revision !== this.revision) return
      this.snapshot = { ...this.snapshot, error: true }
    }
    this.listeners.forEach(listener => listener())
  }
  follow(cache: TranscriptCache) {
    const stop = cache.subscribe('@waiting', () => { void this.refresh() })
    void this.refresh()
    return () => { stop(); this.revision++ }
  }
}

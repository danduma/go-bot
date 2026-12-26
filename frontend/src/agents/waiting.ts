import type { SavedApproval, WaitingApprovals } from '../chat/cards/approval.ts'
import type { PendingQuestion } from '../chat/transcript.ts'

/** With `approval` a command asks for permission. */
export type WaitingQuestion = PendingQuestion & { sessionId: string }
/** `server` is a tool server of a plugin, and `model` a sign-in of the model settings. */
export type WaitingSignIn = { kind: 'connection' | 'server' | 'agent' | 'model'; id: string; name: string; service?: string; account?: string; error?: string }
export type WaitingPage = WaitingApprovals & { questions?: WaitingQuestion[]; signIns?: WaitingSignIn[] }
/** `request` finds the card or question in its chat. */
export type WaitingItem = { key: string; title: string } & (
  | { kind: 'approval' | 'question'; chat: string; request: string; signIn?: undefined }
  | { kind: 'sign-in'; chat?: undefined; request?: undefined; signIn: WaitingSignIn })

function itemsOf(page: WaitingPage): WaitingItem[] {
  return [
    ...(page.approvals ?? []).filter((request: SavedApproval) => request.state === 'waiting').map(({ id, chat, title }) => ({ key: 'approval/' + id, kind: 'approval' as const, chat, request: id, title })),
    ...(page.questions ?? []).map(({ sessionId, callId, questions, approval }) => ({
      key: 'question/' + sessionId + '/' + callId, kind: approval ? 'approval' as const : 'question' as const, chat: sessionId, request: callId,
      title: approval ? approval.reason || approval.tool : questions[0]?.question ?? '',
    })),
    ...(page.signIns ?? []).map(signIn => ({ key: 'sign-in/' + signIn.kind + '/' + signIn.id, kind: 'sign-in' as const, signIn, title: signIn.name })),
  ]
}

/** Everything that waits for the owner, in every chat. The Host decides what is on it. */
export class WaitingList {
  /** `read` counts the reads. It tells whether the list is newer than something else. */
  private snapshot: { items: WaitingItem[]; error: boolean; read: number } = { items: [], error: false, read: 0 }
  private read = 0
  private listeners = new Set<() => void>()
  private load: () => Promise<WaitingPage>
  constructor(load: () => Promise<WaitingPage>) { this.load = load }
  get = () => this.snapshot
  subscribe = (listener: () => void) => { this.listeners.add(listener); return () => { this.listeners.delete(listener) } }
  asks(chat: string): 'approval' | 'question' | undefined {
    const kinds = this.snapshot.items.filter(item => item.chat === chat).map(item => item.kind)
    return kinds.includes('approval') ? 'approval' : kinds.length ? 'question' : undefined
  }
  refresh = async () => {
    const read = ++this.read
    let next = { ...this.snapshot, error: true, read }
    try { next = { items: itemsOf(await this.load()), error: false, read } } catch { /* Keeps the list and says so. */ }
    if (read !== this.read) return
    this.snapshot = next
    this.listeners.forEach(listener => listener())
  }
  /** Reads the list again, and gives the number of that read. */
  look() { void this.refresh(); return this.read }
  follow(events: { subscribe(key: string, listener: () => void): () => void }) {
    const stop = events.subscribe('@waiting', () => { void this.refresh() })
    void this.refresh()
    return () => { stop(); this.read++ }
  }
}

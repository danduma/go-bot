import type { Board, boardApi } from './board'

export type BoardCalls = ReturnType<typeof boardApi>
export type ProactiveSwitch = { enabled(): Promise<boolean>; turnOn(): Promise<unknown> }
type View = { board?: Board; loadError: string; saveError: string; off: boolean }

// Holds one page's data. Reads that began before an edit are dropped, so they
// cannot bring back what the user just changed.
export class BoardState {
  private view: View = { loadError: '', saveError: '', off: false }
  private readonly listeners = new Set<() => void>()
  private generation = 0
  private loading = 0
  private saving = 0
  private stale = false
  readonly calls: BoardCalls
  private readonly proactive: ProactiveSwitch
  constructor(calls: BoardCalls, proactive: ProactiveSwitch) { this.calls = calls; this.proactive = proactive }

  snapshot = () => this.view
  subscribe = (listener: () => void) => { this.listeners.add(listener); return () => { this.listeners.delete(listener) } }
  private set(next: Partial<View>) { this.view = { ...this.view, ...next }; this.listeners.forEach(listener => listener()) }
  private edit(change: (board: Board) => Board) { if (this.view.board) this.set({ board: change(this.view.board) }) }

  load = async () => {
    const own = ++this.generation
    this.loading++
    try {
      const board = await this.calls.load()
      if (own === this.generation) this.set({ board, loadError: '' })
    } catch { if (own === this.generation) this.set({ loadError: 'Could not load this page.' }) }
    finally { this.loading-- }
  }
  poll = () => { if (!this.loading && !this.saving) void this.load() }

  /** Shows a change at once and returns to the saved state if it fails. */
  change = async (preview: (board: Board) => Board, save: () => Promise<unknown>) => {
    this.generation++; this.saving++
    this.set({ saveError: '' })
    this.edit(preview)
    let saved = true
    try { await save() } catch { saved = false; this.stale = true; this.set({ saveError: 'Could not save. Try again.' }) }
    this.generation++
    if (!--this.saving && this.stale) { this.stale = false; await this.load() }
    return saved
  }
  refresh = async () => {
    try { await this.calls.refresh(); this.generation++; this.set({ saveError: '' }); this.edit(board => ({ ...board, running: true })) }
    catch (issue) { this.set((issue as Error)?.message === 'proactive_disabled' ? { off: true } : { saveError: 'Could not save. Try again.' }) }
  }
  checkProactive = async () => { try { this.set({ off: !await this.proactive.enabled() }) } catch { /* The page itself still works. */ } }
  turnOn = async () => {
    try { await this.proactive.turnOn(); this.generation++; this.set({ off: false, saveError: '' }); this.edit(board => ({ ...board, running: true })) }
    catch { this.set({ saveError: 'Could not save. Try again.' }) }
  }
}

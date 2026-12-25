// Who the user talks to: its name, look and manner. The account on the Host has
// the saved choice; the device keeps a copy to draw at once and to work offline.
import type { AssistantSettings } from '../board/board.ts'
import { encode, decode } from './bits.ts'
import { CHIEF, readChief, tidyName, type Chief } from './looks.ts'

export type ChiefCalls = { settings(): Promise<AssistantSettings>; configure(change: Partial<AssistantSettings>): Promise<unknown> }
type Choice = Chief & { introduced: boolean; personality: string }
/** `account` tells whether the account's own choice is on screen yet. */
export type ChiefView = Choice & { account: 'away' | 'loading' | 'ready' | 'failed' }
type Field = keyof Choice
const fields: Field[] = ['look', 'shifts', 'name', 'introduced', 'personality']
const blank = (): Choice => ({ ...readChief(null), introduced: false, personality: '' })
const plain = (choice: Choice): Required<AssistantSettings> => ({ ...choice, look: encode(choice.look) })

export class ChiefStore {
  private view: ChiefView
  private readonly write: (text: string) => void
  private readonly listeners = new Set<() => void>()
  /** Whose choice the copy holds. Copies from before accounts kept it have no owner. */
  private owner = ''
  private unsent = new Set<Field>()
  private edits: Record<Field, number> = { look: 0, shifts: 0, name: 0, introduced: 0, personality: 0 }
  private calls?: ChiefCalls
  private sending?: ChiefCalls
  private reads = 0

  constructor(saved: string | null | undefined, write: (text: string) => void) {
    this.write = write
    this.view = { ...blank(), ...readChief(saved), account: 'away' }
    try {
      const copy = JSON.parse(saved ?? '') as Record<string, unknown> | null
      if (typeof copy?.account === 'string') this.owner = copy.account
      this.view.introduced = copy?.introduced === true
      if (typeof copy?.personality === 'string') this.view.personality = copy.personality
      if (Array.isArray(copy?.unsent)) this.unsent = new Set(fields.filter(field => (copy.unsent as unknown[]).includes(field)))
    } catch { /* The defaults are fine. */ }
  }

  snapshot = () => this.view
  subscribe = (listener: () => void) => { this.listeners.add(listener); return () => { this.listeners.delete(listener) } }
  private show(next: Partial<ChiefView>) {
    // A look that did not change stays the same object, so nothing is drawn again.
    if (next.look && encode(next.look) === encode(this.view.look)) next = { ...next, look: this.view.look }
    this.view = { ...this.view, ...next }
    this.listeners.forEach(listener => listener())
  }
  private keep() {
    const { look, shifts, name, introduced, personality } = this.view
    this.write(JSON.stringify({ look: encode(look), shifts, name, introduced, ...(this.owner && { account: this.owner }),
      ...(this.unsent.size && { unsent: [...this.unsent] }), ...(this.unsent.has('personality') && { personality }) }))
  }

  /** Shows a choice at once and saves it to the account, now or when it can be reached. */
  save = (change: Partial<Choice>) => {
    const next = { ...change, ...(change.name !== undefined && { name: tidyName(change.name) }) }
    const before = plain(this.view), after = plain({ ...this.view, ...next })
    const changed = fields.filter(field => before[field] !== after[field])
    if (!changed.length) return
    for (const field of changed) { this.edits[field]++; this.unsent.add(field) }
    this.show(next); this.keep(); void this.send()
  }

  /** Follows one account until the returned function is called. */
  connect(account: string, calls: ChiefCalls) {
    if (this.owner && this.owner !== account) { this.unsent.clear(); this.owner = ''; this.show(blank()); this.owner = account; this.keep() }
    this.calls = calls
    this.show({ account: 'loading' })
    void this.load(account)
    return () => { if (this.calls === calls) { this.calls = undefined; this.show({ account: 'away' }) } }
  }

  load = async (account = this.owner) => {
    const calls = this.calls, read = ++this.reads, before = { ...this.edits }, skip = new Set(this.unsent)
    if (!calls) return
    const current = () => this.calls === calls && this.reads === read
    try {
      const saved = await calls.settings()
      if (!current()) return
      // A look chosen before accounts kept it belongs to the first account that signs in here.
      if (!this.owner && !saved.look && encode(this.view.look) !== encode(CHIEF)) { this.unsent.add('look'); this.unsent.add('shifts') }
      this.owner = account
      const theirs: Choice = { look: { ...CHIEF, ...decode(saved.look) }, shifts: saved.shifts !== false, name: tidyName(saved.name ?? ''), introduced: saved.introduced === true, personality: saved.personality ?? '' }
      // This read may have begun before a change made here, so such fields keep it.
      const taken = fields.filter(field => !skip.has(field) && !this.unsent.has(field) && this.edits[field] === before[field])
      this.show({ ...Object.fromEntries(taken.map(field => [field, theirs[field]])), account: 'ready' })
      this.keep()
    } catch { if (current() && this.view.account === 'loading') this.show({ account: 'failed' }) }
    void this.send()
  }

  private async send() {
    const calls = this.calls
    if (!calls || this.sending === calls) return
    this.sending = calls
    try {
      while (this.unsent.size && this.calls === calls) {
        const batch = [...this.unsent], at = { ...this.edits }, all = plain(this.view)
        await calls.configure(Object.fromEntries(batch.map(field => [field, all[field]])))
        if (this.calls !== calls) return
        for (const field of batch) if (this.edits[field] === at[field]) this.unsent.delete(field)
        this.keep()
      }
    } catch { /* Kept in `unsent`; the next change or visit tries again. */ }
    finally { if (this.sending === calls) this.sending = undefined }
  }

  /** Another window changed the copy. */
  receive(text: string | null) {
    const other = new ChiefStore(text, () => {})
    if (other.owner !== this.owner) return
    const theirs = other.snapshot()
    this.show(Object.fromEntries((['look', 'shifts', 'name', 'introduced'] as const).filter(field => !this.unsent.has(field)).map(field => [field, theirs[field]])))
  }
}

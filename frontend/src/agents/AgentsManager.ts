import type { AgentAccount, AgentAccountInput, AgentCalls, AgentCLI, AgentLogin, AgentSignIn, AgentsSnapshot, AgentsVersion, AgentTask, AgentTaskDetail, AgentTaskList } from '../api/agentCalls.ts'

/** What lists need of an account and of a task. It changes less often than the rest. */
export type AccountRow = { id: string; cli: string; source: string; ready: boolean; signInAt?: string }
export type TaskRow = {
  id: string; createdAt: string; chats: string[]; active: boolean; step: boolean
  /** The accounts that it and its helpers work on now. */
  accounts: string[]
}
type Loaded = { loaded: boolean; problem: '' | 'unavailable' | 'failed' }
export type AgentsOverview = Loaded & { clis: AgentCLI[]; accounts: AccountRow[] }
export type TasksOverview = Loaded & { rows: TaskRow[] }

export const signInEnded = (attempt: AgentSignIn) => ['done', 'failed', 'expired'].includes(attempt.state)
export const taskActive = (task: AgentTask) => ['queued', 'running', 'waiting'].includes(task.state)

const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b)
// The Host tells when a task starts, waits or ends, but not each step that it takes.
const stepInterval = 4000
const longestWait = 60_000

/** Tells whether an answer is newer than the one taken before. */
class Newest {
  private last?: AgentsVersion
  private past = new Set<string>()
  takes({ bootId, revision }: AgentsVersion) {
    if (this.past.has(bootId)) return false
    if (this.last?.bootId === bootId && revision <= this.last.revision) return false
    if (this.last && this.last.bootId !== bootId) this.past.add(this.last.bootId)
    this.last = { bootId, revision }
    return true
  }
}

/** Reads one thing at a time. What is asked for meanwhile is read once more afterwards. */
class Reader {
  private call?: AbortController
  private again = false
  private done: Promise<void> = Promise.resolve()
  private timer?: ReturnType<typeof setTimeout>
  private wait = stepInterval
  private work: (signal: AbortSignal) => Promise<void>
  private failed: (error: unknown) => void
  private visible: () => boolean
  constructor(work: (signal: AbortSignal) => Promise<void>, failed: (error: unknown) => void, visible: () => boolean) { this.work = work; this.failed = failed; this.visible = visible }
  read(): Promise<void> {
    if (this.call) { this.again = true; return this.done }
    clearTimeout(this.timer)
    const call = this.call = new AbortController()
    this.done = this.run(call)
    return this.done
  }
  private async run(call: AbortController) {
    do {
      this.again = false
      try { await this.work(call.signal); if (call.signal.aborted) return; this.wait = stepInterval }
      catch (error) {
        if (call.signal.aborted) return
        this.failed(error)
        this.later(this.wait)
        this.wait = Math.min(this.wait * 2, longestWait)
      }
    } while (this.again)
    this.call = undefined
  }
  /** Nobody looks at a hidden page, so it waits longer. */
  later(wait: number) { clearTimeout(this.timer); this.timer = setTimeout(() => { if (this.visible()) void this.read(); else this.later(stepInterval) }, wait) }
  stop() { clearTimeout(this.timer); this.call?.abort(); this.call = undefined; this.wait = stepInterval }
  /** Begins anew, without waiting for an answer that may never come. */
  restart() { this.stop(); return this.read() }
}

/** Owns the accounts, sign-ins and tasks of the coding agents. A component subscribes to
 *  what it shows: accounts, account/<id>, sign-in/<id>, tasks, task/<id> or detail/<id>. */
export class AgentsManager {
  overview: AgentsOverview = { loaded: false, problem: '', clis: [], accounts: [] }
  tasks: TasksOverview = { loaded: false, problem: '', rows: [] }
  private accountsById = new Map<string, AgentAccount>()
  private tasksById = new Map<string, AgentTask>()
  private details = new Map<string, AgentTaskDetail>()
  private open = new Map<string, { count: number; reader: Reader; newest: Newest }>()
  /** `read` is the last read that had begun when the attempt was heard of. */
  private attempts = new Map<string, { view: AgentSignIn; read: number }>()
  private cancelled = new Set<string>()
  private removed = new Set<string>()
  private listeners = new Map<string, Set<() => void>>()
  private newestSnapshot = new Newest()
  private newestTasks = new Newest()
  private reads = 0
  private moving = 0
  private saving: Promise<unknown> = Promise.resolve()
  private started = false
  private calls: AgentCalls
  private visible: () => boolean
  private snapshots: Reader
  private lists: Reader

  constructor(calls: AgentCalls, visible: () => boolean) {
    this.calls = calls; this.visible = visible
    const problem = (error: unknown) => (error as { message?: string } | null)?.message === 'agents_unavailable' ? 'unavailable' as const : 'failed' as const
    this.snapshots = new Reader(async signal => {
      const read = ++this.reads, answer = await calls.snapshot(signal)
      if (!signal.aborted) this.takeSnapshot(answer, read)
    }, error => { this.overview = { ...this.overview, problem: problem(error) }; this.notify('accounts') }, visible)
    this.lists = new Reader(async signal => {
      const answer = await calls.tasks(signal)
      if (signal.aborted) return
      this.takeTasks(answer)
      this.poll()
    }, error => { this.tasks = { ...this.tasks, problem: problem(error) }; this.notify('tasks') }, visible)
  }

  subscribe(key: string, listener: () => void) {
    let listeners = this.listeners.get(key)
    if (!listeners) this.listeners.set(key, listeners = new Set())
    listeners.add(listener)
    return () => { listeners.delete(listener); if (!listeners.size && this.listeners.get(key) === listeners) this.listeners.delete(key) }
  }
  private notify(key: string) { this.listeners.get(key)?.forEach(listener => listener()) }

  account(id: string) { return this.accountsById.get(id) }
  signIn(id: string) { return this.attempts.get(id)?.view }
  task(id: string) { return this.tasksById.get(id) }
  detail(id: string) { return this.details.get(id) }

  start() {
    this.started = true
    void this.refresh()
    return () => {
      this.started = false
      this.snapshots.stop(); this.lists.stop()
      for (const { reader } of this.open.values()) reader.stop()
    }
  }
  refresh() { return Promise.all([this.snapshots.read(), this.lists.read()]) }

  /** The Host's stream has opened or was lost. What changed meanwhile is unknown. */
  connection(live: boolean) {
    if (!live || !this.started) return
    void this.snapshots.restart(); void this.lists.restart()
    for (const { reader } of this.open.values()) void reader.restart()
  }
  /** An event of the Host whose name begins with agent. */
  received(type: string, data: unknown) {
    if (!this.started) return
    if (type.startsWith('agent.task.') || type.startsWith('agent.helper.') || type.startsWith('agent.peer.')) {
      if (!type.startsWith('agent.peer.')) void this.lists.read()
      void this.open.get((data as { task?: string }).task ?? '')?.reader.read()
      return
    }
    if (type === 'agent.usage.changed') return // Not shown.
    const { id, accountId } = data as Partial<AgentSignIn>
    if (type === 'agent.account.removed' && accountId) this.forget(accountId)
    else if (type.startsWith('agent.signin.') && id) this.hear(data as AgentSignIn, type === 'agent.signin.started')
    void this.snapshots.read()
  }

  takeSnapshot(answer: AgentsSnapshot, read = this.reads) {
    // A change of the order is on its way, and this does not have it. It is read again after that.
    if (this.moving || !this.newestSnapshot.takes(answer)) return
    // Ids are never used again, so a removed account can only be in an answer from before.
    const accounts = answer.accounts.filter(({ account }) => !this.removed.has(account.id)).map((account): AgentAccount => {
      const { signIn, ...rest } = account
      if (!signIn || this.cancelled.has(signIn.id)) return rest
      const known = this.signIn(signIn.id)
      return known && signInEnded(known) && !signInEnded(signIn) ? { ...account, signIn: known } : account
    })
    const ids = new Set(accounts.map(({ account }) => account.id))
    for (const id of [...this.accountsById.keys()]) if (!ids.has(id)) { this.accountsById.delete(id); this.notify('account/' + id) }
    for (const account of accounts) {
      this.setAccount(account)
      if (account.signIn) this.setAttempt(account.signIn)
    }
    const current = new Set(accounts.map(account => account.signIn?.id))
    for (const [id, attempt] of this.attempts) {
      if (!signInEnded(attempt.view) && !current.has(id) && attempt.read < read) this.setAttempt({ ...attempt.view, state: 'expired' })
    }
    this.setOverview({ loaded: true, problem: '', clis: answer.clis, accounts: accounts.map(rowOf) })
  }
  takeTasks(answer: AgentTaskList) {
    if (!this.newestTasks.takes(answer)) return
    const ids = new Set(answer.tasks.map(({ task }) => task.id))
    for (const id of [...this.tasksById.keys()]) if (!ids.has(id)) { this.tasksById.delete(id); this.notify('task/' + id) }
    for (const task of answer.tasks) {
      if (same(this.tasksById.get(task.task.id), task)) continue
      this.tasksById.set(task.task.id, task); this.notify('task/' + task.task.id)
    }
    const next: TasksOverview = { loaded: true, problem: '', rows: answer.tasks.map(taskRow) }
    if (!same(this.tasks, next)) { this.tasks = next; this.notify('tasks') }
  }
  private poll() {
    if (!this.started || !this.tasks.rows.some(row => row.active)) return
    this.lists.later(stepInterval)
    // An open log shows what the agent has just said, for which there is no event either.
    for (const [id, { reader }] of this.open) if (this.tasks.rows.some(row => row.id === id && row.active)) void reader.read()
  }

  private setOverview(next: AgentsOverview) { if (!same(this.overview, next)) { this.overview = next; this.notify('accounts') } }
  private setAccount(account: AgentAccount) {
    const { id } = account.account
    if (same(this.accountsById.get(id), account)) return
    this.accountsById.set(id, account); this.notify('account/' + id)
  }
  private setAttempt(view: AgentSignIn) {
    const known = this.attempts.get(view.id)
    this.attempts.set(view.id, { view: known && same(known.view, view) ? known.view : view, read: this.reads })
    if (!known || known.view !== this.signIn(view.id)) this.notify('sign-in/' + view.id)
  }
  private hear(view: AgentSignIn, begins: boolean) {
    const known = this.signIn(view.id)
    if (this.cancelled.has(view.id) || known && signInEnded(known) && !signInEnded(view)) return
    this.setAttempt(view)
    const account = this.account(view.accountId)
    // The end of a replaced attempt is told after the start of the one that replaced it.
    if (account && (begins || !account.signIn || account.signIn.id === view.id)) this.setAccount({ ...account, signIn: view })
  }
  private forget(id: string) {
    this.removed.add(id)
    if (this.accountsById.delete(id)) this.notify('account/' + id)
    this.setOverview({ ...this.overview, accounts: this.overview.accounts.filter(row => row.id !== id) })
  }

  private begun(view: AgentSignIn) {
    if (!this.signIn(view.id)) this.hear(view, true) // Otherwise an event was faster, and knows more.
    void this.snapshots.restart()
    return view.id
  }
  /** Both return the id of the attempt. */
  async addAccount(input: AgentAccountInput) { return this.begun(await this.calls.add(input)) }
  async signInAgain(id: string, login?: AgentLogin) { return this.begun(await this.calls.signIn(id, login)) }
  async giveCode(id: string, code: string) {
    const view = await this.calls.code(id, code)
    if (view) this.hear(view, false)
  }
  async cancelSignIn(id: string) {
    const known = this.attempts.get(id)
    try { await this.calls.cancel(id) }
    catch (error) { if ((error as { message?: string } | null)?.message !== 'sign_in_not_found') throw error }
    this.cancelled.add(id); this.attempts.delete(id); this.notify('sign-in/' + id)
    const account = known && this.account(known.view.accountId)
    if (account?.signIn?.id === id) { const { signIn: _, ...rest } = account; this.setAccount(rest) }
    void this.snapshots.restart()
  }
  async editAccount(id: string, input: { name?: string; note?: string; enabled?: boolean }) {
    await this.calls.edit(id, input)
    await this.snapshots.restart()
  }
  async removeAccount(id: string, stopTasks = false) {
    await this.calls.remove(id, stopTasks)
    this.forget(id)
    void this.snapshots.restart(); void this.lists.restart()
  }
  /** The Host asks the CLI only if its last answer is older than a minute. */
  async refreshQuota(id: string) { await this.calls.refresh(id); await this.snapshots.restart() }
  /** Moves an account one place up or down in the order in which Kami tries them. */
  async move(id: string, by: 1 | -1) {
    const accounts = [...this.overview.accounts], from = accounts.findIndex(row => row.id === id), to = from + by
    if (from < 0 || !accounts[to]) return
    ;[accounts[from], accounts[to]] = [accounts[to], accounts[from]]
    this.setOverview({ ...this.overview, accounts })
    this.moving++
    // Orders are saved one after the other, so that the last one stays.
    const save = this.saving.catch(() => {}).then(() => this.calls.order(accounts.map(row => row.id)))
    this.saving = save
    try { await save } finally { this.moving--; if (this.started) await this.snapshots.restart() }
  }
  async stopTask(id: string) { await this.calls.stop(id); await this.lists.restart() }

  /** Keeps the log of a task current until the returned function is called. */
  openTask(id: string) {
    let entry = this.open.get(id)
    if (!entry) {
      const newest = new Newest()
      const reader = new Reader(async signal => {
        const answer = await this.calls.task(id, signal)
        if (signal.aborted || !newest.takes(answer)) return
        const { bootId: _boot, revision: _revision, ...shown } = this.details.get(id) ?? answer, { bootId: _b, revision: _r, ...next } = answer
        if (this.details.has(id) && same(shown, next)) return
        this.details.set(id, answer); this.notify('detail/' + id)
      }, () => {}, this.visible)
      this.open.set(id, entry = { count: 0, reader, newest })
    }
    entry.count++
    void entry.reader.read()
    const { reader } = entry, opened = entry
    let closed = false
    return () => {
      if (closed) return
      closed = true
      if (--opened.count) return
      reader.stop(); this.open.delete(id)
    }
  }
}

const rowOf = ({ account: { id, cli, source, enabled }, signedIn, signIn }: AgentAccount): AccountRow => ({ id, cli, source, ready: signedIn && enabled, signInAt: signIn?.askedAt })
function taskRow(task: AgentTask): TaskRow {
  const { id, createdAt, parent, askers, oneOff, stepRuns } = task.task
  return {
    id, createdAt, active: taskActive(task), step: Boolean(oneOff && !stepRuns?.length), chats: [...parent ? [parent] : [], ...askers ?? []],
    accounts: [...new Set([task, ...task.helpers ?? []].filter(taskActive).flatMap(item => item.agent?.account ?? []))],
  }
}

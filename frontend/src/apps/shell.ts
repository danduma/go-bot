import type { AppEnvironment } from '../../../build/apps/sdk/shell.ts'

export const appButtonIcons = ['add', 'calendar', 'check', 'edit', 'filter', 'more', 'refresh', 'search', 'settings', 'share'] as const
export type AppButtonIcon = typeof appButtonIcons[number]
export type AppButton = { id: string; label: string; icon?: AppButtonIcon; disabled: boolean }
export type AppDialog = {
  id: number
  kind: 'alert' | 'confirm' | 'prompt' | 'sheet' | 'open'
  title: string
  text: string
  confirm: string
  cancel: string
  danger: boolean
  value: string
  placeholder: string
  items: { id: string; label: string; danger: boolean }[]
}
export type AppProblem = { message: string; detail: string }
export type ShellState = {
  ready: boolean
  title: string
  buttons: AppButton[]
  back: boolean
  dialog?: AppDialog
  message?: { id: number; text: string }
  /** A request of the app waits for the owner's answer in chat. */
  waiting: boolean
  problem?: AppProblem
}
const empty: ShellState = { ready: false, title: '', buttons: [], back: false, waiting: false }

// The page wrote every value: it is text to show, never markup or a Kami label.
const text = (value: unknown, limit: number) => typeof value === 'string' ? value.replace(/[\u0000-\u0008\u000b-\u001f\u007f]/g, ' ').trim().slice(0, limit) : ''
const line = (value: unknown, limit: number) => text(value, limit).replace(/\s+/g, ' ')
const rows = (value: unknown, limit: number) => (Array.isArray(value) ? value : []).slice(0, limit)
  .filter((row): row is Record<string, unknown> => !!row && typeof row === 'object' && !!line(row.id, 100) && !!line(row.label, 80))

/**
 * What one open app may ask Kami to draw around its page. It holds no approval: the owner's
 * answers to those go from Kami's own cards to the Host and never pass through an app.
 */
export class AppShell {
  state = empty
  /** Set by the document that shows the page. */
  send?: (message: unknown) => void
  report?: (problem: AppProblem) => void
  /** Goes back in the page's own history, where the client can. */
  goBack?: () => Promise<boolean>
  /** What Kami offers when the app breaks. Set by the client, never by the page. */
  fix?: () => void
  undo?: () => void
  private listeners = new Set<() => void>()
  private dialogs: { dialog: AppDialog; answer: (value: unknown) => void }[] = []
  /** The press of Back that the page is deciding about. */
  private leaving?: { id: number; timer?: ReturnType<typeof setTimeout>; done: (handled: boolean) => void }
  private last = 0
  private reports = 0
  subscribe = (listener: () => void) => { this.listeners.add(listener); return () => { this.listeners.delete(listener) } }
  get = () => this.state
  private set(change: Partial<ShellState>) {
    this.state = { ...this.state, ...change }
    this.listeners.forEach(tell => tell())
  }
  /** Another page starts, or this one is gone: nothing it asked for remains. */
  reset() {
    this.dialogs = []; this.reports = 0
    // The page that Back was pressed in is gone. The press must not also close what replaced it.
    this.leaving?.done(true)
    this.state = empty
    this.listeners.forEach(tell => tell())
  }
  handle(method: string, args: Record<string, unknown>): unknown {
    switch (method) {
      case 'ui.ready': this.set({ ready: true }); return null
      case 'ui.title': this.set({ title: line(args.title, 80) }); return null
      case 'ui.buttons':
        this.set({ buttons: rows(args.buttons, 3).map(row => ({
          id: line(row.id, 100), label: line(row.label, 80), disabled: row.disabled === true,
          icon: appButtonIcons.find(name => name === row.icon),
        })) })
        return null
      case 'ui.back': this.set({ back: args.on === true }); return null
      case 'ui.backed': if (this.leaving?.id === args.id) this.leaving?.done(args.handled === true); return null
      case 'ui.message': {
        const value = line(args.text, 200)
        if (value) this.set({ message: { id: ++this.last, text: value } })
        return null
      }
      case 'ui.alert': case 'ui.confirm': case 'ui.prompt': case 'ui.sheet':
        return this.ask({ kind: method.slice(3) as AppDialog['kind'], ...args })
      case 'ui.open': return this.open(args.url)
      case 'error': {
        const problem = { message: line(args.message, 500), detail: text(args.detail, 4000) }
        if (!problem.message || ++this.reports > 20) return null
        if (!this.state.problem) this.set({ problem })
        this.report?.(problem)
        return null
      }
    }
    throw Error('Unsupported operation')
  }
  /** Asks before leaving the app. A script can press a link by itself, so a link asks too. */
  open(value: unknown) {
    const url = URL.canParse(String(value)) ? new URL(String(value)) : undefined
    if (url?.protocol !== 'https:' || url.href.length > 4000) throw Object.assign(Error('app_link_refused'), { code: 'app_link_refused' })
    return this.ask({ kind: 'open', text: url.href })
  }
  private ask(raw: Record<string, unknown> & { kind: AppDialog['kind'] }) {
    const dialog: AppDialog = {
      id: ++this.last, kind: raw.kind,
      title: line(raw.title, 200), text: text(raw.text, raw.kind === 'open' ? 4000 : 2000),
      confirm: line(raw.confirm, 40), cancel: line(raw.cancel, 40), danger: raw.danger === true,
      value: text(raw.value, 4000), placeholder: line(raw.placeholder, 200),
      items: rows(raw.items, 50).map(row => ({ id: line(row.id, 100), label: line(row.label, 80), danger: row.danger === true })),
    }
    if (this.dialogs.length >= 5) throw Object.assign(Error('app_ui_busy'), { code: 'app_ui_busy' })
    return new Promise(answer => {
      this.dialogs.push({ dialog, answer })
      this.set({ dialog: this.dialogs[0].dialog })
      this.awaitBack()
    })
  }
  /** The owner's answer; without a value they closed the question. */
  answer(id: number, value?: unknown) {
    const current = this.dialogs[0]
    if (current?.dialog.id !== id) return
    this.dialogs.shift()
    this.set({ dialog: this.dialogs[0]?.dialog })
    const kind = current.dialog.kind
    current.answer(value ?? (kind === 'confirm' || kind === 'open' ? false : null))
    this.awaitBack()
  }
  press(id: string) { this.send?.({ channel: 'kami-app-ui', event: 'button', id }) }
  /**
   * False when Kami leaves the app. The page's own history is only for an app without a handler:
   * one that lets Kami leave, or does not answer, must not get an older page instead.
   */
  back(): Promise<boolean> {
    const open = this.state.dialog
    if (open) { this.answer(open.id); return Promise.resolve(true) }
    // The page still decides about the press before this one.
    if (this.leaving) return Promise.resolve(true)
    if (!this.state.back || !this.send) return this.goBack?.().catch(() => false) ?? Promise.resolve(false)
    const id = ++this.last
    return new Promise(resolve => {
      this.leaving = { id, done: handled => { clearTimeout(this.leaving?.timer); this.leaving = undefined; resolve(handled) } }
      this.awaitBack()
      this.send!({ channel: 'kami-app-ui', event: 'back', id })
    })
  }
  /** A silent page has half a second. The time its questions wait for the owner does not count. */
  private awaitBack() {
    const leaving = this.leaving
    if (!leaving) return
    clearTimeout(leaving.timer)
    leaving.timer = this.dialogs.length ? undefined : setTimeout(leaving.done, 500, false)
  }
  waits() { this.set({ waiting: true }) }
  clear(what: 'message' | 'problem' | 'waiting') { this.set(what === 'waiting' ? { waiting: false } : { [what]: undefined }) }
  environment(value: AppEnvironment) { this.send?.({ channel: 'kami-app-environment', value }) }
}

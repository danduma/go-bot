import { useEffect, useRef, useState, useSyncExternalStore, type RefObject } from 'react'
import { CalendarDays, Check, Ellipsis, Filter, Pencil, Plus, RefreshCw, Search, Settings, Share2 } from 'lucide-react'
import { useLocale } from '../locale'
import type { AppButtonIcon, AppDialog, AppShell } from './shell'
import { shellText } from './shellText'
import { changeText } from './changeText'
import './shell.css'

const icons: Record<AppButtonIcon, typeof Plus> = { add: Plus, calendar: CalendarDays, check: Check, edit: Pencil, filter: Filter, more: Ellipsis, refresh: RefreshCw, search: Search, settings: Settings, share: Share2 }
export const useShell = (shell: AppShell) => useSyncExternalStore(shell.subscribe, shell.get)

/** The app's own buttons in Kami's title bar. */
export function ShellButtons({ shell }: { shell: AppShell }) {
  return <>{useShell(shell).buttons.map(button => {
    const Icon = button.icon && icons[button.icon]
    return <button key={button.id} type="button" className={Icon ? 'icon-button' : 'app-title-button'} disabled={button.disabled} aria-label={button.label} title={button.label} onClick={() => shell.press(button.id)}>
      {Icon ? <Icon size={18} /> : button.label}
    </button>
  })}</>
}

/** What Kami draws over an app's page, and only over it: Kami's title bar, chats and approvals stay in reach. */
export function ShellView({ shell, title, frame, restart }: { shell: AppShell; title: string; frame: RefObject<HTMLIFrameElement | null>; restart: () => void }) {
  const state = useShell(shell), { language } = useLocale()
  const [details, setDetails] = useState(false)
  const { dialog, message, problem } = state
  useEffect(() => {
    if (!message) return
    const timer = setTimeout(() => shell.clear('message'), 5000)
    return () => clearTimeout(timer)
  }, [message, shell])
  useEffect(() => { setDetails(false) }, [problem])
  // The page underneath takes no keys or taps while a question is open.
  useEffect(() => {
    const page = frame.current
    if (!dialog || !page) return
    page.inert = true
    return () => { page.inert = false; page.focus() }
  }, [dialog, frame])
  return <>
    {!state.ready && !problem && <div className="app-launch" role="status"><strong>{title}</strong><span>{shellText(language, 'starting')}</span></div>}
    <div className="app-notices">
      {message && <div key={message.id} className="app-notice" role="status">{message.text}</div>}
      {state.waiting && <div className="app-notice" role="status"><span>{shellText(language, 'waiting')}</span><button type="button" onClick={() => shell.clear('waiting')}>{shellText(language, 'close')}</button></div>}
      {problem && <div className="app-notice app-problem" role="alert">
        <span>{shellText(language, 'problem')}</span>
        {shell.fix && <button type="button" onClick={shell.fix}>{changeText(language, 'fix')}</button>}
        {shell.undo && <button type="button" onClick={shell.undo}>{changeText(language, 'undo')}</button>}
        <button type="button" aria-expanded={details} onClick={() => setDetails(open => !open)}>{shellText(language, 'details')}</button>
        <button type="button" onClick={restart}>{shellText(language, 'restart')}</button>
        <button type="button" onClick={() => shell.clear('problem')}>{shellText(language, 'close')}</button>
        {details && <pre>{problem.message}</pre>}
      </div>}
    </div>
    {dialog && <Dialog key={dialog.id} shell={shell} dialog={dialog} app={title} />}
  </>
}

function Dialog({ shell, dialog, app }: { shell: AppShell; dialog: AppDialog; app: string }) {
  const { language } = useLocale()
  const box = useRef<HTMLDivElement>(null), [value, setValue] = useState(dialog.value)
  useEffect(() => { (box.current?.querySelector<HTMLElement>('input') ?? box.current)?.focus() }, [])
  const label = (key: Parameters<typeof shellText>[1]) => shellText(language, key, app)
  const close = () => shell.answer(dialog.id)
  const opening = dialog.kind === 'open'
  return <div className="app-dialog-layer" onClick={event => { if (event.target === event.currentTarget) close() }}>
    <div ref={box} className="app-dialog" role="dialog" aria-modal="false" aria-labelledby={'app-dialog-' + dialog.id} tabIndex={-1} onKeyDown={event => { if (event.key === 'Escape') close() }}>
      <small>{label('asks')}</small>
      <h2 id={'app-dialog-' + dialog.id}>{opening ? label('openLink') : dialog.title}</h2>
      {dialog.text && <p>{dialog.text}</p>}
      {dialog.kind === 'sheet' ? <div className="app-dialog-items">
        {dialog.items.map(item => <button key={item.id} type="button" className={item.danger ? 'app-dialog-danger' : undefined} onClick={() => shell.answer(dialog.id, item.id)}>{item.label}</button>)}
        <button type="button" onClick={close}>{dialog.cancel || label('cancel')}</button>
      </div> : <form onSubmit={event => {
        event.preventDefault()
        if (opening) window.open(dialog.text, '_blank', 'noopener,noreferrer')
        shell.answer(dialog.id, dialog.kind === 'prompt' ? value : dialog.kind !== 'alert' || undefined)
      }}>
        {dialog.kind === 'prompt' && <input value={value} placeholder={dialog.placeholder} aria-labelledby={'app-dialog-' + dialog.id} onChange={event => setValue(event.target.value)} />}
        <div className="app-dialog-buttons">
          {dialog.kind !== 'alert' && <button type="button" onClick={close}>{dialog.cancel || label('cancel')}</button>}
          <button type="submit" className={dialog.danger ? 'app-dialog-danger' : 'app-dialog-main'}>{dialog.confirm || label(opening ? 'open' : 'ok')}</button>
        </div>
      </form>}
    </div>
  </div>
}

import { useEffect, useMemo, useRef, useState } from 'react'
import { LoaderCircle, X } from 'lucide-react'
import { request } from '../api/controller'
import { useLocale } from '../locale'
import { memoryApi, usedNotes, type UsedNote } from './memory'
import './memory.css'

type Props = { userId: string; chat: string; turn: number; close: () => void; onNote: (path: string) => void
  /** Tells Kami in the chat, which learns from it. False when it could not be sent. */
  tell: (text: string, tapped: number) => Promise<boolean> }

/** The notes that entered one reply, and why. */
export function WhyThis({ userId, chat, turn, close, onNote, tell }: Props) {
  const { t } = useLocale(), dialog = useRef<HTMLDialogElement>(null)
  const calls = useMemo(() => memoryApi((path, init) => request(path, init, userId)), [userId])
  const [used, setUsed] = useState<UsedNote[]>(), [incomplete, setIncomplete] = useState(false), [problem, setProblem] = useState(''), [busy, setBusy] = useState(false), [attempt, setAttempt] = useState(0)
  useEffect(() => { dialog.current?.showModal() }, [])
  useEffect(() => {
    let open = true
    setProblem('')
    calls.recall(chat, turn).then(records => { if (open) { setUsed(usedNotes(records)); setIncomplete(records.some(record => record.result.failure)) } }, () => { if (open) setProblem('Could not load the notes.') })
    return () => { open = false }
  }, [calls, chat, turn, attempt])
  async function drop(note: UsedNote, tapped: number) {
    setBusy(true); setProblem('')
    if (await tell(t('“{title}” ({path}) is not relevant here.', { title: note.title, path: note.path }), tapped)) close()
    else { setBusy(false); setProblem('Could not send this to Kami. Try again.') }
  }
  return <dialog ref={dialog} className="board-dialog why-dialog" aria-label={t('Why this?')} onCancel={event => { event.preventDefault(); close() }} onClick={event => { if (event.target === event.currentTarget) close() }}>
    <div className="board-dialog-body"><header><h2>{t('Why this?')}</h2><button type="button" className="icon-button" aria-label={t('Close')} onClick={close}><X size={18} /></button></header>
      {problem && <p className="feedback" role="alert">{t(problem)} {!used && <button type="button" className="text-button" onClick={() => setAttempt(value => value + 1)}>{t('Retry')}</button>}</p>}
      {!used ? !problem && <LoaderCircle className="spinner" aria-label={t('Loading…')} /> : used.length ? <><p>{t('These notes were there for this reply.')}</p>
        <ul className="why-notes">{used.map(note => <li key={note.path}>
          <div>{note.note ? <button type="button" className="why-title" onClick={() => { close(); onNote(note.path) }}>{note.title}</button> : <strong>{note.title}</strong>}<small>{t(note.reason)}</small></div>
          <button type="button" className="text-button" aria-label={t('Not relevant here: {title}', { title: note.title })} disabled={busy} onClick={event => void drop(note, event.timeStamp)}>{t('Not relevant here')}</button>
        </li>)}</ul></> : <p>{t('No notes were used for this reply.')}</p>}
      {incomplete && <p className="memory-empty">{t('Some notes could not be looked up for this reply.')}</p>}
    </div>
  </dialog>
}

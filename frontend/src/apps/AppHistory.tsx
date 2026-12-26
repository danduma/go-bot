import { useEffect, useState } from 'react'
import { History, Undo2 } from 'lucide-react'
import type { WaitingList } from '../agents/waiting'
import { useLocale } from '../locale'
import type { AppRow } from './bridge'
import { useAppCache } from './cacheContext'
import { keptBuilds, restoreRecords, type KeptBuild } from './change'
import { changeText } from './changeText'
import { useAsked, useUndo } from './useChange'

/** Undo of an app's last change. `app` is the row of the list, so that it names the live build. */
export function UndoChange({ app }: { app: AppRow }) {
  const { language } = useLocale(), { undo, note, busy } = useUndo()
  return <>
    {app.undo && <button type="button" disabled={busy} onClick={() => void undo(app)}><Undo2 size={16} />{changeText(language, busy ? 'undoing' : 'undo')}</button>}
    {note && <p className="app-change-note" role={note === 'undone' ? 'status' : 'alert'}>{changeText(language, note)}</p>}
  </>
}

/** The kept builds of an app. Their copies of the records can be put back, which the owner approves on a card. */
export function AppVersions({ app, waiting, onRequest }: { app: AppRow; waiting: WaitingList; onRequest: (chat: string, id: string) => void }) {
  const { language } = useLocale(), cache = useAppCache()
  const [open, setOpen] = useState(false), [builds, setBuilds] = useState<KeptBuild[]>(), [failed, setFailed] = useState(false)
  const [busy, setBusy] = useState(false), [refused, setRefused] = useState(false)
  const asked = useAsked(waiting, () => {})
  useEffect(() => {
    if (!open) return
    let live = true
    setFailed(false)
    keptBuilds(cache.request, app.id).then(list => { if (live) setBuilds(list) }, () => { if (live) setFailed(true) })
    return () => { live = false }
  }, [open, cache, app.id, app.build])
  async function restore(build: KeptBuild) {
    setBusy(true); setRefused(false)
    try { asked.wait(await restoreRecords(cache.request, app.id, build.id)) } catch { setRefused(true) }
    finally { setBusy(false) }
  }
  const when = (value: string) => new Date(value).toLocaleString(language, { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' })
  return <div className="app-versions">
    <button type="button" aria-expanded={open} onClick={() => setOpen(!open)}><History size={16} />{changeText(language, 'versions')}</button>
    {open && <div className="app-versions-list">
      {builds && builds.length > 0 && <p>{changeText(language, 'restoreNote')}</p>}
      {asked.pending && <div role="status"><p>{changeText(language, 'waiting')}</p><button type="button" className="app-inline-action" onClick={() => onRequest(asked.pending!.chat, asked.pending!.id)}>{changeText(language, 'show')}</button></div>}
      {refused && <p role="alert">{changeText(language, 'restoreFailed')}</p>}
      {builds && <ul>{builds.map(build => <li key={build.id}>
        <span><time dateTime={build.publishedAt}>{when(build.publishedAt)}</time>{(build.live || build.undoneAt) && <small>{changeText(language, build.live ? 'live' : 'wasUndone')}</small>}</span>
        <button type="button" className="app-inline-action" disabled={busy || Boolean(asked.pending)} aria-label={changeText(language, 'restore') + ': ' + when(build.recordsAt)} onClick={() => void restore(build)}>{changeText(language, 'restore')}</button>
      </li>)}</ul>}
      {builds?.length === 0 && <p>{changeText(language, 'none')}</p>}
      {failed && <p role="alert">{changeText(language, 'versionsFailed')}</p>}
    </div>}
  </div>
}

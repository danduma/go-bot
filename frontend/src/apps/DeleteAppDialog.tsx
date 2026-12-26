import { useEffect, useRef } from 'react'
import type { SavedApproval } from '../chat/cards/approval'
import { useLocale } from '../locale'
import type { AppRow } from './bridge'
import { changeText } from './changeText'

const deleteAppCopy = 'This will permanently delete this app, its saved data, project files and uploaded files. This cannot be undone.'
export function DeleteAppDialog({ app, asked, busy, error, t, onCancel, onDelete, onRequest }: {
  /** The request that waits for the owner, after Delete was pressed. */
  asked?: SavedApproval; onRequest: (chat: string, id: string) => void
  app: AppRow; busy: boolean; error: string; t: (text: string) => string; onCancel: () => void; onDelete: () => void
}) {
  const { language } = useLocale()
  const dialog = useRef<HTMLDialogElement>(null)
  useEffect(() => {
    const opener = document.activeElement
    dialog.current?.showModal()
    return () => {
      const trigger = document.querySelector<HTMLButtonElement>(`[data-app-menu="${app.id}"]`)
      if (trigger) trigger.focus()
      else if (opener instanceof HTMLElement && opener.isConnected) opener.focus()
    }
  }, [app.id])
  return <dialog ref={dialog} className="app-delete-dialog" aria-labelledby="app-delete-title" aria-describedby="app-delete-copy" onCancel={event => { event.preventDefault(); if (!busy) onCancel() }}>
    <h2 id="app-delete-title">{asked ? changeText(language, 'waiting') : t('Delete app?')}</h2>
    <p className="app-delete-name">{app.title}</p>
    <p id="app-delete-copy" role={asked && 'status'}>{asked ? changeText(language, 'waitingDelete') : t(deleteAppCopy)}</p>
    {error && <p role="alert" className="feedback">{t(error)}</p>}
    {asked ? <div className="app-delete-buttons"><button type="button" onClick={onCancel}>{changeText(language, 'close')}</button><button type="button" autoFocus onClick={() => onRequest(asked.chat, asked.id)}>{changeText(language, 'show')}</button></div>
    : <div className="app-delete-buttons"><button type="button" autoFocus disabled={busy} onClick={onCancel}>{t('Cancel')}</button><button type="button" className="app-destructive-button" disabled={busy} onClick={onDelete}>{t(busy ? 'Deleting…' : 'Delete app')}</button></div>}
  </dialog>
}

import { useEffect, useRef } from 'react'
import type { AppRow } from './bridge'

const deleteAppCopy = 'This will permanently delete this app, its saved data, project files and uploaded files. This cannot be undone.'
export function DeleteAppDialog({ app, busy, error, t, onCancel, onDelete }: {
  app: AppRow; busy: boolean; error: string; t: (text: string) => string; onCancel: () => void; onDelete: () => void
}) {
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
    <h2 id="app-delete-title">{t('Delete app?')}</h2>
    <p className="app-delete-name">{app.title}</p>
    <p id="app-delete-copy">{t(deleteAppCopy)}</p>
    {error && <p role="alert" className="feedback">{t(error)}</p>}
    <div className="app-delete-buttons"><button type="button" autoFocus disabled={busy} onClick={onCancel}>{t('Cancel')}</button><button type="button" className="app-destructive-button" disabled={busy} onClick={onDelete}>{t(busy ? 'Deleting…' : 'Delete app')}</button></div>
  </dialog>
}

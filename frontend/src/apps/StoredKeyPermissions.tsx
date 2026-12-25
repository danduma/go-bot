import { useEffect, useState } from 'react'
import type { AppRequest } from './bridge'
import { fetchPermissions, saveFetchPermission, fetchPermissionCopy, type FetchPermission } from './fetchPermissions'
import { StoredKeyForm } from './StoredKeyForm'

/** This control belongs to the owner's menu, outside the app's frame. */
export function FetchPermissions({ id, language, request }: { id: string; language: string; request: AppRequest }) {
  const [open, setOpen] = useState(false), [rows, setRows] = useState<FetchPermission[]>(), [error, setError] = useState(false), [busy, setBusy] = useState(false)
  const copy = fetchPermissionCopy(language)
  useEffect(() => {
    if (!open) return
    let live = true
    setRows(undefined); setError(false)
    void fetchPermissions(request, id).then(value => { if (live) setRows(value) }, () => { if (live) setError(true) })
    return () => { live = false }
  }, [open, id, request])
  async function save(row: FetchPermission) {
    setBusy(true); setError(false)
    const next = { ...row, allowChanges: !row.allowChanges }
    try { await saveFetchPermission(request, id, next); setRows(value => value?.map(item => item.address === next.address ? next : item)) }
    catch { setError(true) }
    finally { setBusy(false) }
  }
  return <div>
    <button type="button" aria-expanded={open} onClick={() => setOpen(value => !value)}>{copy[0]}</button>
    {open && <div style={{ padding: 12, fontSize: 12 }}>
      {rows?.map(row => <label key={row.address} style={{ display: 'block', marginBottom: 12, overflowWrap: 'anywhere' }}>
        <span>{row.address}</span><br />
        <input type="checkbox" checked={row.allowChanges} disabled={busy} onChange={() => void save(row)} /> {copy[1]}
      </label>)}
      {rows?.length === 0 && <p>{copy[3]}</p>}
      {error && <p role="alert">{copy[2]}</p>}
      <StoredKeyForm id={id} language={language} request={request} onChange={value => { setRows(value); setError(false) }} />
    </div>}
  </div>
}

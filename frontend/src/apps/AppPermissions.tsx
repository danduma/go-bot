import { useEffect, useRef, useState } from 'react'
import type { AppRequest } from './bridge'
import { appGrants, appGrantsCopy, listAppConnectors, saveAppGrants, type AppGrants, type AppGrantsView, type ConnectorSummary } from './grants'
import './permissions.css'

/** Owner controls live outside the app's frame. */
export function AppPermissions({ id, language, request }: { id: string; language: string; request: AppRequest }) {
  const [open, setOpen] = useState(false), [busy, setBusy] = useState(false)
  return <div className="app-permissions">
    <button type="button" aria-expanded={open} disabled={busy} onClick={() => setOpen(value => !value)}>{appGrantsCopy(language).title}</button>
    {open && <PermissionControls key={id} id={id} language={language} request={request} busy={busy} setBusy={setBusy} />}
  </div>
}
function PermissionControls({ id, language, request, busy, setBusy }: { id: string; language: string; request: AppRequest; busy: boolean; setBusy: (busy: boolean) => void }) {
  const [view, setView] = useState<AppGrantsView>(), [connectors, setConnectors] = useState<ConnectorSummary[]>([])
  const [error, setError] = useState(false), [origin, setOrigin] = useState('')
  const generation = useRef(0), saving = useRef(false)
  const copy = appGrantsCopy(language)
  useEffect(() => {
    const current = ++generation.current
    setView(undefined); setError(false); setConnectors([]); setBusy(false); saving.current = false
    void appGrants(request, id).then(value => { if (generation.current === current) setView(value) }, () => { if (generation.current === current) setError(true) })
    void listAppConnectors(request).then(value => { if (generation.current === current) setConnectors(value) })
    return () => { generation.current++ }
  }, [id, request, setBusy])
  async function save(changes: Partial<AppGrants>): Promise<boolean> {
    if (!view || saving.current) return false
    const current = generation.current
    saving.current = true; setBusy(true); setError(false)
    try {
      const next = await saveAppGrants(request, id, { ...view, ...changes })
      if (generation.current !== current) return false
      setView(next)
      return true
    } catch { if (generation.current === current) setError(true); return false }
    finally { if (generation.current === current) { saving.current = false; setBusy(false) } }
  }
  return <div className="app-permission-controls" aria-busy={busy || (!view && !error)}>
    {!view && !error && <p role="status">{copy.loading}</p>}
    {view && <fieldset disabled={busy}>
      <label className="app-permission-check"><input type="checkbox" checked={view.allowAsk} onChange={event => void save({ allowAsk: event.target.checked })} /><span>{copy.allowAsk}</span></label>
      <label className="app-permission-check"><input type="checkbox" checked={view.allowJobs} onChange={event => void save({ allowJobs: event.target.checked })} /><span>{copy.allowJobs}</span></label>
      {!view.hasJobs && <p className="app-permission-note">{copy.noJobs}</p>}
      <h4>{copy.network}</h4>
      {view.declaredNetwork.length > 0 && <><p className="app-permission-note">{copy.declaredNetwork}</p><ul>{view.declaredNetwork.map(address => <li key={address}>{address}</li>)}</ul></>}
      <p className="app-permission-note">{copy.addedNetwork}</p>
      <ul>{view.networkOrigins.map(address => <li key={address} className="app-permission-origin"><span>{address}</span><button type="button" aria-label={copy.remove + ': ' + address} onClick={() => void save({ networkOrigins: view.networkOrigins.filter(value => value !== address) })}>{copy.remove}</button></li>)}</ul>
      <form onSubmit={event => {
        event.preventDefault()
        const address = origin.trim()
        if (address) void save({ networkOrigins: [...view.networkOrigins, address] }).then(saved => { if (saved) setOrigin('') })
      }}>
        <input aria-label={copy.addedNetwork} value={origin} placeholder={copy.originPlaceholder} inputMode="url" autoComplete="off" autoCapitalize="none" spellCheck={false} onChange={event => setOrigin(event.target.value)} />
        <button type="submit" disabled={!origin.trim()}>{copy.add}</button>
      </form>
      <h4>{copy.connections}</h4>
      {connectors.map(connector => <label key={connector.id} className="app-permission-check"><input type="checkbox" checked={view.connections.includes(connector.id)} onChange={event => void save({ connections: event.target.checked ? [...view.connections, connector.id] : view.connections.filter(value => value !== connector.id) })} /><span>{connector.name}<small>{[connector.service, connector.account].filter(Boolean).join(' · ')}</small></span></label>)}
      {connectors.length === 0 && <p className="app-permission-note">{copy.noConnections}</p>}
      <label className="app-permission-check"><input type="checkbox" checked={view.allowConnectionWrites} disabled={view.connections.length === 0} onChange={event => void save({ allowConnectionWrites: event.target.checked })} /><span>{copy.allowConnectionWrites}</span></label>
    </fieldset>}
    {error && <p role="alert">{copy.failed}</p>}
  </div>
}

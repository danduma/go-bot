import { useCachedApp, useAppCache } from './cacheContext'
import { DeleteAppDialog } from './DeleteAppDialog'
import { AppMarket } from './AppMarket'
import { AppDocument } from './AppDocument'
import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { ArrowLeft, BookOpen, Briefcase, Ellipsis, HeartPulse, Layers2, LayoutDashboard, Map, MessageCircle, Pin, RefreshCw, Search, ShoppingCart, ChessKnight, Wallet, Trash2 } from 'lucide-react'
import { appPath, type AppRequest, type AppRow } from './bridge'
import { appIconName } from './icons'
import './apps.css'

const appIcons = { book: BookOpen, cart: ShoppingCart, dashboard: LayoutDashboard, layers: Layers2, map: Map, chess: ChessKnight, briefcase: Briefcase, wallet: Wallet, heart: HeartPulse }
type Props = {
  userId: string
  language: string
  request: AppRequest
  onCreate?: () => void
  headerActions?: ReactNode
  t: (text: string) => string
  selectedId?: string
  onSelect: (id?: string) => void
}
export function Apps({ userId, language, request, onCreate, headerActions, t, selectedId: selected, onSelect: setSelected }: Props) {
  const [deleting, setDeleting] = useState<AppRow>(), [deleteError, setDeleteError] = useState('')
  const [rowMenu, setRowMenu] = useState<{ row: AppRow; left: number; top: number }>()
  const rowMenuRef = useRef<HTMLDivElement>(null)
  const [market, setMarket] = useState(false)
  useEffect(() => { if (selected) setMarket(false) }, [selected])
  const [rows, setRows] = useState<AppRow[]>([]), [error, setError] = useState(''), [query, setQuery] = useState('')
  const [busy, setBusy] = useState(false), [refresh, setRefresh] = useState(0), [loading, setLoading] = useState(true)
  const cache = useAppCache()
  const [, redraw] = useState(0)
  useEffect(() => {
    if (!selected) return
    const unsubscribe = cache.subscribe(selected, () => redraw(n => n + 1))
    void cache.ensure(selected).catch(() => {})
    return unsubscribe
  }, [cache, selected])
  useEffect(() => cache.subscribe('@apps', () => {
    setRows(items => items.filter(row => !cache.isDeleted(row.id)))
    if (selected && cache.isDeleted(selected)) setSelected(undefined)
    setRefresh(value => value + 1)
  }), [cache, selected, setSelected])
  const actions = useRef<HTMLDetailsElement>(null)
  useEffect(() => { if (actions.current) actions.current.open = false }, [selected])
  useEffect(() => {
    let live = true
    async function load() {
      try {
        const result = await request<AppRow[]>('/v1/apps')
        if (live) { setRows(result); setError('') }
      } catch { if (live) setError('Could not load apps.') }
      finally { if (live) setLoading(false) }
    }
    void load()
    const timer = setInterval(load, 10000)
    return () => { live = false; clearInterval(timer) }
  }, [request, refresh])
  useEffect(() => {
    const outside = (event: PointerEvent) => {
      if (!rowMenuRef.current?.contains(event.target as Node) && !(event.target as Element).closest('[data-app-menu]')) setRowMenu(undefined)
      if (actions.current && !actions.current.contains(event.target as Node)) actions.current.open = false }
    document.addEventListener('pointerdown', outside)
    return () => document.removeEventListener('pointerdown', outside)
  }, [])
  const chosen = selected && !cache.isDeleted(selected) ? cache.get(selected).view?.app ?? rows.find(row => row.id === selected) : undefined
  const visible = rows.filter(row => !cache.isDeleted(row.id) && row.title.toLocaleLowerCase().includes(query.toLocaleLowerCase().trim()))
  async function update(row: AppRow, changes: Partial<AppRow>) {
    if (actions.current) actions.current.open = false
    setBusy(true)
    try {
      const next = await request<AppRow>(appPath(row.id), { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ ...row, ...changes }) })
      setRows(items => items.map(item => item.id === next.id ? next : item))
      void cache.refresh(row.id).catch(() => {})
      setRefresh(value => value + 1)
    } catch { setError('Could not update. Please retry.') }
    finally { setBusy(false) }
  }
  function confirmDelete(row: AppRow) {
    if (actions.current) actions.current.open = false
    setRowMenu(undefined); setDeleteError(''); setDeleting(row)
  }
  async function remove() {
    if (!deleting || busy) return
    setBusy(true); setDeleteError('')
    try { await cache.deleteApp(deleting.id); setDeleting(undefined) }
    catch { setDeleteError('Could not delete app. Please retry.') }
    finally { setBusy(false) }
  }
  return <div className={'apps-workspace' + (selected || market ? ' app-is-open' : '')}>
    <aside className="apps-catalog" aria-label={t('Apps')}>
      <div className="apps-heading"><h2>{t('Apps')}</h2><button type="button" className="icon-button" aria-label={t('Reload')} title={t('Reload')} onClick={() => { setRefresh(value => value + 1); if (selected) void cache.refresh(selected).catch(() => {}) }}><RefreshCw size={16} /></button></div>
      <div className="apps-market-nav"><button type="button" aria-pressed={!market} onClick={() => setMarket(false)}>{t('My apps')}</button><button type="button" aria-pressed={market} onClick={() => { setSelected(undefined); setMarket(true) }}>{t('App market')}</button></div>
      <label className="apps-search"><Search size={15} /><input value={query} onChange={event => setQuery(event.target.value)} placeholder={t('Search apps')} aria-label={t('Search apps')} /></label>
      <div className="apps-list" aria-busy={loading}>
        {visible.map(row => {
          const Icon = appIcons[appIconName(row.type)]
          return <div className="app-entry-row" key={row.id}><button type="button" className="app-entry" aria-current={selected === row.id ? 'page' : undefined} onClick={() => setSelected(row.id)}>
            <Icon size={19} strokeWidth={1.65} /><span className="app-entry-label">{row.title}</span>
            {row.pinned ? <Pin size={12} className="app-entry-status" aria-label={t('Pinned')} /> : !row.published ? <span className="app-entry-status">{t('Draft')}</span> : null}
          </button><button type="button" data-app-menu={row.id} className="icon-button app-entry-more" aria-label={t('App actions') + ': ' + row.title} aria-expanded={rowMenu?.row.id === row.id} onClick={event => {
            const rect = event.currentTarget.getBoundingClientRect()
            setRowMenu(current => current?.row.id === row.id ? undefined : { row, left: Math.min(rect.left, window.innerWidth - 204), top: Math.min(rect.bottom + 6, window.innerHeight - 128) })
          }}><Ellipsis size={18} /></button></div>
        })}
        {loading && !rows.length && <p className="apps-list-note">{t('Loading…')}</p>}
        {!loading && !visible.length && <p className="apps-list-note">{t(rows.length ? 'No matching apps.' : 'No apps yet.')}</p>}
        {error && <p className="apps-list-note feedback" role="alert">{t(error)} <button type="button" onClick={() => setRefresh(value => value + 1)}>{t('Retry')}</button></p>}
      </div>
    </aside>
    <section className="app-content" aria-label={chosen?.title || t('Apps')}>
      {market ? <>
        <header className="app-toolbar app-market-toolbar"><button type="button" className="icon-button app-catalog-back" aria-label={t('Back')} onClick={() => setMarket(false)}><ArrowLeft size={18} /></button><div className="app-toolbar-title"><Layers2 size={17} /><strong>{t('App market')}</strong></div>{headerActions}</header>
        <AppMarket request={request} userId={userId} language={language} t={t} onInstalled={() => setRefresh(value => value + 1)} />
      </> : <>
      <header className="app-toolbar">
        {chosen ? <>
          <button type="button" className="icon-button app-catalog-back" aria-label={t('Back')} onClick={() => setSelected(undefined)}><ArrowLeft size={18} /></button>
          <div className="app-toolbar-title"><Layers2 size={17} /><strong>{chosen.title}</strong>{!chosen.published && <span>{t('Draft')}</span>}</div>
          <details className="app-actions" ref={actions} onKeyDown={event => { if (event.key === 'Escape' && actions.current) { actions.current.open = false; actions.current.querySelector('summary')?.focus() } }}>
            <summary role="button" className="icon-button" aria-label={t('App actions')} title={t('App actions')}><Ellipsis size={20} /></summary>
            <div className="app-actions-menu">
              <button type="button" disabled={busy} onClick={() => void update(chosen, { pinned: !chosen.pinned })}><Pin size={16} />{t(chosen.pinned ? 'Unpin' : 'Pin')}</button>
              <button type="button" className="app-delete-action" disabled={busy} onClick={() => confirmDelete(chosen)}><Trash2 size={16} />{t('Delete app')}</button>
            </div>
          </details>
        </> : <div className="app-toolbar-title"><Layers2 size={17} /><strong>{t('Apps')}</strong></div>}
        {headerActions && <div className="workspace-header-actions">{headerActions}</div>}
      </header>
      {chosen ? <div key={chosen.id} className="app-view">
        {chosen.published ? <AppFrame key={chosen.id + ':' + chosen.published} id={chosen.id} title={chosen.title} request={request} t={t} />
          : <p className="apps-state-note">{t('This app is waiting for its first publication.')}</p>}
      </div> : <div className="apps-welcome"><div className="apps-welcome-mark"><Layers2 size={29} strokeWidth={1.2} /></div><h1>{t('A place for your everyday things')}</h1><p>{t('Choose an app, or ask Kami to create one in chat.')}</p>{onCreate && <button type="button" className="primary-button" onClick={onCreate}><MessageCircle size={16} />{t('Create in chat')}</button>}</div>}
      </>}
    </section>
    {rowMenu && <div ref={rowMenuRef} className="app-actions-menu app-row-menu" style={{ left: rowMenu.left, top: rowMenu.top }} onKeyDown={event => { if (event.key === 'Escape') { setRowMenu(undefined); document.querySelector<HTMLButtonElement>('.app-entry-more[aria-expanded="true"]')?.focus() } }}>
      <button type="button" autoFocus disabled={busy} onClick={() => { void update(rowMenu.row, { pinned: !rowMenu.row.pinned }); setRowMenu(undefined) }}><Pin size={16} />{t(rowMenu.row.pinned ? 'Unpin' : 'Pin')}</button>
      <button type="button" className="app-delete-action" disabled={busy} onClick={() => confirmDelete(rowMenu.row)}><Trash2 size={16} />{t('Delete app')}</button>
    </div>}
    {deleting && <DeleteAppDialog app={deleting} busy={busy} error={deleteError} t={t} onCancel={() => setDeleting(undefined)} onDelete={() => void remove()} />}
  </div>
}
export function AppFrame(props: { id: string; title: string; request: AppRequest; t: Props['t'] }) {
 return <CachedFrame id={props.id} t={props.t} />
}
function CachedFrame({ id, t }: { id: string; t: Props['t'] }) {
  const cache = useAppCache(), entry = useCachedApp(id)
  const request = useMemo(() => cache.pageRequest(id), [cache, id, entry.generation])
  if (entry.view?.html) return <AppDocument key={id + ':' + entry.generation} id={id} title={entry.view.app.title} html={entry.view.html} request={request} />
  return <div role={entry.error ? 'alert' : undefined}><p>{t(entry.error ? 'Could not open app.' : 'Loading…')}</p>{entry.error && <button type="button" className="text-button" onClick={() => void cache.refresh(id).catch(() => {})}>{t('Retry')}</button>}</div>
}

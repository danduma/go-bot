import { useCachedSpace, useSpaceCache } from './cacheContext'
import { DeleteSpaceDialog } from './DeleteSpaceDialog'
import { SpaceMarket } from './SpaceMarket'
import { SpaceDocument } from './SpaceDocument'
import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { ArrowLeft, BookOpen, Briefcase, Ellipsis, HeartPulse, Layers2, LayoutDashboard, Map, MessageCircle, Pin, RefreshCw, Search, ShoppingCart, ChessKnight, Wallet, Trash2 } from 'lucide-react'
import { spacePath, type SpaceRequest, type SpaceRow } from './bridge'
import { spaceIconName } from './icons'
import './spaces.css'

const spaceIcons = { book: BookOpen, cart: ShoppingCart, dashboard: LayoutDashboard, layers: Layers2, map: Map, chess: ChessKnight, briefcase: Briefcase, wallet: Wallet, heart: HeartPulse }
type Props = {
  userId: string
  language: string
  request: SpaceRequest
  onCreate?: () => void
  headerActions?: ReactNode
  t: (text: string) => string
  selectedId?: string
  onSelect: (id?: string) => void
}
export function Spaces({ userId, language, request, onCreate, headerActions, t, selectedId: selected, onSelect: setSelected }: Props) {
  const [deleting, setDeleting] = useState<SpaceRow>(), [deleteError, setDeleteError] = useState('')
  const [rowMenu, setRowMenu] = useState<{ row: SpaceRow; left: number; top: number }>()
  const rowMenuRef = useRef<HTMLDivElement>(null)
  const [market, setMarket] = useState(false)
  useEffect(() => { if (selected) setMarket(false) }, [selected])
  const [rows, setRows] = useState<SpaceRow[]>([]), [error, setError] = useState(''), [query, setQuery] = useState('')
  const [busy, setBusy] = useState(false), [refresh, setRefresh] = useState(0), [loading, setLoading] = useState(true)
  const cache = useSpaceCache()
  const [, redraw] = useState(0)
  useEffect(() => {
    if (!selected) return
    const unsubscribe = cache.subscribe(selected, () => redraw(n => n + 1))
    void cache.ensure(selected).catch(() => {})
    return unsubscribe
  }, [cache, selected])
  useEffect(() => cache.subscribe('@spaces', () => {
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
        const result = await request<SpaceRow[]>('/v1/spaces')
        if (live) { setRows(result); setError('') }
      } catch { if (live) setError('Could not load spaces.') }
      finally { if (live) setLoading(false) }
    }
    void load()
    const timer = setInterval(load, 10000)
    return () => { live = false; clearInterval(timer) }
  }, [request, refresh])
  useEffect(() => {
    const outside = (event: PointerEvent) => {
      if (!rowMenuRef.current?.contains(event.target as Node) && !(event.target as Element).closest('[data-space-menu]')) setRowMenu(undefined)
      if (actions.current && !actions.current.contains(event.target as Node)) actions.current.open = false }
    document.addEventListener('pointerdown', outside)
    return () => document.removeEventListener('pointerdown', outside)
  }, [])
  const chosen = selected && !cache.isDeleted(selected) ? cache.get(selected).view?.space ?? rows.find(row => row.id === selected) : undefined
  const visible = rows.filter(row => !cache.isDeleted(row.id) && row.title.toLocaleLowerCase().includes(query.toLocaleLowerCase().trim()))
  async function update(row: SpaceRow, changes: Partial<SpaceRow>) {
    if (actions.current) actions.current.open = false
    setBusy(true)
    try {
      const next = await request<SpaceRow>(spacePath(row.id), { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ ...row, ...changes }) })
      setRows(items => items.map(item => item.id === next.id ? next : item))
      void cache.refresh(row.id).catch(() => {})
      setRefresh(value => value + 1)
    } catch { setError('Could not update. Please retry.') }
    finally { setBusy(false) }
  }
  function confirmDelete(row: SpaceRow) {
    if (actions.current) actions.current.open = false
    setRowMenu(undefined); setDeleteError(''); setDeleting(row)
  }
  async function remove() {
    if (!deleting || busy) return
    setBusy(true); setDeleteError('')
    try { await cache.deleteSpace(deleting.id); setDeleting(undefined) }
    catch { setDeleteError('Could not delete space. Please retry.') }
    finally { setBusy(false) }
  }
  return <div className={'spaces-workspace' + (selected || market ? ' space-is-open' : '')}>
    <aside className="spaces-catalog" aria-label={t('Spaces')}>
      <div className="spaces-heading"><h2>{t('Spaces')}</h2><button type="button" className="icon-button" aria-label={t('Reload')} title={t('Reload')} onClick={() => { setRefresh(value => value + 1); if (selected) void cache.refresh(selected).catch(() => {}) }}><RefreshCw size={16} /></button></div>
      <div className="spaces-market-nav"><button type="button" aria-pressed={!market} onClick={() => setMarket(false)}>{t('My spaces')}</button><button type="button" aria-pressed={market} onClick={() => { setSelected(undefined); setMarket(true) }}>{t('Space market')}</button></div>
      <label className="spaces-search"><Search size={15} /><input value={query} onChange={event => setQuery(event.target.value)} placeholder={t('Search spaces')} aria-label={t('Search spaces')} /></label>
      <div className="spaces-list" aria-busy={loading}>
        {visible.map(row => {
          const Icon = spaceIcons[spaceIconName(row.type)]
          return <div className="space-entry-row" key={row.id}><button type="button" className="space-entry" aria-current={selected === row.id ? 'page' : undefined} onClick={() => setSelected(row.id)}>
            <Icon size={19} strokeWidth={1.65} /><span className="space-entry-label">{row.title}</span>
            {row.pinned ? <Pin size={12} className="space-entry-status" aria-label={t('Pinned')} /> : !row.published ? <span className="space-entry-status">{t('Draft')}</span> : null}
          </button><button type="button" data-space-menu={row.id} className="icon-button space-entry-more" aria-label={t('Space actions') + ': ' + row.title} aria-expanded={rowMenu?.row.id === row.id} onClick={event => {
            const rect = event.currentTarget.getBoundingClientRect()
            setRowMenu(current => current?.row.id === row.id ? undefined : { row, left: Math.min(rect.left, window.innerWidth - 204), top: Math.min(rect.bottom + 6, window.innerHeight - 128) })
          }}><Ellipsis size={18} /></button></div>
        })}
        {loading && !rows.length && <p className="spaces-list-note">{t('Loading…')}</p>}
        {!loading && !visible.length && <p className="spaces-list-note">{t(rows.length ? 'No matching spaces.' : 'No spaces yet.')}</p>}
        {error && <p className="spaces-list-note feedback" role="alert">{t(error)} <button type="button" onClick={() => setRefresh(value => value + 1)}>{t('Retry')}</button></p>}
      </div>
    </aside>
    <section className="space-content" aria-label={chosen?.title || t('Spaces')}>
      {market ? <>
        <header className="space-toolbar space-market-toolbar"><button type="button" className="icon-button space-catalog-back" aria-label={t('Back')} onClick={() => setMarket(false)}><ArrowLeft size={18} /></button><div className="space-toolbar-title"><Layers2 size={17} /><strong>{t('Space market')}</strong></div>{headerActions}</header>
        <SpaceMarket request={request} userId={userId} language={language} t={t} onInstalled={() => setRefresh(value => value + 1)} />
      </> : <>
      <header className="space-toolbar">
        {chosen ? <>
          <button type="button" className="icon-button space-catalog-back" aria-label={t('Back')} onClick={() => setSelected(undefined)}><ArrowLeft size={18} /></button>
          <div className="space-toolbar-title"><Layers2 size={17} /><strong>{chosen.title}</strong>{!chosen.published && <span>{t('Draft')}</span>}</div>
          <details className="space-actions" ref={actions} onKeyDown={event => { if (event.key === 'Escape' && actions.current) { actions.current.open = false; actions.current.querySelector('summary')?.focus() } }}>
            <summary role="button" className="icon-button" aria-label={t('Space actions')} title={t('Space actions')}><Ellipsis size={20} /></summary>
            <div className="space-actions-menu">
              <button type="button" disabled={busy} onClick={() => void update(chosen, { pinned: !chosen.pinned })}><Pin size={16} />{t(chosen.pinned ? 'Unpin' : 'Pin')}</button>
              <button type="button" className="space-delete-action" disabled={busy} onClick={() => confirmDelete(chosen)}><Trash2 size={16} />{t('Delete space')}</button>
            </div>
          </details>
        </> : <div className="space-toolbar-title"><Layers2 size={17} /><strong>{t('Spaces')}</strong></div>}
        {headerActions && <div className="workspace-header-actions">{headerActions}</div>}
      </header>
      {chosen ? <div key={chosen.id} className="space-view">
        {chosen.published ? <SpaceFrame key={chosen.id + ':' + chosen.published} id={chosen.id} title={chosen.title} request={request} t={t} />
          : <p className="spaces-state-note">{t('This space is waiting for its first publication.')}</p>}
      </div> : <div className="spaces-welcome"><div className="spaces-welcome-mark"><Layers2 size={29} strokeWidth={1.2} /></div><h1>{t('A place for your everyday things')}</h1><p>{t('Choose a space, or ask Kami to create one in chat.')}</p>{onCreate && <button type="button" className="primary-button" onClick={onCreate}><MessageCircle size={16} />{t('Create in chat')}</button>}</div>}
      </>}
    </section>
    {rowMenu && <div ref={rowMenuRef} className="space-actions-menu space-row-menu" style={{ left: rowMenu.left, top: rowMenu.top }} onKeyDown={event => { if (event.key === 'Escape') { setRowMenu(undefined); document.querySelector<HTMLButtonElement>('.space-entry-more[aria-expanded="true"]')?.focus() } }}>
      <button type="button" autoFocus disabled={busy} onClick={() => { void update(rowMenu.row, { pinned: !rowMenu.row.pinned }); setRowMenu(undefined) }}><Pin size={16} />{t(rowMenu.row.pinned ? 'Unpin' : 'Pin')}</button>
      <button type="button" className="space-delete-action" disabled={busy} onClick={() => confirmDelete(rowMenu.row)}><Trash2 size={16} />{t('Delete space')}</button>
    </div>}
    {deleting && <DeleteSpaceDialog space={deleting} busy={busy} error={deleteError} t={t} onCancel={() => setDeleting(undefined)} onDelete={() => void remove()} />}
  </div>
}
export function SpaceFrame(props: { id: string; title: string; request: SpaceRequest; t: Props['t'] }) {
 return <CachedFrame id={props.id} t={props.t} />
}
function CachedFrame({ id, t }: { id: string; t: Props['t'] }) {
  const cache = useSpaceCache(), entry = useCachedSpace(id)
  const request = useMemo(() => cache.pageRequest(id), [cache, id, entry.generation])
  if (entry.view?.html) return <SpaceDocument key={id + ':' + entry.generation} id={id} title={entry.view.space.title} html={entry.view.html} request={request} />
  return <div role={entry.error ? 'alert' : undefined}><p>{t(entry.error ? 'Could not open space.' : 'Loading…')}</p>{entry.error && <button type="button" className="text-button" onClick={() => void cache.refresh(id).catch(() => {})}>{t('Retry')}</button>}</div>
}

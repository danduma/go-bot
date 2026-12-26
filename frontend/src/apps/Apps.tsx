import type { WaitingList } from '../agents/waiting'
import { AppVersions, UndoChange } from './AppHistory'
import { changeText } from './changeText'
import { undoChange, useAsked } from './useChange'
import type { Language } from '../i18n/languages.cjs'
import './change.css'
import { FetchPermissions } from './StoredKeyPermissions'
import { AppPermissions } from './AppPermissions'
import { JobRuns } from './JobRuns'
import { ModelUse } from './ModelUse'
import { useApps, useCachedApp, useAppCache, useOpenApp } from './cacheContext'
import { DeleteAppDialog } from './DeleteAppDialog'
import { AppMarket } from './AppMarket'
import { AppDocument } from './AppDocument'
import { useCallback, useEffect, useMemo, useRef, useState, type CSSProperties, type ReactNode } from 'react'
import { ArrowLeft, Ellipsis, Layers2, MessageCircle, Pin, RefreshCw, Search, Trash2 } from 'lucide-react'
import { appPath, type AppRequest, type AppRow } from './bridge'
import { AppIcon } from './AppIcon'
import { AppTopic } from './AppTopic'
import { usePlaces } from './placesContext'
import { UnreadMark } from '../topics/ChatRow'
import { useTopics } from '../topics/useTopics'
import { placeText } from './placeText'
import { useChief } from '../bots/chief'
import { useLocale } from '../locale'
import { AppShell } from './shell'
import { ShellButtons, useShell } from './ShellView'
import { useWebEnvironment } from './useWebEnvironment'
import './apps.css'
import './places.css'

type Props = {
  userId: string
  language: Language
  waiting: WaitingList
  /** Shows a request that waits for the owner in its chat. */
  onRequest: (chat: string, id: string) => void
  /** Opens the app's own chat over the app, and may say something there. */
  onTalk: (app: AppRow, text?: string) => void
  request: AppRequest
  /** Begins a request for a new app in the Development topic. */
  onAsk?: (text: string) => void
  headerActions?: ReactNode
  t: (text: string) => string
  selectedId?: string
  onSelect: (id?: string) => void
}
export function Apps({ userId, language, waiting, onRequest, onTalk, request, onAsk, headerActions, t, selectedId: selected, onSelect: setSelected }: Props) {
  const [deleting, setDeleting] = useState<AppRow>(), [deleteError, setDeleteError] = useState('')
  const [rowMenu, setRowMenu] = useState<{ row: AppRow; left: number; top: number }>()
  const rowMenuRef = useRef<HTMLDivElement>(null)
  const [market, setMarket] = useState(false)
  useEffect(() => { if (selected) setMarket(false) }, [selected])
  const [updateError, setUpdateError] = useState(''), [query, setQuery] = useState(''), [busy, setBusy] = useState(false)
  const cache = useAppCache(), list = useApps(), rows = list.rows ?? [], loading = !list.rows && !list.error
  const error = updateError || (list.error ? 'Could not load apps.' : '')
  const reload = useCallback(() => { setUpdateError(''); void cache.apps(true).catch(() => {}) }, [cache])
  const [, redraw] = useState(0)
  useEffect(() => {
    if (!selected) return
    const unsubscribe = cache.subscribe(selected, () => redraw(n => n + 1))
    void cache.ensure(selected).catch(() => {})
    return unsubscribe
  }, [cache, selected])
  useEffect(() => cache.subscribe('@apps', () => {
    if (selected && cache.isDeleted(selected)) setSelected(undefined)
    setDeleting(row => row && cache.isDeleted(row.id) ? undefined : row)
    setRowMenu(menu => menu && cache.isDeleted(menu.row.id) ? undefined : menu)
  }), [cache, selected, setSelected])
  const actions = useRef<HTMLDetailsElement>(null)
  useEffect(() => { if (actions.current) actions.current.open = false }, [selected])
  useEffect(() => {
    const outside = (event: PointerEvent) => {
      if (!rowMenuRef.current?.contains(event.target as Node) && !(event.target as Element).closest('[data-app-menu]')) setRowMenu(undefined)
      if (actions.current && !actions.current.contains(event.target as Node)) actions.current.open = false }
    document.addEventListener('pointerdown', outside)
    return () => document.removeEventListener('pointerdown', outside)
  }, [])
  const chosen = selected && !cache.isDeleted(selected) ? cache.get(selected).view?.app ?? rows.find(row => row.id === selected) : undefined
  // An open page can show an earlier build than the live one, which Undo is about.
  const live = (app: AppRow) => rows.find(row => row.id === app.id) ?? app
  const shell = useMemo(() => new AppShell(), [selected]), page = useShell(shell)
  shell.fix = chosen?.chat ? () => { onTalk(chosen, changeText(language, 'fixRequest')); shell.clear('problem') } : undefined
  shell.undo = chosen && live(chosen).undo ? () => { void undoChange(cache, live(chosen)).then(note => shell.handle('ui.message', { text: changeText(language, note) })) } : undefined
  const look = selected ? cache.get(selected).view?.presentation : undefined
  const { colors } = useWebEnvironment(look), titleBar = look?.titleBar ?? 'standard'
  const chats = useTopics(), places = usePlaces(), topics = places.active(), { called } = useChief()
  const [wantedTopic, setTopic] = useState('')
  // An archived topic takes its filter with it.
  const topic = topics.some(item => item.slug === wantedTopic) ? wantedTopic : ''
  const home = !selected && !market
  const visible = rows.filter(row => !cache.isDeleted(row.id) && (!topic || row.topic === topic) && row.title.toLocaleLowerCase().includes(query.toLocaleLowerCase().trim()))
  async function update(row: AppRow, changes: Partial<AppRow>) {
    if (actions.current) actions.current.open = false
    setBusy(true); setUpdateError('')
    try {
      await cache.request<AppRow>(appPath(row.id), { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ ...row, ...changes }) })
    } catch { setUpdateError('Could not update. Please retry.') }
    finally { setBusy(false) }
  }
  function confirmDelete(row: AppRow) {
    if (actions.current) actions.current.open = false
    setRowMenu(undefined); setDeleteError(''); setDeleting(row)
  }
  const asked = useAsked(waiting, () => setDeleting(undefined))
  async function remove() {
    if (!deleting || busy) return
    setBusy(true); setDeleteError('')
    try {
      const approval = await cache.deleteApp(deleting.id)
      if (approval) asked.wait(approval)
      else setDeleting(undefined)
    }
    catch { setDeleteError('Could not delete app. Please retry.') }
    finally { setBusy(false) }
  }
  return <div className={'apps-workspace' + (selected || market ? ' app-is-open' : '')}>
    <aside className={'apps-catalog' + (home ? ' apps-home' : '')} aria-label={t('Apps')}>
      <div className="apps-heading">{home ? <h1 className="apps-home-title">{t('A place for your everyday things')}</h1> : <h2>{t('Apps')}</h2>}<button type="button" className="icon-button" aria-label={t('Reload')} title={t('Reload')} onClick={() => { reload(); if (selected) void cache.refresh(selected).catch(() => {}) }}><RefreshCw size={16} /></button>{home && headerActions && <div className="workspace-header-actions">{headerActions}</div>}</div>
      {home && <p className="apps-home-hint">{placeText(language, 'choose', called)}</p>}
      <div className="apps-market-nav"><button type="button" aria-pressed={!market} onClick={() => setMarket(false)}>{t('My apps')}</button><button type="button" aria-pressed={market} onClick={() => { setSelected(undefined); setMarket(true) }}>{t('App market')}</button></div>
      <label className="apps-search"><Search size={15} /><input value={query} onChange={event => setQuery(event.target.value)} placeholder={t('Search apps')} aria-label={t('Search apps')} /></label>
      {topics.length > 0 && <div className="apps-topics" role="group" aria-label={placeText(language, 'filter')}>
        {[{ slug: '', title: placeText(language, 'all') }, ...topics].map(item => <button key={item.slug} type="button" aria-pressed={topic === item.slug} title={item.title} onClick={() => setTopic(item.slug)}>{item.title}</button>)}
      </div>}
      {onAsk && <button type="button" className="apps-ask" onClick={() => onAsk(placeText(language, 'draft'))}><MessageCircle size={16} />{placeText(language, 'ask', called)}</button>}
      <div className="apps-list" aria-busy={loading}>
        {visible.map(row => <div className="app-entry-row" key={row.id}><button type="button" className="app-entry" aria-current={selected === row.id ? 'page' : undefined} onClick={() => setSelected(row.id)}>
            <AppIcon app={row} /><span className="app-entry-text"><span className="app-entry-label">{row.title}</span>{row.tile && <span className="app-entry-tile">{row.tile}</span>}</span>
            {row.chat && <UnreadMark count={chats.unread(row.chat)} />}
            {row.pinned ? <Pin size={12} className="app-entry-status" aria-label={t('Pinned')} /> : !row.published ? <span className="app-entry-status">{t('Draft')}</span> : null}
          </button><button type="button" data-app-menu={row.id} className="icon-button app-entry-more" aria-label={t('App actions') + ': ' + row.title} aria-expanded={rowMenu?.row.id === row.id} onClick={event => {
            const rect = event.currentTarget.getBoundingClientRect()
            setRowMenu(current => current?.row.id === row.id ? undefined : { row, left: Math.min(rect.left, window.innerWidth - 204), top: Math.min(rect.bottom + 6, window.innerHeight - 220) })
          }}><Ellipsis size={18} /></button></div>)}
        {loading && !rows.length && <p className="apps-list-note">{t('Loading…')}</p>}
        {!loading && !visible.length && <p className="apps-list-note">{topic && !query.trim() ? placeText(language, 'empty') : t(rows.length ? 'No matching apps.' : 'No apps yet.')}</p>}
        {error && <p className="apps-list-note feedback" role="alert">{t(error)} <button type="button" onClick={reload}>{t('Retry')}</button></p>}
      </div>
    </aside>
    <section className="app-content" aria-label={chosen?.title || t('Apps')}>
      {market ? <>
        <header className="app-toolbar app-market-toolbar"><button type="button" className="icon-button app-catalog-back" aria-label={t('Back')} onClick={() => setMarket(false)}><ArrowLeft size={18} /></button><div className="app-toolbar-title"><Layers2 size={17} /><strong>{t('App market')}</strong></div>{headerActions}</header>
        <AppMarket request={request} language={language} t={t} onInstalled={reload} />
      </> : <>
      <header className={'app-toolbar' + (chosen ? ' app-toolbar-' + titleBar : '')} style={{ '--app-accent': colors.button, '--app-accent-text': colors.buttonText } as CSSProperties}>
        {chosen ? <>
          <button type="button" className={'icon-button app-catalog-back' + (page.back ? ' app-goes-back' : '')} aria-label={t('Back')} onClick={() => void shell.back().then(handled => { if (!handled) setSelected(undefined) })}><ArrowLeft size={18} /></button>
          <div className="app-toolbar-title"><Layers2 size={17} /><strong title={chosen.title}>{page.title || chosen.title}</strong>{!chosen.published && <span>{t('Draft')}</span>}</div>
          <ShellButtons shell={shell} />
          <details className="app-actions" ref={actions} onKeyDown={event => { if (event.key === 'Escape' && actions.current) { actions.current.open = false; actions.current.querySelector('summary')?.focus() } }}>
            <summary role="button" className="icon-button" aria-label={t('App actions')} title={t('App actions')}><Ellipsis size={20} /></summary>
            <div className="app-actions-menu">
              {chosen.chat && <button type="button" onClick={() => { actions.current!.open = false; onTalk(chosen) }}><MessageCircle size={16} />{changeText(language, 'change')}</button>}
              <UndoChange key={chosen.id + ':undo'} app={live(chosen)} />
              <AppVersions key={chosen.id + ':versions'} app={live(chosen)} waiting={waiting} onRequest={onRequest} />
              <AppTopic key={chosen.id + ':topic'} app={chosen} language={language} request={cache.request} t={t} />
              {live(chosen).market && <AppPermissions key={chosen.id + ':permissions'} id={chosen.id} language={language} request={cache.request} />}
              <FetchPermissions key={chosen.id} id={chosen.id} language={language} request={cache.request} />
              <JobRuns key={chosen.id + ':jobs'} id={chosen.id} language={language} request={cache.request} />
              <ModelUse key={chosen.id + ':use'} id={chosen.id} language={language} request={cache.request} />
              <button type="button" disabled={busy} onClick={() => void update(chosen, { pinned: !chosen.pinned })}><Pin size={16} />{t(chosen.pinned ? 'Unpin' : 'Pin')}</button>
              <button type="button" className="app-delete-action" disabled={busy} onClick={() => confirmDelete(chosen)}><Trash2 size={16} />{t('Delete app')}</button>
            </div>
          </details>
        </> : <div className="app-toolbar-title"><Layers2 size={17} /><strong>{t('Apps')}</strong></div>}
        {headerActions && <div className="workspace-header-actions">{headerActions}</div>}
      </header>
      {chosen ? <div key={chosen.id} className="app-view">
        {chosen.published ? <AppFrame key={chosen.id + ':' + chosen.published} id={chosen.id} title={chosen.title} request={request} t={t} shell={shell} />
          : <p className="apps-state-note">{t('This app is waiting for its first publication.')}</p>}
      </div> : null}
      </>}
    </section>
    {rowMenu && <div ref={rowMenuRef} className="app-actions-menu app-row-menu" style={{ left: rowMenu.left, top: rowMenu.top, maxHeight: `calc(100vh - ${rowMenu.top + 8}px)`, overflowY: 'auto' }} onKeyDown={event => { if (event.key === 'Escape') { setRowMenu(undefined); document.querySelector<HTMLButtonElement>('.app-entry-more[aria-expanded="true"]')?.focus() } }}>
      {rowMenu.row.chat && <button type="button" onClick={() => { onTalk(rowMenu.row); setRowMenu(undefined) }}><MessageCircle size={16} />{changeText(language, 'change')}</button>}
      <UndoChange key={rowMenu.row.id + ':undo'} app={live(rowMenu.row)} />
      <AppVersions key={rowMenu.row.id + ':versions'} app={live(rowMenu.row)} waiting={waiting} onRequest={onRequest} />
      <AppTopic key={rowMenu.row.id + ':topic'} app={rows.find(row => row.id === rowMenu.row.id) ?? rowMenu.row} language={language} request={cache.request} t={t} />
      {live(rowMenu.row).market && <AppPermissions key={rowMenu.row.id + ':permissions'} id={rowMenu.row.id} language={language} request={cache.request} />}
      <FetchPermissions key={rowMenu.row.id} id={rowMenu.row.id} language={language} request={cache.request} />
      <JobRuns key={rowMenu.row.id + ':jobs'} id={rowMenu.row.id} language={language} request={cache.request} />
      <ModelUse key={rowMenu.row.id + ':use'} id={rowMenu.row.id} language={language} request={cache.request} />
      <button type="button" autoFocus disabled={busy} onClick={() => { void update(rowMenu.row, { pinned: !rowMenu.row.pinned }); setRowMenu(undefined) }}><Pin size={16} />{t(rowMenu.row.pinned ? 'Unpin' : 'Pin')}</button>
      <button type="button" className="app-delete-action" disabled={busy} onClick={() => confirmDelete(rowMenu.row)}><Trash2 size={16} />{t('Delete app')}</button>
    </div>}
    {deleting && <DeleteAppDialog asked={asked.pending} onRequest={(chat, id) => { setDeleting(undefined); onRequest(chat, id) }} app={deleting} busy={busy} error={deleteError} t={t} onCancel={() => setDeleting(undefined)} onDelete={() => void remove()} />}
  </div>
}
export function AppFrame(props: { id: string; title: string; request: AppRequest; t: Props['t']; shell?: AppShell }) {
 return <CachedFrame id={props.id} t={props.t} shell={props.shell} />
}
function CachedFrame({ id, t, shell }: { id: string; t: Props['t']; shell?: AppShell }) {
  const cache = useAppCache(), entry = useCachedApp(id)
  useOpenApp(id)
  const request = useMemo(() => cache.pageRequest(id), [cache, id, entry.generation])
  const { language } = useLocale()
  if (entry.view?.html) return <>{entry.newer && <div className="app-update" role="status"><button type="button" onClick={() => void cache.refresh(id).catch(() => {})}>{changeText(language, 'ready')}</button></div>}<AppDocument key={id + ':' + entry.generation} id={id} title={entry.view.app.title} build={entry.view.app.build} html={entry.view.html} request={request} look={entry.view.presentation} shell={shell} /></>
  return <div role={entry.error ? 'alert' : undefined}><p>{t(entry.error ? 'Could not open app.' : 'Loading…')}</p>{entry.error && <button type="button" className="text-button" onClick={() => void cache.refresh(id).catch(() => {})}>{t('Retry')}</button>}</div>
}

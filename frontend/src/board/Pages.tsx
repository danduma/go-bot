import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { Briefcase, CalendarDays, CircleDollarSign, Compass, EllipsisVertical, Gauge, Heart, LoaderCircle, MessageCircle, Plus, RefreshCw, Sparkles, ThumbsDown, ThumbsUp, Users, X } from 'lucide-react'
import { APIError, getProactiveSettings, request, saveProactiveSettings } from '../api/controller'
import { MarkdownText } from '../chat/MarkdownText'
import { HarnessAvatar } from '../HarnessAvatar'
import { useLocale } from '../locale'
import { attachmentPath, boardApi, goalCategories, goalMessage, ideaSections, postMessage, validDue, type Board, type BoardPage, type Goal, type GoalInput, type Media, type Post } from './board'

export const boardTitles = { feed: 'Feed', ideas: 'Ideas', goals: 'Goals', library: 'Library' } as const
const categoryIcons = { health: Heart, relationships: Users, finance: CircleDollarSign, career: Briefcase, interests: Compass, productivity: Gauge, other: Sparkles }
type Ask = (text: string, send?: boolean) => void

function useBoard(userId: string) {
  const calls = useMemo(() => boardApi((path, init) => request(path, init, userId)), [userId])
  const [board, setBoard] = useState<Board>(), [error, setError] = useState(''), [off, setOff] = useState(false)
  const load = useCallback(async () => {
    try { setBoard(await calls.load()); setError('') } catch { setError('Could not load this page.') }
  }, [calls])
  const running = board?.running ?? false
  useEffect(() => {
    void load()
    getProactiveSettings(userId).then(status => setOff(!status.enabled)).catch(() => {})
    const timer = window.setInterval(() => { if (!document.hidden) void load() }, running ? 4000 : 20000)
    return () => window.clearInterval(timer)
  }, [load, running, userId])

  /** Shows a change at once and returns to the saved state if it fails. */
  async function change(preview: (board: Board) => Board, save: () => Promise<unknown>) {
    setBoard(current => current && preview(current))
    try { await save(); setError(''); return true } catch { setError('Could not save. Try again.'); await load(); return false }
  }
  async function refresh() {
    try { await calls.refresh(); setBoard(current => current && { ...current, running: true }) }
    catch (issue) { if (issue instanceof APIError && issue.message === 'proactive_disabled') setOff(true); else setError('Could not save. Try again.') }
  }
  async function turnOn() {
    try { await saveProactiveSettings(userId, true); setOff(false); setBoard(current => current && { ...current, running: true }) } catch { setError('Could not save. Try again.') }
  }
  return { board, calls, error, off, load, change, refresh, turnOn }
}
type State = ReturnType<typeof useBoard>
type PageProps = { state: State & { board: Board }; ask: Ask }

export function BoardView({ userId, page, ask }: { userId: string; page: BoardPage; ask: Ask }) {
  const { t } = useLocale()
  const state = useBoard(userId)
  const { board, error, off } = state
  const written = page === 'feed' || page === 'ideas'
  const loaded = board && { ...state, board }
  return <div className="board page-enter">
    <HarnessAvatar className="board-avatar" />
    <header className="board-head"><h1>{t(boardTitles[page])}</h1>
      {written && !off && board && (board.running ? <span className="board-meta" role="status"><LoaderCircle size={15} className="spinner" /> {t('Updating…')}</span>
        : <button type="button" className="icon-button" aria-label={t('Update now')} title={t('Update now')} onClick={() => void state.refresh()}><RefreshCw size={17} /></button>)}
    </header>
    {error && <p className="feedback" role="alert">{t(error)}</p>}
    {written && off && <div className="board-notice"><p>{t('Go Bot writes this page while proactive assistance is on.')}</p><button type="button" className="primary-button" onClick={() => void state.turnOn()}>{t('Turn on')}</button></div>}
    {!loaded ? !error && <LoaderCircle className="spinner board-loading" /> : page === 'feed' ? <Feed state={loaded} ask={ask} /> : page === 'ideas' ? <Ideas state={loaded} ask={ask} />
      : page === 'goals' ? <Goals state={loaded} ask={ask} /> : <Library userId={userId} media={loaded.board.media} />}
  </div>
}

function Dialog({ title, close, children }: { title: string; close: () => void; children: ReactNode }) {
  const { t } = useLocale()
  const dialog = useRef<HTMLDialogElement>(null)
  useEffect(() => { dialog.current?.showModal() }, [])
  return <dialog ref={dialog} className="board-dialog" aria-label={title} onClose={close} onClick={event => { if (event.target === dialog.current) dialog.current?.close() }}>
    <div className="board-dialog-body"><header><h2>{title}</h2><button type="button" className="icon-button" aria-label={t('Close')} onClick={() => dialog.current?.close()}><X size={18} /></button></header>{children}</div>
  </dialog>
}

function Feed({ state: { board, calls, change, refresh }, ask }: PageProps) {
  const { t, language } = useLocale()
  const [brief, setBrief] = useState(board.feedBrief)
  const rate = (post: Post, feedback: 'up' | 'down') => {
    const next = post.feedback === feedback ? '' : feedback
    void change(old => ({ ...old, feed: old.feed.map(row => row.id === post.id ? { ...row, feedback: next || undefined } : row) }), () => calls.rate(post.id, next))
  }
  return <>
    <form className="board-brief" onSubmit={event => { event.preventDefault(); void change(old => ({ ...old, feedBrief: brief.trim() }), () => calls.configure({ feedBrief: brief })).then(saved => { if (saved) void refresh() }) }}>
      <Sparkles size={17} aria-hidden="true" /><input aria-label={t('What do you want in your feed?')} placeholder={t('What do you want in your feed?')} value={brief} maxLength={2000} onChange={event => setBrief(event.target.value)} />
      {brief.trim() !== board.feedBrief && <button type="submit" className="text-button">{t('Save')}</button>}
    </form>
    {!board.feed.length && <p className="board-empty">{t('Nothing here yet. Go Bot adds posts each morning.')}</p>}
    {board.feed.map(post => <article key={post.id} className="board-post">
      <p className="board-meta">{[post.emoji, post.topic, new Date(post.createdAt).toLocaleString(language, { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' })].filter(Boolean).join('  ')}</p>
      <h2>{post.title}</h2>
      <div className="markdown"><MarkdownText text={post.body} /></div>
      {!!post.sources?.length && <div className="board-sources">{post.sources.map(source => <a key={source.url} href={source.url} target="_blank" rel="noreferrer">{source.title || source.url}</a>)}</div>}
      <div className="board-actions">
        <button type="button" className="icon-button" aria-label={t('More like this')} title={t('More like this')} aria-pressed={post.feedback === 'up'} onClick={() => rate(post, 'up')}><ThumbsUp size={17} fill={post.feedback === 'up' ? 'currentColor' : 'none'} /></button>
        <button type="button" className="icon-button" aria-label={t('Less like this')} title={t('Less like this')} aria-pressed={post.feedback === 'down'} onClick={() => rate(post, 'down')}><ThumbsDown size={17} fill={post.feedback === 'down' ? 'currentColor' : 'none'} /></button>
        <button type="button" className="text-button" onClick={() => ask(postMessage(post))}><MessageCircle size={16} /> {t('Discuss')}</button>
        <button type="button" className="icon-button board-remove" aria-label={t('Remove')} title={t('Remove')} onClick={() => void change(old => ({ ...old, feed: old.feed.filter(row => row.id !== post.id) }), () => calls.remove('feed', post.id))}><X size={16} /></button>
      </div>
    </article>)}
  </>
}

function Ideas({ state: { board, calls, change }, ask }: PageProps) {
  const { t } = useLocale()
  if (!board.ideas.length) return <p className="board-empty">{t('No ideas yet. Go Bot suggests things based on your chats and goals.')}</p>
  return <>{ideaSections(board.ideas).map(section => <section key={section.title}><h2>{section.title}</h2>
    <ul className="board-list">{section.items.map(idea => <li key={idea.id}>
      <button type="button" className="board-idea" title={t('Do it')} onClick={() => ask(idea.prompt, true)}><span className="board-emoji" aria-hidden="true">{idea.emoji || '💡'}</span><span><strong>{idea.title}</strong><small>{idea.detail}</small></span></button>
      <button type="button" className="icon-button" aria-label={t('Not interested') + ': ' + idea.title} title={t('Not interested')} onClick={() => void change(old => ({ ...old, ideas: old.ideas.filter(row => row.id !== idea.id) }), () => calls.remove('ideas', idea.id))}><X size={16} /></button>
    </li>)}</ul></section>)}</>
}

function Goals({ state: { board, calls, change, load }, ask }: PageProps) {
  const { t, language } = useLocale()
  const [all, setAll] = useState(false), [editing, setEditing] = useState<Goal | { category: string }>(), [menu, setMenu] = useState('')
  useEffect(() => {
    if (!menu) return
    const outside = (event: Event) => { if (!(event.target as Element).closest?.('.board-menu-anchor')) setMenu('') }
    const key = (event: KeyboardEvent) => { if (event.key === 'Escape') setMenu('') }
    document.addEventListener('pointerdown', outside); document.addEventListener('keydown', key)
    return () => { document.removeEventListener('pointerdown', outside); document.removeEventListener('keydown', key) }
  }, [menu])
  const open = board.goals.filter(goal => !goal.done), done = board.goals.filter(goal => goal.done)
  const toggle = (goal: Goal) => void change(old => ({ ...old, goals: old.goals.map(row => row.id === goal.id ? { ...row, done: !goal.done } : row) }), () => calls.updateGoal(goal.id, { done: !goal.done }))
  const row = (goal: Goal) => <li key={goal.id} className={goal.done ? 'board-goal done' : 'board-goal'}>
    <input type="checkbox" checked={goal.done} aria-label={goal.title} onChange={() => toggle(goal)} />
    <button type="button" className="board-goal-text" title={t('Work on this in chat')} onClick={() => ask(goalMessage(goal), true)}><strong>{goal.title}</strong>
      {(goal.progress || goal.detail) && <small>{goal.progress || goal.detail}</small>}
      {goal.due && !goal.done && <small className="board-due"><CalendarDays size={13} /> {t('Due {date}', { date: new Date(goal.due + 'T12:00:00').toLocaleDateString(language, { day: 'numeric', month: 'short' }) })}</small>}</button>
    <div className="board-menu-anchor"><button type="button" className="icon-button" aria-label={t('Edit goal') + ': ' + goal.title} aria-expanded={menu === goal.id} onClick={() => setMenu(menu === goal.id ? '' : goal.id)}><EllipsisVertical size={17} /></button>
      {menu === goal.id && <div className="board-menu" role="menu">
        <button type="button" role="menuitem" onClick={() => ask(goalMessage(goal), true)}>{t('Work on this in chat')}</button>
        <button type="button" role="menuitem" onClick={() => { setMenu(''); setEditing(goal) }}>{t('Edit goal')}</button>
        <button type="button" role="menuitem" onClick={() => { setMenu(''); toggle(goal) }}>{t(goal.done ? 'Track again' : 'Mark as done')}</button>
        <button type="button" role="menuitem" className="danger" onClick={() => { setMenu(''); void change(old => ({ ...old, goals: old.goals.filter(row => row.id !== goal.id) }), () => calls.remove('goals', goal.id)) }}>{t('Remove')}</button>
      </div>}</div>
  </li>
  return <>
    <h2 className="board-tracking"><span aria-hidden="true" />{t('Tracking')}</h2>
    {open.length ? <ul className="board-list">{(all ? open : open.slice(0, 5)).map(row)}</ul> : <p className="board-empty">{t('No goals yet. Pick a category or tell Go Bot in chat.')}</p>}
    {open.length > 5 && <button type="button" className="text-button" onClick={() => setAll(!all)}>{t(all ? 'Show less' : 'Show more')}</button>}
    <h2>{t('Create a goal')}</h2>
    <div className="board-categories">{goalCategories.map(({ id, label }) => { const Icon = categoryIcons[id]; return <button key={id} type="button" onClick={() => setEditing({ category: id })}><Icon size={20} strokeWidth={1.7} /><span>{t(label)}</span><Plus size={17} /></button> })}</div>
    {done.length > 0 && <details className="board-done"><summary>{t('Completed')} ({done.length})</summary><ul className="board-list">{done.map(row)}</ul></details>}
    {editing && <GoalDialog goal={editing} close={() => setEditing(undefined)} save={async input => { await ('id' in editing ? calls.updateGoal(editing.id, input) : calls.createGoal(input)); await load() }} />}
  </>
}

function GoalDialog({ goal, close, save }: { goal: Goal | { category: string }; close: () => void; save: (input: GoalInput) => Promise<void> }) {
  const { t } = useLocale()
  const existing = 'id' in goal ? goal : undefined
  const [title, setTitle] = useState(existing?.title ?? ''), [detail, setDetail] = useState(existing?.detail ?? ''), [due, setDue] = useState(existing?.due ?? '')
  const [category, setCategory] = useState(goal.category), [busy, setBusy] = useState(false), [error, setError] = useState('')
  return <Dialog title={t(existing ? 'Edit goal' : 'Create a goal')} close={close}><form onSubmit={event => {
    event.preventDefault(); setBusy(true); setError('')
    save({ title: title.trim(), detail: detail.trim(), due, category }).then(close, () => { setBusy(false); setError('Could not save. Try again.') })
  }}>
    <label>{t('What do you want to achieve?')}<input value={title} maxLength={120} required autoFocus onChange={event => setTitle(event.target.value)} /></label>
    <label>{t('Details')}<textarea rows={3} value={detail} maxLength={2000} onChange={event => setDetail(event.target.value)} /></label>
    <label>{t('Due {date}', { date: '' }).trim()}<input type="date" value={due} onChange={event => setDue(event.target.value)} /></label>
    <div className="board-chips" role="radiogroup">{goalCategories.map(({ id, label }) => <button key={id} type="button" role="radio" aria-checked={category === id} onClick={() => setCategory(id)}>{t(label)}</button>)}</div>
    {error && <p className="feedback" role="alert">{t(error)}</p>}
    <button type="submit" className="primary-button" disabled={busy || !title.trim() || !validDue(due)}>{t('Save')}</button>
  </form></Dialog>
}

function Library({ userId, media }: { userId: string; media: Media[] }) {
  const { t } = useLocale()
  const [open, setOpen] = useState<Media>()
  const source = (item: Media) => attachmentPath(item.id) + '?userId=' + encodeURIComponent(userId)
  return <><h2>{t('Pictures')}</h2>
    {!media.length && <p className="board-empty">{t('Nothing created yet.')}</p>}
    <div className="board-pictures">{media.map(item => <button key={item.id} type="button" title={item.prompt} onClick={() => setOpen(item)}><img src={source(item)} alt={item.prompt} loading="lazy" /></button>)}</div>
    {open && <Dialog title={t('Pictures')} close={() => setOpen(undefined)}><img className="board-picture" src={source(open)} alt={open.prompt} /><p className="board-meta">{open.prompt}</p><a className="text-button" href={source(open)} download>{t('Download')}</a></Dialog>}
  </>
}

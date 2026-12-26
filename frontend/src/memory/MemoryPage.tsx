import { useEffect, useRef, useState, useSyncExternalStore } from 'react'
import { ArrowLeft, LoaderCircle, Pencil, Search, Trash2 } from 'lucide-react'
import { MarkdownText } from '../chat/MarkdownText'
import { plainText } from '../chat/plainText'
import { useLocale } from '../locale'
import type { MemoryManager, NoteDraft } from './MemoryManager'
import { folders, hitLine } from './memory'
import './memory.css'

type Props = { manager: MemoryManager; path?: string; onOpen: (path?: string) => void }

/** What Kami remembers: the notes on one side and the open one on the other. A phone shows one of the two. */
export function MemoryPage({ manager, path, onOpen }: Props) {
  useEffect(() => { manager.open(path) }, [manager, path])
  useEffect(() => {
    // Kami, or another window, may have changed notes meanwhile.
    const look = () => { if (!document.hidden) void manager.refresh() }
    look()
    window.addEventListener('focus', look); document.addEventListener('visibilitychange', look)
    return () => { window.removeEventListener('focus', look); document.removeEventListener('visibilitychange', look) }
  }, [manager])
  return <div className={'memory page-enter' + (path ? ' memory-open' : '')}>
    <NoteList manager={manager} path={path} onOpen={onOpen} />
    <NotePane manager={manager} onOpen={onOpen} />
  </div>
}

function NoteList({ manager, path, onOpen }: Props) {
  const { t } = useLocale()
  useSyncExternalStore(manager.list.subscribe, manager.list.snapshot)
  const row = (note: { path: string; title: string }, line: string) => <li key={note.path}><button type="button" className="memory-row" aria-current={note.path === path ? 'true' : undefined} onClick={() => onOpen(note.path)}>
    <strong>{note.title}</strong>{line && <small>{plainText(line)}</small>}</button></li>
  return <section className="memory-list" aria-label={t('Notes')}>
    <h1 className="sr-only">{t('Memory')}</h1>
    <label className="memory-search"><Search size={16} aria-hidden="true" /><input type="search" aria-label={t('Search notes')} placeholder={t('Search notes')} value={manager.query} onChange={event => manager.search(event.target.value)} /></label>
    {manager.failed && <p className="feedback" role="alert">{t('Could not load the notes.')} <button type="button" className="text-button" onClick={() => void manager.refresh()}>{t('Retry')}</button></p>}
    {manager.searchFailed && <p className="feedback" role="alert">{t('Could not search the notes. Try again.')}</p>}
    {manager.found ? <><p className="sr-only" role="status">{t('Notes found: {count}', { count: manager.found.length })}</p>
      {manager.found.length ? <ul>{manager.found.map(hit => row(hit, hitLine(hit)))}</ul> : <p className="memory-empty">{t('No note has these words.')}</p>}</>
      : !manager.loaded ? !manager.failed && <LoaderCircle className="spinner memory-loading" aria-label={t('Loading…')} />
        : folders(manager.notes).map(folder => <section key={folder.id} aria-label={folder.topic ? folder.label : t(folder.label)}>
          <h2>{folder.topic ? folder.label : t(folder.label)}</h2><ul>{folder.notes.map(note => row(note, note.description))}</ul></section>)}
  </section>
}

function NotePane({ manager, onOpen }: Omit<Props, 'path'>) {
  const { t } = useLocale()
  useSyncExternalStore(manager.editor.subscribe, manager.editor.snapshot)
  const [deleting, setDeleting] = useState(false)
  const { note, draft, busy } = manager, shown = draft?.from ?? note
  useEffect(() => setDeleting(false), [manager.path])
  if (!manager.path) return <section className="memory-note memory-none"><p>{t('Choose a note to read it.')}</p></section>
  return <section className="memory-note" aria-label={shown?.title}>
    <button type="button" className="text-button memory-back" onClick={() => onOpen()}><ArrowLeft size={16} /> {t('All notes')}</button>
    {!shown ? manager.gone ? <p className="memory-empty" role="status">{t('This note is not there any more.')}</p>
      : manager.unreadable ? <p className="feedback" role="alert">{t('Could not load the note.')} <button type="button" className="text-button" onClick={() => manager.open(manager.path)}>{t('Retry')}</button></p>
        : <LoaderCircle className="spinner memory-loading" aria-label={t('Loading…')} />
      : <>
        <header><h2>{shown.title}</h2>{!draft && <div className="memory-actions">
          <button type="button" className="icon-button" aria-label={t('Edit note')} title={t('Edit note')} disabled={busy} onClick={() => manager.edit()}><Pencil size={17} /></button>
          {!shown.fixed && <button type="button" className="icon-button" aria-label={t('Delete note')} title={t('Delete note')} disabled={busy} onClick={() => setDeleting(true)}><Trash2 size={17} /></button>}
        </div>}</header>
        <p className="memory-path">{[shown.path, shown.starts && [shown.starts, shown.ends].filter((date, index, all) => date && all.indexOf(date) === index).join(' – ')].filter(Boolean).join(' · ')}</p>
        {manager.problem && <p className="feedback" role="alert">{t(manager.problem)}</p>}
        {draft ? <Editor key={manager.path} manager={manager} draft={draft} /> : note && <>
          {note.broken && <p className="memory-notice">{t('The first lines of this note cannot be read, so the whole file is shown.')}</p>}
          {note.broken ? <pre className="memory-raw">{note.text}</pre> : note.text ? <div className="markdown"><MarkdownText text={note.text} /></div> : <p className="memory-empty">{t('This note is empty.')}</p>}</>}
      </>}
    {deleting && note && <DeleteDialog title={note.title} busy={busy} close={() => setDeleting(false)} remove={async () => { const removed = await manager.remove(); setDeleting(false); if (removed) onOpen() }} />}
  </section>
}

function Editor({ manager, draft }: { manager: MemoryManager; draft: NoteDraft }) {
  const { t } = useLocale(), { newer, gone } = draft, { busy } = manager
  const text = useRef<HTMLTextAreaElement>(null)
  useEffect(() => { text.current?.focus() }, [])
  return <form className="memory-editor" onSubmit={event => { event.preventDefault(); void manager.save() }}>
    {newer && <p className="memory-notice" role="alert">{t('This note was changed elsewhere. Your text is not saved yet. Take over what you need, then save.')}</p>}
    {gone && <p className="memory-notice" role="alert">{t('This note was deleted elsewhere. Save to put your text back.')}</p>}
    <div className={newer ? 'memory-versions' : undefined}>
      <div className="memory-fields">
        <label>{t(newer ? 'Your version' : 'Text')}<textarea ref={text} rows={14} readOnly={busy} value={draft.text} onChange={event => manager.write({ text: event.target.value })} /></label>
        {!draft.from.broken && <label>{t('In short')}<input value={draft.description} maxLength={500} readOnly={busy} onChange={event => manager.write({ description: event.target.value })} /></label>}
      </div>
      {newer && <section className="memory-newer" aria-label={t('Newer version')}><h3>{t('Newer version')}</h3><div className="markdown"><MarkdownText text={newer.text} /></div></section>}
    </div>
    <div className="memory-buttons">
      <button type="submit" className="primary-button" disabled={busy}>{t(busy ? 'Saving…' : newer ? 'Save my version' : 'Save')}</button>
      <button type="button" className="text-button" disabled={busy} onClick={() => manager.discard()}>{t(newer ? 'Use the newer version' : 'Discard changes')}</button>
    </div>
  </form>
}

function DeleteDialog({ title, busy, close, remove }: { title: string; busy: boolean; close: () => void; remove: () => void }) {
  const { t } = useLocale(), dialog = useRef<HTMLDialogElement>(null)
  useEffect(() => { dialog.current?.showModal() }, [])
  return <dialog ref={dialog} className="archive-dialog" aria-labelledby="delete-note" onCancel={event => { event.preventDefault(); if (!busy) close() }}>
    <h2 id="delete-note">{t('Delete this note?')}</h2>
    <p>{t('“{title}” leaves the memory for good. What was said in your chats stays there.', { title })}</p>
    <div className="dialog-actions"><button type="button" disabled={busy} onClick={close}>{t('Cancel')}</button><button type="button" className="danger" disabled={busy} onClick={remove}>{t('Delete')}</button></div>
  </dialog>
}

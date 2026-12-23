import { useEffect, useId, useLayoutEffect, useRef, useState } from 'react'
import { BotAvatar } from './BotAvatar'
import type { Bot as Member } from './types'
import { changeMentionText, insertMention, mentionOptions, mentionQuery, type MentionDraft, type MentionOption, type Selection } from './mentions'

type Props = { draft: MentionDraft; onChange: (draft: MentionDraft) => void; members: Member[]; group: boolean; t: (text: string) => string }

export function MentionInput({ draft, onChange, members, group, t }: Props) {
  const input = useRef<HTMLTextAreaElement>(null), activeOption = useRef<HTMLButtonElement>(null)
  const [selection, setSelection] = useState<Selection>({ start: 0, end: 0 })
  const [focused, setFocused] = useState(false), [composing, setComposing] = useState(false)
  const composingRef = useRef(false)
  const beforeEdit = useRef<Selection>({ start: 0, end: 0 })
  const pendingCaret = useRef<number | undefined>(undefined)
  const [index, setIndex] = useState(0), [dismissed, setDismissed] = useState('')
  const listId = useId(), query = group ? mentionQuery(draft, selection) : undefined
  const signature = query ? `${query.start}:${query.end}:${query.query}` : ''
  const options = query ? mentionOptions(members, query.query) : []
  const open = Boolean(query && focused && !composing && signature !== dismissed)
  const selected = Math.min(index, Math.max(0, options.length - 1))
  useEffect(() => { setIndex(0); setDismissed('') }, [signature])
  useEffect(() => { if (open) activeOption.current?.scrollIntoView({ block: 'nearest' }) }, [open, selected])
  useLayoutEffect(() => {
    const caret = pendingCaret.current
    if (caret === undefined) return
    pendingCaret.current = undefined
    beforeEdit.current = { start: caret, end: caret }
    input.current?.focus(); input.current?.setSelectionRange(caret, caret)
  }, [draft])

  function choose(option: MentionOption) {
    if (!query) return
    const next = insertMention(draft, query, option)
    pendingCaret.current = next.caret
    onChange(next.draft); setSelection({ start: next.caret, end: next.caret }); setDismissed('')
  }

  return <div className="team-mention-input">
    {open && <div className="team-mention-menu" role="listbox" id={listId} aria-label={t('Mention a member')}>
      <div className="team-mention-menu-title">{t('Who should respond?')}</div>
      {options.length ? options.map((option, i) => <button type="button" role="option" id={`${listId}-${i}`} key={option.id} ref={i === selected ? activeOption : undefined} aria-selected={i === selected} className={i === selected ? 'selected' : ''} onMouseEnter={() => setIndex(i)} onPointerDown={event => { event.preventDefault(); choose(option) }} onClick={event => { if (event.detail === 0) choose(option) }}>
        <BotAvatar bot={members.find(member => member.id === option.id) ?? option} size={30} /><span><strong>{option.name}</strong><small>{option.description || t('No identity set')}</small></span>
      </button>) : <p className="team-mention-no-match">{t('No matching members')}</p>}
    </div>}
    <textarea ref={input} aria-label={t('Message')} role="combobox" aria-autocomplete="list" aria-expanded={open} aria-controls={open ? listId : undefined} aria-activedescendant={open && options.length ? `${listId}-${selected}` : undefined} placeholder={t(group ? 'Message the team, or @ a member…' : 'Message this Bot…')} value={draft.text}
      onFocus={() => setFocused(true)} onBlur={() => setFocused(false)}
      onSelect={event => { beforeEdit.current = { start: event.currentTarget.selectionStart, end: event.currentTarget.selectionEnd }; setSelection(beforeEdit.current) }}
      onBeforeInput={event => { beforeEdit.current = { start: event.currentTarget.selectionStart, end: event.currentTarget.selectionEnd } }}
      onChange={event => { onChange(changeMentionText(draft, event.target.value, beforeEdit.current)); beforeEdit.current = { start: event.target.selectionStart, end: event.target.selectionEnd }; setSelection(beforeEdit.current) }}
      onCompositionStart={() => { composingRef.current = true; setComposing(true) }}
      onCompositionEnd={event => { composingRef.current = false; setComposing(false); setSelection({ start: event.currentTarget.selectionStart, end: event.currentTarget.selectionEnd }) }}
      onKeyDown={event => {
        beforeEdit.current = { start: event.currentTarget.selectionStart, end: event.currentTarget.selectionEnd }
        if (event.nativeEvent.isComposing || composingRef.current) return
        if (open) {
          if (event.key === 'Escape') { event.preventDefault(); event.stopPropagation(); setDismissed(signature); return }
          if (options.length && (event.key === 'ArrowDown' || event.key === 'ArrowUp')) { event.preventDefault(); setIndex((selected + (event.key === 'ArrowDown' ? 1 : options.length - 1)) % options.length); return }
          if (options.length && (event.key === 'Enter' && !event.shiftKey || event.key === 'Tab' && !event.shiftKey)) { event.preventDefault(); choose(options[selected]); return }
        }
        if (event.key === 'Enter' && !event.shiftKey) { event.preventDefault(); event.currentTarget.form?.requestSubmit() }
      }} />
  </div>
}

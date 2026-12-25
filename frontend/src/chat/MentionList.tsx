import { useEffect, useLayoutEffect, useMemo, useRef, useState, type RefObject } from 'react'
import { Hash } from 'lucide-react'
import { AppIcon } from '../apps/AppIcon'
import { useKnownApps, usePlaces } from '../apps/placesContext'
import { placeText } from '../apps/placeText'
import { useLocale } from '../locale'
import { insertMention, mentionable, mentionAt, mentionChoices, type Mention } from './mentions'
import '../apps/places.css'

/** Completes `@` in the message box with the names of apps and topics. */
export function useMentions(text: string, write: (text: string) => void, box: RefObject<HTMLTextAreaElement | null>) {
  const apps = useKnownApps(), places = usePlaces()
  const all = useMemo(() => mentionable(apps, places.topics), [apps, places.topics])
  const [caret, setCaret] = useState(-1), [active, setActive] = useState(0), [dismissed, setDismissed] = useState(-1)
  const at = caret >= 0 && caret <= text.length ? mentionAt(text, caret) : undefined
  const choices = at && at.start !== dismissed ? mentionChoices(all, at.query) : []
  const query = at?.query
  useEffect(() => setActive(0), [query, at?.start])
  useEffect(() => { if (!at) setDismissed(-1) }, [!at])
  const placed = useRef(-1)
  useLayoutEffect(() => {
    if (placed.current < 0) return
    box.current?.focus({ preventScroll: true })
    box.current?.setSelectionRange(placed.current, placed.current)
    placed.current = -1
  }, [text, box])
  function choose(mention: Mention) {
    const next = insertMention(text, caret, mention)
    placed.current = next.caret
    setCaret(next.caret)
    write(next.text)
  }
  const selected = Math.min(active, choices.length - 1)
  return {
    choices, selected, choose,
    follow: (field: HTMLTextAreaElement) => setCaret(field.selectionStart === field.selectionEnd ? field.selectionStart : -1),
    close: () => setCaret(-1),
    /** Whether the list took the key. */
    key(key: string, shift: boolean) {
      if (!choices.length) return false
      if (key === 'ArrowDown' || key === 'ArrowUp') setActive((selected + (key === 'ArrowDown' ? 1 : choices.length - 1)) % choices.length)
      else if ((key === 'Enter' || key === 'Tab') && !shift) choose(choices[selected])
      else if (key === 'Escape') setDismissed(at!.start)
      else return false
      return true
    },
    field: { 'aria-autocomplete': 'list' as const, ...(choices.length && { 'aria-controls': 'mention-list', 'aria-activedescendant': 'mention-' + selected }) },
  }
}

export function MentionList({ mentions: { choices, selected, choose } }: { mentions: ReturnType<typeof useMentions> }) {
  const { language } = useLocale()
  if (!choices.length) return null
  return <ul id="mention-list" className="mention-list" role="listbox" aria-label={placeText(language, 'tag')}>
    {choices.map((item, index) => <li key={item.kind + ':' + item.id} id={'mention-' + index} role="option" aria-selected={index === selected}
      ref={node => { if (index === selected) node?.scrollIntoView({ block: 'nearest' }) }}
      onMouseDown={event => event.preventDefault() /* The message box keeps the focus. */} onClick={() => choose(item)}>
      {item.kind === 'app' ? <AppIcon app={{ type: item.type ?? 'other' }} size={17} /> : <Hash size={17} aria-hidden="true" />}
      <span>{item.name}</span><small>{placeText(language, item.kind)}</small>
    </li>)}
  </ul>
}

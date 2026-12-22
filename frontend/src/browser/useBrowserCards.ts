import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { SessionBrowserState, type BrowserEvents } from './store'
import type { Message } from '../chat/transcript'

export function browserAnchor(message?: Message) {
  return message?.blocks.at(-1)?.id ?? message?.id ?? null
}
export type BrowserPlacement = { key: string; after: string | null }

// Page-local placements never enter transcript data or browser connection logic.
export function useBrowserCards(events: BrowserEvents, active: boolean, after: string | null, scope: string) {
  const store = useMemo(() => new SessionBrowserState(scope, events.request), [scope, events])
  useEffect(() => events.subscribe(input => store.receive(input)), [events, store])
  const [cards, setCards] = useState<BrowserPlacement[]>([])
  const anchor = useRef(after)
  anchor.current = after
  const dismissed = useRef(new Map<string, string>())
  useEffect(() => { setCards([]); dismissed.current.clear() }, [scope])
  useEffect(() => {
    if (!active) return
    const stop = store.onOperation(event => {
      if (dismissed.current.get(event.key) === event.id) return
      dismissed.current.delete(event.key)
      setCards(previous => previous.some(card => card.key === event.key) ? previous : [...previous, { key: event.key, after: anchor.current }])
    })
    return stop
  }, [store, active, scope])
  useEffect(() => store.subscribe(() => setCards(previous => previous.every(card => store.get(card.key)) ? previous : previous.filter(card => store.get(card.key)))), [store])
  const dismiss = useCallback((key: string) => {
    const last = store.get(key)?.latestOperation
    if (last) dismissed.current.set(key, last.id)
    setCards(previous => previous.filter(card => card.key !== key))
  }, [store])
  const anchors = useMemo(() => new Set(cards.map(card => card.after).filter((key): key is string => key !== null)), [cards])
  return { store, cards, anchors, dismiss }
}

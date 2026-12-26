import { useEffect, useMemo, useState, type RefObject } from 'react'
import { saveOutcome } from '../api/controller'
import { mostlyShown, OpenedMessages, unpromptedReplies } from './opened'
import type { Message } from './transcript'

const steps = Array.from({ length: 21 }, (_, index) => index / 20)

/** Whether the owner is in this window. An app inside the page takes the focus from the window, but not from the document. */
export function useFocused() {
  const [focused, setFocused] = useState(() => document.hasFocus())
  useEffect(() => {
    const changed = () => setFocused(document.hasFocus())
    window.addEventListener('focus', changed)
    window.addEventListener('blur', changed)
    return () => { window.removeEventListener('focus', changed); window.removeEventListener('blur', changed) }
  }, [])
  return focused
}

/** Tells the Host which messages that Kami started were really on the screen. `watching` is
 *  false while the chat is covered, loading or offline. A window without the focus does not
 *  count, because the owner may be somewhere else. */
export function useOpened(userId: string, id: string | undefined, panel: RefObject<HTMLElement | null>, messages: Message[], drawn: Message[], places: ReadonlyMap<string, string>, watching: boolean) {
  const opened = useMemo(() => new OpenedMessages((chat, messageId) => saveOutcome(userId, chat, messageId, 'opened')), [userId])
  const focused = useFocused()
  const unprompted = useMemo(() => unpromptedReplies(messages, places), [messages, places])
  // A saved message can be drawn a little later, so only what is on the page now is watched.
  const wanted = drawn.map(message => places.get(message.id) ?? '').filter(place => unprompted.has(place)).join('\n')
  useEffect(() => {
    const root = panel.current
    if (!id || !root || !watching || !focused || !wanted) return
    const left = new Set(opened.left(id, wanted.split('\n')))
    if (!left.size) return
    const observer = new IntersectionObserver(entries => {
      for (const { target, boundingClientRect: message, rootBounds: view } of entries) {
        const place = (target as HTMLElement).dataset.place
        if (!place || !view || !mostlyShown(message.top, message.height, view.top, view.height)) continue
        observer.unobserve(target)
        void opened.seen(id, place)
      }
    }, { root, threshold: steps })
    for (const element of root.querySelectorAll<HTMLElement>('[data-place]')) if (left.has(element.dataset.place!)) observer.observe(element)
    return () => observer.disconnect()
  }, [opened, id, panel, wanted, watching, focused])
}

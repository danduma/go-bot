import { useEffect, useMemo, useRef, type ComponentRef, type RefObject } from 'react'
import type { View } from 'react-native'
import { mostlyShown, OpenedMessages, unpromptedReplies } from '../../frontend/src/chat/opened'
import type { Message } from '../../frontend/src/chat/transcript'
import type { Controller } from './api'

type Frame = ComponentRef<typeof View>

/** Tells the Host which messages that Kami started were really on the screen. `watching` is
 *  false while the app is in the background or the chat is covered, loading or offline.
 *  Call `check` after everything that moves the messages. */
export function useOpened(api: Controller, id: string, view: RefObject<Frame | null>, messages: Message[], places: ReadonlyMap<string, string>, watching: boolean) {
  const opened = useMemo(() => new OpenedMessages((chat, messageId) => api.outcome(chat, messageId, 'opened')), [api])
  const frames = useRef(new Map<string, Frame>())
  const wanted = useMemo(() => unpromptedReplies(messages, places), [messages, places])
  const now = useRef({ id, wanted, watching })
  now.current = { id, wanted, watching }
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined)
  const calls = useMemo(() => ({
    frame: (place: string, frame: Frame | null) => { if (frame) frames.current.set(place, frame); else frames.current.delete(place) },
    check: () => {
      clearTimeout(timer.current)
      timer.current = setTimeout(() => {
        const { id, wanted, watching } = now.current
        const left = watching ? opened.left(id, wanted).filter(place => frames.current.has(place)) : []
        if (left.length) view.current?.measureInWindow((_x, viewTop, _width, viewHeight) => {
          for (const place of left) frames.current.get(place)?.measureInWindow((_x, top, _width, height) => {
            if (now.current.watching && now.current.id === id && height > 0 && mostlyShown(top, height, viewTop, viewHeight)) void opened.seen(id, place)
          })
        })
      }, 150)
    },
  }), [opened, view])
  useEffect(() => { if (watching) calls.check() }, [calls, wanted, watching])
  useEffect(() => () => clearTimeout(timer.current), [])
  return calls
}

import { createContext, useContext, useEffect, useState, type ComponentRef, type RefObject } from 'react'
import type { LayoutChangeEvent, ScrollView } from 'react-native'
import { useStable } from '../../../frontend/src/useStable'
import { RequestFinder } from './requestFinder'

const Requests = createContext<RequestFinder | undefined>(undefined)
export const RequestPlaces = Requests.Provider

/** Tells the chat where the card of this request is. The card must stand directly in the thread. */
export function useRequestPlace(id?: string) {
  const finder = useContext(Requests)
  useEffect(() => id ? () => finder?.gone(id) : undefined, [finder, id])
  return id && finder ? (event: LayoutChangeEvent) => finder.placed(id, event.nativeEvent.layout.y) : undefined
}

/** `above` is the height of what floats over the top of the chat. `jumped` hears where the chat was moved to. */
export function useReveal(scroll: RefObject<ComponentRef<typeof ScrollView> | null>, wanted: string | undefined, above: number, found: () => void, jumped?: (y: number) => void) {
  const show = useStable((y: number) => { requestAnimationFrame(() => { const top = Math.max(0, y - above); scroll.current?.scrollTo({ y: top, animated: false }); jumped?.(top) }) })
  const done = useStable(found), [finder] = useState(() => new RequestFinder(show, done))
  useEffect(() => { finder.want(wanted) }, [finder, wanted])
  return finder
}

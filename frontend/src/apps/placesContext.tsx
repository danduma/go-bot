import { createContext, useContext, useEffect, useSyncExternalStore } from 'react'
import { AppCacheContext } from './cacheContext'
import { Places, type PlacesView } from './places'
import type { AppRow } from './bridge'

// Without a provider there are no topics: a page on its own still shows its apps.
export const PlacesContext = createContext<PlacesView>(new Places(async () => { throw Error('Topics unavailable') }))

export function usePlaces() {
  const places = useContext(PlacesContext)
  useSyncExternalStore(places.subscribe, places.snapshot, places.snapshot)
  return places
}
const nothing = () => () => {}
const noRows: AppRow[] = []
/** The apps as they are known, without asking for them. */
export function useKnownApps(): AppRow[] {
  const cache = useContext(AppCacheContext)
  return useSyncExternalStore(cache ? listener => cache.subscribe('@apps', listener) : nothing, () => cache?.list.rows ?? noRows, () => noRows)
}
/** Pinned apps for a chat: a topic's own in its chats, and those without a topic in the main chat. */
export function usePinnedApps(chat: string, main: boolean) {
  const places = usePlaces(), rows = useKnownApps()
  useEffect(() => { places.open(main ? '' : chat) }, [places, chat, main])
  const topic = main ? '' : places.topicOf(chat)
  if (!main && !topic) return []
  return rows.filter(row => row.pinned && row.published && (row.topic ?? '') === topic)
}

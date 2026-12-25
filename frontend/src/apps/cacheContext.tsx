import { createContext, useCallback, useContext, useEffect, useSyncExternalStore } from 'react'
import type { AppCache } from './cache'

export const AppCacheContext = createContext<AppCache | undefined>(undefined)
export function useAppCache() {
  const cache = useContext(AppCacheContext)
  if (!cache) throw Error('App cache provider is required')
  return cache
}
export function useCachedApp(id: string) {
  const cache = useAppCache()
  const subscribe = useCallback((fn: () => void) => cache.subscribe(id, fn), [cache, id])
  const read = useCallback(() => cache.get(id), [cache, id])
  const entry = useSyncExternalStore(subscribe, read)
  useEffect(() => { void cache.ensure(id).catch(() => {}) }, [cache, id])
  return entry
}
/** The account's apps, kept current by the Host stream. */
export function useApps() {
  const cache = useAppCache()
  const subscribe = useCallback((fn: () => void) => cache.subscribe('@apps', fn), [cache])
  const list = useSyncExternalStore(subscribe, () => cache.list)
  useEffect(() => { if (!cache.list.rows) void cache.apps().catch(() => {}) }, [cache])
  return list
}
/** For an open page: its newest build waits until the page is closed. */
export function useOpenApp(id: string) {
  const cache = useAppCache()
  useEffect(() => cache.hold(id), [cache, id])
}

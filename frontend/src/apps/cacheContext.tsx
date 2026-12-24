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

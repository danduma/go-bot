import { useEffect, useState, type ReactNode } from 'react'
import { ChiefStoreContext } from './chief'
import { ChiefStore } from './chiefStore'
export { useChief } from './chief'

const preferenceKey = 'kami.chief'
function saved() { try { return localStorage.getItem(preferenceKey) } catch { return null } }

export function ChiefProvider({ children }: { children: ReactNode }) {
  const [store] = useState(() => new ChiefStore(saved(), text => {
    try { localStorage.setItem(preferenceKey, text) } catch { /* Keep the choice for this window. */ }
  }))
  useEffect(() => {
    const changed = (event: StorageEvent) => { if (event.key === preferenceKey) store.receive(event.newValue) }
    window.addEventListener('storage', changed)
    return () => window.removeEventListener('storage', changed)
  }, [store])
  return <ChiefStoreContext.Provider value={store}>{children}</ChiefStoreContext.Provider>
}
/** Reports each time this page is shown again. */
export function onPageShown(listener: () => void) {
  const shown = () => { if (!document.hidden) listener() }
  document.addEventListener('visibilitychange', shown)
  return () => document.removeEventListener('visibilitychange', shown)
}

import { createContext, useContext, useEffect, useState, type ReactNode } from 'react'
import { companionId, defaultCompanion, type CompanionId } from './catalog'

const preferenceKey = 'kami.companion'
const Context = createContext({ id: defaultCompanion, select: (_id: CompanionId) => {} })

export function CompanionProvider({ children }: { children: ReactNode }) {
  const [id, setId] = useState(() => {
    try { return companionId(localStorage.getItem(preferenceKey)) } catch { return defaultCompanion }
  })
  function select(next: CompanionId) {
    setId(next)
    try { localStorage.setItem(preferenceKey, next) } catch { /* Keep the choice for this window. */ }
  }
  useEffect(() => {
    const changed = (event: StorageEvent) => { if (event.key === preferenceKey) setId(companionId(event.newValue)) }
    window.addEventListener('storage', changed)
    return () => window.removeEventListener('storage', changed)
  }, [])
  return <Context.Provider value={{ id, select }}>{children}</Context.Provider>
}

export const useCompanion = () => useContext(Context)

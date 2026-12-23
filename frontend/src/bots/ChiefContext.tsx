import { createContext, useContext, useEffect, useState, type ReactNode } from 'react'
import { readChief, writeChief, type Chief } from './looks'

const preferenceKey = 'kami.chief'
const Context = createContext<Chief & { save: (next: Chief) => void }>({ ...readChief(null), save: () => {} })

export function ChiefProvider({ children }: { children: ReactNode }) {
  const [chief, setChief] = useState(() => {
    try { return readChief(localStorage.getItem(preferenceKey)) } catch { return readChief(null) }
  })
  function save(next: Chief) {
    setChief(next)
    try { localStorage.setItem(preferenceKey, writeChief(next)) } catch { /* Keep the choice for this window. */ }
  }
  useEffect(() => {
    const changed = (event: StorageEvent) => { if (event.key === preferenceKey) setChief(readChief(event.newValue)) }
    window.addEventListener('storage', changed)
    return () => window.removeEventListener('storage', changed)
  }, [])
  return <Context.Provider value={{ ...chief, save }}>{children}</Context.Provider>
}
export const useChief = () => useContext(Context)

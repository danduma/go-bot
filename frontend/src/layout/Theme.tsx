import { createContext, useContext, useLayoutEffect, useState, type ReactNode } from 'react'
import { Moon, Sun } from 'lucide-react'
import { platform } from '../platform'
import { useLocale } from '../locale'

type Theme = 'light' | 'dark'
const Context = createContext<{ theme: Theme; setTheme: (theme: Theme) => void; toggle: () => void } | undefined>(undefined)
function initial(): Theme {
  try { return localStorage.getItem(platform.storage + '-theme') === 'dark' ? 'dark' : 'light' } catch { return 'light' }
}
export function ThemeProvider({ children }: { children: ReactNode }) {
  const [theme, setTheme] = useState(initial)
  useLayoutEffect(() => {
    document.documentElement.dataset.theme = theme
    document.querySelector('meta[name="theme-color"]')?.setAttribute('content', theme === 'dark' ? '#141416' : '#ffffff')
    try { localStorage.setItem(platform.storage + '-theme', theme) } catch { /* Storage can be disabled. */ }
  }, [theme])
  return <Context.Provider value={{ theme, setTheme, toggle: () => setTheme(value => value === 'light' ? 'dark' : 'light') }}>{children}</Context.Provider>
}
export function ThemeToggle() {
  const { t } = useLocale()
  const value = useContext(Context)!
  const label = t(value.theme === 'light' ? 'Switch to dark theme' : 'Switch to light theme')
  return <button type="button" className="icon-button theme-toggle" aria-label={label} title={label} onClick={value.toggle}>
    {value.theme === 'light' ? <Moon size={18} /> : <Sun size={18} />}
  </button>
}
export function ThemeChoice() {
  const { t } = useLocale(), { theme, setTheme } = useContext(Context)!
  return <div className="board-chips" role="radiogroup" aria-label={t('Appearance')}>{([['light', 'Light'], ['dark', 'Dark']] as const).map(([id, label]) =>
    <button key={id} type="button" role="radio" aria-checked={theme === id} onClick={() => setTheme(id)}>{t(label)}</button>)}</div>
}

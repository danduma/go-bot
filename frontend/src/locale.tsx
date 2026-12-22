import { createContext, useContext, useEffect, useMemo, useState, type ReactNode } from 'react'
import { Languages } from 'lucide-react'
import type { Language } from './i18n/languages.cjs'
import { loadDictionary } from './i18n/load'
import { messageIn, type Dictionary, type Values } from './i18n/text'
import { platform } from './platform'
import locale from './i18n/languages.cjs'

const { languages, resolveLanguage } = locale

const preferenceKey = () => platform.storage + '-language'

function initialLanguage(): Language {
  let saved: string | null = null
  try {
    saved = localStorage.getItem(preferenceKey())
  } catch {
    // A browser may disable storage for this origin.
  }
  return resolveLanguage(platform.systemLanguage ? [platform.systemLanguage] : navigator.languages?.length ? navigator.languages : [navigator.language], saved)
}

type Locale = {
  language: Language
  setLanguage: (language: Language) => void
  t: (message: string, values?: Values) => string
}

const LocaleContext = createContext<Locale | undefined>(undefined)

export function LocaleProvider({ children }: { children: ReactNode }) {
  const [wanted, setWanted] = useState(initialLanguage)
  // The page keeps its current language until the text of the next one is here.
  const [shown, setShown] = useState<{ language: Language; dictionary?: Dictionary } | undefined>(() => wanted === 'en' ? { language: wanted } : undefined)

  useEffect(() => {
    let stale = false
    loadDictionary(wanted).then(dictionary => { if (!stale) setShown(current => current?.language === wanted ? current : { language: wanted, dictionary }) },
      () => {
        if (stale) return
        // Back to the language on screen, so that the missing one can be chosen again.
        const current = shown ?? { language: 'en' }
        setShown(current)
        setWanted(current.language)
      })
    return () => { stale = true }
  }, [wanted])
  useEffect(() => {
    if (!shown) return
    document.documentElement.lang = shown.language
    platform.onLanguage?.(shown.language)
  }, [shown])

  function setLanguage(next: Language) {
    setWanted(next)
    try {
      localStorage.setItem(preferenceKey(), next)
    } catch {
      // The selected language still applies until the page is reloaded.
    }
  }

  const locale = useMemo<Locale | undefined>(() => shown && {
    language: shown.language, setLanguage, t: (message, values) => messageIn(shown.dictionary, message, values),
  }, [shown])
  return locale && <LocaleContext.Provider value={locale}>{children}</LocaleContext.Provider>
}

export function useLocale() {
  const locale = useContext(LocaleContext)
  if (!locale) throw new Error('LocaleProvider is required')
  return locale
}

export function LanguagePicker() {
  const { language, setLanguage, t } = useLocale()
  return <label className="language-picker">
    <Languages size={16} aria-hidden="true" />
    <span className="sr-only">{t('Language')}</span>
    <select aria-label={t('Language')} value={language} onChange={event => {
      const next = languages.find(option => option.id === event.currentTarget.value)
      if (next) setLanguage(next.id)
    }}>
      {languages.map(option => <option key={option.id} value={option.id} lang={option.id}>{option.name}</option>)}
    </select>
  </label>
}

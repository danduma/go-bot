// Every language at once, for the tests. The web loads one through load.ts, mobile through translations.ts.
import chinese from './zh-CN.ts'
import es from './es.json' with { type: 'json' }
import ja from './ja.json' with { type: 'json' }
import pt from './pt-BR.json' with { type: 'json' }
import fr from './fr.json' with { type: 'json' }
import de from './de.json' with { type: 'json' }
import ko from './ko.json' with { type: 'json' }
import traditional from './zh-TW.json' with { type: 'json' }
import type { Language } from './languages.cjs'
import { mobileKey } from './mobile.ts'
import { messageIn, type Values } from './text.ts'

export type { Language } from './languages.cjs'
export const dictionaries: Readonly<Record<Exclude<Language, 'en'>, Readonly<Record<string, string>>>> = {
  'zh-CN': chinese, 'zh-TW': traditional, es, ja, 'pt-BR': pt, fr, de, ko,
}
export function translate(language: Language, message: string, values?: Values) {
  return messageIn(language === 'en' ? undefined : dictionaries[language], message, values)
}

export function translateMobile(language: Language, key: string, values?: Values) {
  return translate(language, mobileKey(language, key), values)
}

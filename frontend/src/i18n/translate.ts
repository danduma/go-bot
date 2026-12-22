// Every language at once, for mobile and the tests. The web loads one through load.ts.
import chinese from './zh-CN.ts'
import mobileAliases from './mobile-aliases.json' with { type: 'json' }
import es from './es.json' with { type: 'json' }
import ja from './ja.json' with { type: 'json' }
import pt from './pt-BR.json' with { type: 'json' }
import fr from './fr.json' with { type: 'json' }
import de from './de.json' with { type: 'json' }
import ko from './ko.json' with { type: 'json' }
import traditional from './zh-TW.json' with { type: 'json' }
import type { Language } from './languages.cjs'
import { messageIn, type Values } from './text.ts'

export type { Language } from './languages.cjs'
export const dictionaries: Readonly<Record<Exclude<Language, 'en'>, Readonly<Record<string, string>>>> = {
  'zh-CN': chinese, 'zh-TW': traditional, es, ja, 'pt-BR': pt, fr, de, ko,
}
const aliases: Readonly<Record<string, string>> = {
  ...Object.fromEntries(Object.entries(dictionaries['zh-CN']).map(([en, zh]) => [zh, en])),
  ...mobileAliases,
}

export function translate(language: Language, message: string, values?: Values) {
  return messageIn(language === 'en' ? undefined : dictionaries[language], message, values)
}

// Mobile keeps its existing Chinese source labels; all new languages use the
// same English message keys and dictionaries as Web and Desktop.
export function translateMobile(language: Language, key: string, values?: Values) {
  const message = language === 'zh-CN' && /[\u3400-\u9fff]/.test(key) ? key : aliases[key] ?? key
  return translate(language, message, values)
}

import chinese from '../../frontend/src/i18n/zh-CN'
import type { Language } from '../../frontend/src/i18n/languages.cjs'
import { mobileKey } from '../../frontend/src/i18n/mobile'
import { messageIn, type Values } from '../../frontend/src/i18n/text'

type Dictionary = Readonly<Record<string, string>>

// A dictionary is about 100 KB. Only the one in use is read when the app opens.
const load: Readonly<Record<Exclude<Language, 'en'>, () => Dictionary>> = {
  'zh-CN': () => chinese,
  'zh-TW': () => require('../../frontend/src/i18n/zh-TW.json'),
  es: () => require('../../frontend/src/i18n/es.json'),
  ja: () => require('../../frontend/src/i18n/ja.json'),
  'pt-BR': () => require('../../frontend/src/i18n/pt-BR.json'),
  fr: () => require('../../frontend/src/i18n/fr.json'),
  de: () => require('../../frontend/src/i18n/de.json'),
  ko: () => require('../../frontend/src/i18n/ko.json'),
}

export function translate(language: Language, key: string, values?: Values) {
  return messageIn(language === 'en' ? undefined : load[language](), mobileKey(language, key), values)
}

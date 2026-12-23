import chinese from './zh-CN.ts'
import mobileAliases from './mobile-aliases.json' with { type: 'json' }
import type { Language } from './languages.cjs'

const aliases: Readonly<Record<string, string>> = {
  ...Object.fromEntries(Object.entries(chinese).map(([en, zh]) => [zh, en])),
  ...mobileAliases,
}

/** The message key for a mobile label. Mobile keeps its existing Chinese source
 *  labels; all new languages use the same English keys as Web and Desktop. */
export function mobileKey(language: Language, key: string) {
  return language === 'zh-CN' && /[\u3400-\u9fff]/.test(key) ? key : aliases[key] ?? key
}

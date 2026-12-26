import type { Language } from '../../../frontend/src/i18n/languages.cjs'

const copy: Record<Language, { updated: string; show: string }> = {
  en: { updated: 'Updated', show: 'Shows what changed' },
  'zh-CN': { updated: '已更新', show: '查看更新内容' },
  'zh-TW': { updated: '已更新', show: '查看更新內容' },
  es: { updated: 'Actualizado', show: 'Muestra lo que cambió' },
  ja: { updated: '更新あり', show: '変更点を表示します' },
  'pt-BR': { updated: 'Atualizado', show: 'Mostra o que mudou' },
  fr: { updated: 'Mis à jour', show: 'Affiche ce qui a changé' },
  de: { updated: 'Aktualisiert', show: 'Zeigt, was sich geändert hat' },
  ko: { updated: '업데이트됨', show: '바뀐 내용을 보여 줍니다' },
}
/** What stands under an answer that a later message corrects or adds to. */
export const updatedText = (language: Language | string) => copy[language as Language] ?? copy.en

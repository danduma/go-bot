import { splitReplies } from './replies.ts'

/** Drops the common Markdown marks, for places that show plain text. */
export function plainText(markdown: string) {
  return markdown.replace(/```\w*\n?/g, '').replace(/!?\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/^\s{0,3}(#{1,6}|>)\s+/gm, '').replace(/^(\s*)[-*]\s+/gm, '$1• ')
    .replace(/(\*\*|__|`)(.+?)\1/g, '$2').replace(/\n{2,}/g, '\n').trim()
}

/** What a voice reads: no code blocks, addresses or marks. */
export function spokenText(markdown: string) {
  const prose = splitReplies(markdown).text.replace(/```[\s\S]*?(```|$)/g, '\n')
  return plainText(prose).replace(/https?:\/\/\S+/g, '').replace(/[*_`•#>|]/g, ' ').replace(/[ \t]+/g, ' ').trim()
}

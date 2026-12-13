type Member = { id: string; name: string; active: boolean; identity?: string; title?: string }
export type Mention = { id: string; label: string; start: number; end: number }
export type MentionDraft = { text: string; mentions: Mention[] }
export type Selection = { start: number; end: number }
export type MentionQuery = Selection & { query: string }
export type MentionOption = { id: string; name: string; description?: string }
export const emptyMentionDraft = (): MentionDraft => ({ text: '', mentions: [] })

function validMention(text: string, m: Mention) {
  return text.slice(m.start, m.end) === m.label && (m.end === text.length || !/[\p{L}\p{N}_]/u.test(text.slice(m.end, m.end + 1)))
}

// Keep recipient IDs attached to selected text, including edits before it.
// Editing/removing a mention invalidates its routing instead of leaving a hidden target.
export function changeMentionText(draft: MentionDraft, text: string, selection?: Selection): MentionDraft {
  if (draft.text === text) return draft
  const delta = text.length - draft.text.length
  let start = 0, suffix = 0, end: number | undefined
  const candidates = selection ? selection.start !== selection.end || delta >= 0 ? [selection] : [
    { start: selection.start + delta, end: selection.start },
    { start: selection.start, end: selection.start - delta },
  ] : []
  for (const candidate of candidates) {
    if (candidate.start < 0 || candidate.end > draft.text.length) continue
    const insertedEnd = candidate.end + delta
    if (insertedEnd < candidate.start) continue
    if (text.slice(0, candidate.start) === draft.text.slice(0, candidate.start) && text.slice(insertedEnd) === draft.text.slice(candidate.end)) {
      start = candidate.start; end = candidate.end; break
    }
  }
  if (end === undefined) {
    while (start < draft.text.length && start < text.length && draft.text[start] === text[start]) start++
    // Repeated '@' prefixes can make a deletion appear to overlap the next token.
    for (const m of draft.mentions) if (start > m.start && start < m.end) start = m.start
    while (suffix < draft.text.length - start && suffix < text.length - start && draft.text[draft.text.length - suffix - 1] === text[text.length - suffix - 1]) suffix++
    end = draft.text.length - suffix
  }
  const mentions = draft.mentions.flatMap(m => {
    const next = end! <= m.start ? { ...m, start: m.start + delta, end: m.end + delta } : start >= m.end ? m : undefined
    return next && validMention(text, next) ? [next] : []
  })
  return { text, mentions }
}

export function mentionQuery(draft: MentionDraft, selection: Selection): MentionQuery | undefined {
  if (selection.start !== selection.end || selection.start > draft.text.length) return
  const prefix = draft.text.slice(0, selection.start), start = prefix.lastIndexOf('@')
  if (start < 0 || /[A-Za-z0-9_.+\-@]/.test(prefix[start - 1] ?? '')) return
  if (draft.mentions.some(m => start >= m.start && start < m.end)) return
  const query = prefix.slice(start + 1)
  if (query.length > 160 || /[\n\r@]/.test(query)) return
  return { start, end: selection.start, query }
}

export function mentionOptions(members: Member[], query: string): MentionOption[] {
  const search = query.trim().toLocaleLowerCase()
  return members.filter(m => m.active && m.name.toLocaleLowerCase().includes(search)).map(m => ({ id: m.id, name: m.name, description: m.title ?? m.identity }))
}

export function insertMention(draft: MentionDraft, query: MentionQuery, option: MentionOption): { draft: MentionDraft; caret: number } {
  const label = '@' + option.name.replace(/[\r\n]/g, ' ')
  const text = draft.text.slice(0, query.start) + label + ' ' + draft.text.slice(query.end)
  const next = changeMentionText(draft, text, query)
  const mentions = [...next.mentions, { id: option.id, label, start: query.start, end: query.start + label.length }].sort((a, b) => a.start - b.start)
  return { draft: { text, mentions }, caret: query.start + label.length + 1 }
}

export function mentionTargets(draft: MentionDraft, members: Member[]): string[] {
  const selected = draft.mentions.filter(m => validMention(draft.text, m)), active = members.filter(m => m.active)
  const available = new Set(active.map(m => m.id))
  return [...new Set(selected.map(m => m.id).filter(id => available.has(id)))]
}

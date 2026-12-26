import type { AppRow, AppType } from '../apps/bridge.ts'
import type { Topic } from '../tasks/duties.ts'

export type Mention = { kind: 'app' | 'topic'; id: string; name: string; type?: AppType }

// The Host reads tags in the same way: an @ at the start or after anything that is not part of a word.
const tag = /(?:^|[^\p{L}\p{Nd}\p{M}_@-])@([^@\n]{0,60})$/u

/** The tag being written in front of the caret. */
export function mentionAt(text: string, caret: number) {
  const found = tag.exec(text.slice(0, caret))
  return found ? { start: caret - found[1].length - 1, query: found[1] } : undefined
}

export function mentionable(apps: AppRow[], topics: Topic[]): Mention[] {
  return [
    ...apps.filter(app => app.title.trim()).map(app => ({ kind: 'app' as const, id: app.id, name: app.title, type: app.type })),
    ...topics.filter(topic => !topic.archived).map(topic => ({ kind: 'topic' as const, id: topic.slug, name: topic.title })),
  ]
}

export type MentionPart = string | (Mention & { text: string })
const inWord = (letter?: string) => letter !== undefined && /[\p{L}\p{Nd}\p{M}_-]/u.test(letter)
/** A text with its tags apart, found as the Host finds them: the longest name wins, and a name ends where its word does. */
export function mentionParts(text: string, all: Mention[]): MentionPart[] {
  const parts: MentionPart[] = [], letters = Array.from(text)
  const names = all.flatMap(item => (item.kind === 'topic' ? [item.name, item.id] : [item.name]).map(name => ({ item, name: Array.from(name) }))).sort((a, b) => b.name.length - a.name.length)
  let from = 0
  for (let at = 0; at < letters.length; at++) {
    if (letters[at] !== '@' || inWord(letters[at - 1]) || letters[at - 1] === '@') continue
    const found = names.find(({ name }) => {
      const end = at + 1 + name.length
      return letters.slice(at + 1, end).join('').toLocaleLowerCase() === name.join('').toLocaleLowerCase()
        && !inWord(letters[end]) && !(letters[end] === '.' && inWord(letters[end + 1]))
    })
    if (!found) continue
    const end = at + 1 + found.name.length
    if (at > from) parts.push(letters.slice(from, at).join(''))
    parts.push({ ...found.item, text: letters.slice(at, end).join('') })
    from = end; at = end - 1
  }
  if (from < letters.length || !parts.length) parts.push(letters.slice(from).join(''))
  return parts
}

/** Names that begin with the text first, then those with a later word that does. */
export function mentionChoices(all: Mention[], query: string): Mention[] {
  const wanted = query.toLocaleLowerCase()
  // A finished name and a space: the owner has gone on writing.
  if (/\s$/.test(query) && all.some(item => item.name.toLocaleLowerCase() === wanted.trim())) return []
  if (/^\s/.test(query)) return []
  const names = all.map(item => ({ item, name: item.name.toLocaleLowerCase() }))
  const first = names.filter(({ name }) => name.startsWith(wanted))
  const later = names.filter(({ name }) => !name.startsWith(wanted) && name.split(/[\s\-_/]+/).some((_, at, words) => words.slice(at).join(' ').startsWith(wanted)))
  return [...first, ...later].map(({ item }) => item)
}

export function insertMention(text: string, caret: number, mention: Mention) {
  const start = mentionAt(text, caret)?.start ?? caret
  const written = '@' + mention.name + ' ', rest = text.slice(caret).replace(/^ /, '')
  return { text: text.slice(0, start) + written + rest, caret: start + written.length }
}

// The notes that Kami keeps, shared by the web and mobile apps.
export type NoteRow = {
  path: string; title: string; type?: string; description: string; state?: string; starts?: string; ends?: string
  /** Changes with every change of the file. */
  revision: string
  /** Other parts look for it, so it can be emptied but not deleted. */
  fixed?: boolean
  /** Its first lines cannot be read, and the text is the whole file. */
  broken?: boolean
}
export type Note = NoteRow & { text: string }
export type NoteHit = { path: string; title: string; description?: string; lines?: string[] }
export type NoteEdit = { text: string; description: string; revision: string; title?: string }

type Pick = { path: string; mode: 'silent' | 'mention'; why?: string }
export type RecallRecord = {
  sequence: number; turn: number; owner: string
  result: { notes: Pick[] | null; always: string; chosen: string; failure?: string }
  read?: { path: string; title?: string; how: 'read' | 'search' }[]
}

type Request = <T>(path: string, init?: RequestInit) => Promise<T>
const noteAddress = (path: string) => '/v1/memory/notes?' + new URLSearchParams({ path })

export type MemoryCalls = ReturnType<typeof memoryApi>
export function memoryApi(request: Request) {
  return {
    list: async () => (await request<{ notes: NoteRow[] }>('/v1/memory')).notes,
    search: async (words: string) => (await request<{ notes: NoteHit[] }>('/v1/memory/search?' + new URLSearchParams({ q: words }))).notes,
    read: (path: string) => request<Note>(noteAddress(path)),
    save: (path: string, edit: NoteEdit) => request<Note>(noteAddress(path), { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(edit) }),
    remove: (path: string, revision: string) => request<void>(noteAddress(path) + '&' + new URLSearchParams({ revision }), { method: 'DELETE' }),
    recall: (chat: string, turn: number) => request<RecallRecord[]>('/v1/sessions/' + encodeURIComponent(chat) + '/recall?turn=' + turn),
  }
}

export const topicOfNote = (path: string) => /^topics\/([^/]+)\//.exec(path)?.[1]

/** `label` is a text to translate, or for a topic its name. */
export type Folder<Row> = { id: string; label: string; topic?: boolean; notes: Row[] }
const folderLabels: Record<string, string> = { me: 'About you', people: 'People', commitments: 'Plans and dates' }
/** The notes by what they are about: the owner, each topic, people, dates, and what else there is. */
export function folders(notes: NoteRow[]): Folder<NoteRow>[] {
  const found = new Map<string, Folder<NoteRow>>()
  for (const note of notes) {
    const topic = topicOfNote(note.path), top = note.path.split('/')[0]
    const id = topic ? 'topics/' + topic : folderLabels[top] ? top : ''
    let folder = found.get(id)
    if (!folder) found.set(id, folder = { id, label: topic ?? folderLabels[id] ?? 'Other notes', ...(topic && { topic: true }), notes: [] })
    if (topic && note.path === id + '/topic.md') folder.label = note.title
    folder.notes.push(note)
  }
  const place = ({ id, topic }: Folder<NoteRow>) => id === 'me' ? 0 : topic ? 1 : id === 'people' ? 2 : id === 'commitments' ? 3 : 4
  // What holds everywhere in a folder comes first in it.
  const first = (note: NoteRow) => note.fixed ? 0 : 1
  for (const folder of found.values()) folder.notes.sort((a, b) => first(a) - first(b) || a.title.localeCompare(b.title))
  return [...found.values()].sort((a, b) => place(a) - place(b) || a.label.localeCompare(b.label))
}

const frontMatter = /^(- )?(type|title|description|resource|by|at|x-[a-z]+):/
/** The line of a found note to show below its title. */
export const hitLine = (hit: NoteHit) => hit.lines?.find(line => line && !line.startsWith('#') && !frontMatter.test(line)) ?? hit.description ?? ''

const reasons: Record<string, string> = {
  always: 'Read for every message', topic: 'Belongs to this topic', match: 'Has the same words', dates: 'On the same dates',
  read: 'Opened while answering', search: 'Found while answering',
}
/** `reason` is a text to translate. Only what has a `note` can be opened. */
export type UsedNote = { path: string; title: string; reason: string; note: boolean }
/** What entered one reply, each once. What was picked for it comes before what is always there. */
export function usedNotes(records: RecallRecord[]): UsedNote[] {
  const used = new Map<string, UsedNote>()
  const add = (path: string, title: string | undefined, why = '') => {
    if (used.has(path)) return
    const note = path.endsWith('.md')
    used.set(path, { path, note, title: title || path.replace(/^(calendar|goal):/, '').split('/').at(-1)!.replace(/\.md$/, ''), reason: reasons[why] ?? 'Chosen for this message' })
  }
  for (const { result, read } of records) {
    // The text of each note begins with its path in brackets and its title.
    const titles = new Map([...(result.always + '\n' + result.chosen).matchAll(/^\[([^\]\n]+)\] (?:\((?:silent|mention)\) )?(.+)$/gm)].reverse().map(([, path, title]) => [path, title]))
    for (const { path, title, how } of read ?? []) add(path, title, how)
    for (const { path, why } of result.notes ?? []) add(path, titles.get(path), why)
  }
  const always = reasons.always
  return [...used.values()].sort((a, b) => Number(a.reason === always) - Number(b.reason === always))
}

import type { MemoryCalls, Note, NoteHit, NoteRow } from './memory.ts'

/** What the owner writes. `from` is the note it began with, and `newer` one that was saved elsewhere since. */
export type NoteDraft = { text: string; description: string; from: Note; newer?: Note; gone?: boolean }
type Calls = Omit<MemoryCalls, 'recall'>
const status = (error: unknown) => (error as { status?: number } | undefined)?.status

/** A part of the state with its own listeners, so that typing does not draw the list again. */
class Watched {
  private version = 0
  private readonly listeners = new Set<() => void>()
  subscribe = (listener: () => void) => { this.listeners.add(listener); return () => { this.listeners.delete(listener) } }
  snapshot = () => this.version
  changed() { this.version++; for (const listener of this.listeners) listener() }
}

/** The account's notes and the one that is open. The Host has the truth; this follows it. */
export class MemoryManager {
  readonly list = new Watched()
  readonly editor = new Watched()

  notes: NoteRow[] = []
  /** The list has been read at least once. */
  loaded = false
  failed = false
  query = ''
  /** What was found for the query, and undefined while nothing is looked for. */
  found?: NoteHit[]
  searchFailed = false

  path = ''
  note?: Note
  /** The open note is not there any more. */
  gone = false
  unreadable = false
  busy = false
  /** A text to translate. */
  problem = ''
  // An edit stays while another note or page is open.
  private readonly drafts = new Map<string, NoteDraft>()

  private listing = 0
  private reading = 0
  private searching = 0
  private timer?: ReturnType<typeof setTimeout>
  private readonly calls: Calls
  private readonly pause: number
  /** `pause` is how long it waits for more letters before it searches. */
  constructor(calls: Calls, pause = 200) { this.calls = calls; this.pause = pause }

  get draft() { return this.drafts.get(this.path) }

  // ---- The list

  /** Reads the list, and the open note if it is another one by now. The latest answer counts. */
  refresh = async () => {
    const run = ++this.listing
    try {
      const notes = await this.calls.list()
      if (run !== this.listing) return
      this.notes = notes; this.loaded = true; this.failed = false
      this.list.changed()
      if (this.path && !this.busy && this.note && notes.find(row => row.path === this.path)?.revision !== this.note.revision) void this.read()
    } catch {
      if (run === this.listing) { this.failed = true; this.list.changed() }
    }
  }

  search(words: string) {
    this.query = words
    clearTimeout(this.timer)
    const run = ++this.searching
    if (!words.trim()) { this.found = undefined; this.searchFailed = false }
    else this.timer = setTimeout(() => void this.find(run), this.pause)
    this.list.changed()
  }
  private async find(run: number) {
    try {
      const found = await this.calls.search(this.query.trim())
      if (run !== this.searching) return
      this.found = found; this.searchFailed = false
    } catch {
      if (run !== this.searching) return
      this.searchFailed = true
    }
    this.list.changed()
  }
  private changedNotes() {
    void this.refresh()
    if (this.query.trim()) void this.find(++this.searching)
  }

  // ---- The open note

  open(path = '') {
    if (path === this.path) { if (path) void this.read(); return }
    this.path = path; this.note = undefined; this.gone = false; this.unreadable = false; this.problem = ''
    this.reading++
    this.editor.changed(); this.list.changed()
    if (path) void this.read()
  }
  private async read() {
    const path = this.path, run = ++this.reading
    try {
      const note = await this.calls.read(path)
      if (run === this.reading) this.take(note)
    } catch (error) {
      if (run !== this.reading) return
      if (status(error) === 404) this.lost()
      else if (!this.note) this.unreadable = true
    }
    this.editor.changed()
  }
  private take(note: Note) {
    const draft = this.draft
    this.note = note; this.gone = false; this.unreadable = false
    if (!draft) return
    // The Host may have written another description for the new text.
    const same = (other: Note) => draft.text === other.text && (draft.description === draft.from.description || draft.description === other.description)
    if (note.revision === draft.from.revision) this.drafts.set(note.path, { ...draft, newer: undefined, gone: false })
    // Nothing was written yet, so the editor just follows.
    else if (same(draft.from) || same(note)) this.drafts.set(note.path, { text: note.text, description: note.description, from: note })
    else this.drafts.set(note.path, { ...draft, newer: note, gone: false })
  }
  private lost() {
    const draft = this.draft
    if (draft) this.drafts.set(this.path, { ...draft, newer: undefined, gone: true })
    else { this.note = undefined; this.gone = true }
  }

  edit() {
    if (!this.note) return
    this.problem = ''
    this.drafts.set(this.path, { text: this.note.text, description: this.note.description, from: this.note })
    this.editor.changed()
  }
  write(change: Partial<Pick<NoteDraft, 'text' | 'description'>>) {
    if (this.draft) { this.drafts.set(this.path, { ...this.draft, ...change }); this.editor.changed() }
  }
  /** Leaves the note as it is on the Host. */
  discard() {
    const gone = this.draft?.gone
    this.drafts.delete(this.path); this.problem = ''
    if (gone) this.lost()
    this.editor.changed()
  }

  /** Saves the edit. If the note was changed elsewhere, both versions are shown, and the next save is meant to replace the newer one. */
  async save() {
    const { path, draft } = this
    if (!draft || this.busy) return
    this.busy = true; this.problem = ''; this.editor.changed()
    const base = draft.newer ?? draft.from, revision = draft.gone ? '' : base.revision
    // One that the owner left alone is that of the note as it is now, so that the Host brings it up to date.
    const description = draft.description !== draft.from.description ? draft.description : draft.gone ? '' : base.description
    try {
      const note = await this.calls.save(path, { text: draft.text, description, revision, ...(draft.gone && { title: draft.from.title }) })
      this.drafts.delete(path)
      if (this.path === path) { this.reading++; this.note = note; this.gone = false }
      this.changedNotes()
    } catch (error) {
      const stale = status(error) === 409 || status(error) === 404
      if (this.path === path) {
        if (stale) await this.read()
        // Only the answer was lost, or both wrote the same.
        if (stale && this.path === path && this.draft && !this.draft.newer && !this.draft.gone) this.drafts.delete(path)
        if (!stale) this.problem = 'Could not save. Try again.'
      }
    } finally { this.busy = false; this.editor.changed() }
  }

  /** Deletes the open note. True once it is gone. */
  async remove() {
    const { path, note } = this
    if (!note || this.busy) return false
    this.busy = true; this.problem = ''; this.editor.changed()
    try {
      await this.calls.remove(path, note.revision)
      this.drafts.delete(path)
      this.notes = this.notes.filter(row => row.path !== path)
      this.list.changed()
      if (this.path === path) this.open('')
      this.changedNotes()
      return true
    } catch (error) {
      if (this.path === path) {
        if (status(error) === 409) await this.read()
        this.problem = status(error) === 409 ? 'This note has just changed. Look at it again before you delete it.' : 'Could not delete the note. Try again.'
      }
      return false
    } finally { this.busy = false; this.editor.changed() }
  }
}

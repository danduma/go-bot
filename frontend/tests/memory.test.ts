import assert from 'node:assert/strict'
import test from 'node:test'
import { MemoryManager } from '../src/memory/MemoryManager.ts'
import { folders, hitLine, memoryApi, usedNotes, type Note, type NoteRow } from '../src/memory/memory.ts'
import { parseRoute, routePath } from '../src/navigation/routes.ts'

const tick = (ms = 0) => new Promise(resolve => setTimeout(resolve, ms))
const problem = (status: number) => Object.assign(new Error('refused'), { status })

/** Notes with revisions, as the Host keeps them. */
function host(texts: Record<string, string>) {
  let count = 0
  const notes = new Map<string, Note>(), sent: unknown[] = []
  const put = (path: string, text: string, description = '', title = path) => { const note = { path, title, description, text, revision: 'r' + ++count }; notes.set(path, note); return note }
  for (const [path, text] of Object.entries(texts)) put(path, text)
  const calls = {
    list: async () => [...notes.values()] as NoteRow[],
    search: async (words: string) => { sent.push(words); return [...notes.values()].filter(note => note.text.includes(words)) },
    read: async (path: string) => { const note = notes.get(path); if (!note) throw problem(404); return note },
    save: async (path: string, edit: { text: string; description: string; revision: string; title?: string }) => {
      const note = notes.get(path)
      if (!note && edit.revision) throw problem(404)
      if (note && note.revision !== edit.revision) throw problem(409)
      return put(path, edit.text, edit.description, note?.title ?? edit.title)
    },
    remove: async (path: string, revision: string) => { const note = notes.get(path); if (note && note.revision !== revision) throw problem(409); notes.delete(path) },
  }
  return { calls, put, notes, sent }
}
async function opened(texts: Record<string, string>, path: string) {
  const server = host(texts), memory = new MemoryManager(server.calls, 0)
  await memory.refresh(); memory.open(path); await tick()
  return { ...server, memory }
}

test('typing tells the editor and leaves the list alone', async () => {
  const { memory } = await opened({ 'people/anna.md': 'Likes tea' }, 'people/anna.md')
  let list = 0, editor = 0
  memory.list.subscribe(() => list++); memory.editor.subscribe(() => editor++)
  memory.edit()
  for (const text of ['L', 'Li', 'Lik']) memory.write({ text })
  assert.equal(list, 0); assert.equal(editor, 4)
})

test('a note changed elsewhere shows both versions, and the next save replaces the newer one', async () => {
  const { memory, put, notes } = await opened({ 'people/anna.md': 'Likes tea' }, 'people/anna.md')
  memory.edit(); memory.write({ text: 'Likes coffee' })
  put('people/anna.md', 'Likes juice')
  await memory.save()
  assert.equal(memory.draft?.text, 'Likes coffee'); assert.equal(memory.draft?.newer?.text, 'Likes juice')
  assert.equal(notes.get('people/anna.md')?.text, 'Likes juice')
  await memory.save()
  assert.equal(memory.draft, undefined); assert.equal(memory.note?.text, 'Likes coffee')
  assert.equal(notes.get('people/anna.md')?.text, 'Likes coffee')
})

test('coming back to the window shows the newer version beside the edit, which can be discarded', async () => {
  const { memory, put } = await opened({ 'a.md': 'one' }, 'a.md')
  memory.edit(); memory.write({ text: 'mine' }); put('a.md', 'theirs')
  await memory.refresh(); await tick()
  assert.equal(memory.draft?.newer?.text, 'theirs')
  memory.discard()
  assert.equal(memory.draft, undefined); assert.equal(memory.note?.text, 'theirs')
})

test('an editor in which nothing was written follows the note', async () => {
  const { memory, put } = await opened({ 'a.md': 'one' }, 'a.md')
  memory.edit(); put('a.md', 'two')
  await memory.refresh(); await tick()
  assert.equal(memory.draft?.text, 'two'); assert.equal(memory.draft?.newer, undefined)
})

test('a save whose answer was lost counts as saved', async () => {
  const { memory, put } = await opened({ 'a.md': 'one' }, 'a.md')
  memory.edit(); memory.write({ text: 'two' }); put('a.md', 'two')
  await memory.save()
  assert.equal(memory.draft, undefined); assert.equal(memory.note?.text, 'two')
})

test('a description that the owner left alone follows the note, and one they wrote is kept', async () => {
  const { memory, put, notes } = await opened({}, 'a.md')
  put('a.md', 'one', 'one'); memory.open('a.md'); await tick()
  memory.edit(); memory.write({ text: 'mine' }); put('a.md', 'theirs', 'theirs')
  await memory.save(); await memory.save()
  assert.equal(notes.get('a.md')?.description, 'theirs')
  // The answer was lost, and the Host described the new text by itself.
  memory.edit(); memory.write({ text: 'two' }); put('a.md', 'two', 'two')
  await memory.save()
  assert.equal(memory.draft, undefined); assert.equal(memory.note?.text, 'two')
  memory.edit(); memory.write({ text: 'three', description: 'About three' }); put('a.md', 'four', 'four')
  await memory.save(); await memory.save()
  assert.equal(notes.get('a.md')?.description, 'About three')
})

test('the text of a note that was deleted elsewhere stays and can be put back', async () => {
  const { memory, notes } = await opened({ 'a.md': 'one' }, 'a.md')
  memory.edit(); memory.write({ text: 'two' }); notes.clear()
  await memory.save()
  assert.equal(memory.draft?.gone, true); assert.equal(memory.draft?.text, 'two')
  await memory.save()
  assert.equal(notes.get('a.md')?.text, 'two'); assert.equal(memory.draft, undefined)
})

test('an edit stays while another note is open, and a failed save keeps it', async () => {
  const { memory, calls } = await opened({ 'a.md': 'one', 'b.md': 'other' }, 'a.md')
  memory.edit(); memory.write({ text: 'mine' }); memory.open('b.md'); await tick()
  assert.equal(memory.draft, undefined); assert.equal(memory.note?.text, 'other')
  memory.open('a.md'); await tick()
  assert.equal(memory.draft?.text, 'mine')
  calls.save = async () => { throw new Error('offline') }
  await memory.save()
  assert.equal(memory.draft?.text, 'mine'); assert.equal(memory.problem, 'Could not save. Try again.'); assert.equal(memory.busy, false)
})

test('a late answer does not bring an older note or list back', async () => {
  const { memory, calls } = await opened({ 'a.md': 'one', 'b.md': 'other' }, 'a.md')
  const read = calls.read, list = calls.list, waiting: (() => void)[] = []
  calls.read = async path => { const note = await read(path); if (path === 'a.md') await new Promise<void>(resolve => waiting.push(resolve)); return note }
  memory.open('a.md'); memory.open('b.md'); await tick()
  waiting.forEach(go => go()); await tick()
  assert.equal(memory.note?.path, 'b.md')
  calls.list = async () => { const rows = await list(); await tick(10); return rows }
  const old = memory.refresh(); calls.list = list
  assert.equal(await memory.remove(), true); await old; await tick()
  assert.deepEqual(memory.notes.map(note => note.path), ['a.md']); assert.equal(memory.path, '')
})

test('a note that has just changed is shown again before it is deleted', async () => {
  const { memory, put, notes } = await opened({ 'a.md': 'one' }, 'a.md')
  put('a.md', 'two')
  assert.equal(await memory.remove(), false)
  assert.equal(memory.note?.text, 'two'); assert.match(memory.problem, /just changed/); assert.equal(notes.size, 1)
  assert.equal(await memory.remove(), true); assert.equal(notes.size, 0)
})

test('only the last words are searched for', async () => {
  const { memory, sent } = await opened({ 'a.md': 'night trains', 'b.md': 'boats' }, 'a.md')
  memory.search('nig'); memory.search('night'); await tick(5)
  assert.deepEqual(sent, ['night']); assert.deepEqual(memory.found?.map(note => note.path), ['a.md'])
  memory.search(''); assert.equal(memory.found, undefined)
})

test('notes are grouped by what they are about', () => {
  const row = (path: string, title: string, fixed = false): NoteRow => ({ path, title, description: '', revision: 'r', fixed })
  const groups = folders([row('people/bo.md', 'Bo'), row('topics/travel/a.md', 'A trip'), row('topics/travel/topic.md', 'Travels', true), row('commitments/x.md', 'X'), row('people/anna.md', 'Anna'), row('me/core.md', 'About you', true), row('loose.md', 'Loose')])
  assert.deepEqual(groups.map(group => [group.label, group.notes.map(note => note.title)]), [
    ['About you', ['About you']], ['Travels', ['Travels', 'A trip']], ['People', ['Anna', 'Bo']], ['Plans and dates', ['X']], ['Other notes', ['Loose']]])
  assert.equal(hitLine({ path: 'a.md', title: 'A', description: 'About', lines: ['description: About', '# A', 'The line'] }), 'The line')
})

test('a reply names each note once, with its title and why', () => {
  const used = usedNotes([{ sequence: 1, turn: 3, owner: 'm', read: [{ path: 'people/anna.md', title: 'Anna', how: 'read' }], result: {
    notes: [{ path: 'me/core.md', mode: 'silent', why: 'always' }, { path: 'people/anna.md', mode: 'silent', why: 'scout' }, { path: 'calendar:7', mode: 'mention', why: 'dates' }],
    always: '\n[me/core.md] (silent) About you\nLives in Leeds\n', chosen: '\n[calendar:7] (mention) Dentist 12 March\n' } }])
  assert.deepEqual(used.map(({ title, reason, note }) => [title, reason, note]), [
    ['Anna', 'Opened while answering', true], ['Dentist 12 March', 'On the same dates', false], ['About you', 'Read for every message', true]])
  assert.deepEqual(usedNotes([{ sequence: 1, turn: 1, owner: '', result: { notes: null, always: '', chosen: '' } }]), [])
})

test('paths with any letters survive the address of the page and of the Host', async () => {
  const path = 'topics/travel/日本 & co.md', asked: string[] = []
  assert.deepEqual(parseRoute(routePath({ section: 'memory', note: path })), { section: 'memory', note: path })
  assert.deepEqual(parseRoute('/memory'), { section: 'memory' })
  await memoryApi(async address => { asked.push(address); return undefined as never }).remove(path, 'r1')
  const url = new URL(asked[0], 'http://localhost')
  assert.equal(url.searchParams.get('path'), path); assert.equal(url.searchParams.get('revision'), 'r1')
})

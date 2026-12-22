import type { Board, CheckIns, Memory } from './board'
import type { BoardCalls } from './boardState'

export type PersonalityForm = { personality: string; checkIns: CheckIns; user: string; notes: string }
/** `saved` is what the server had when the text was read, `form` what the user sees. */
export type PersonalityEdit = { saved: PersonalityForm & { revision?: string }; form: PersonalityForm }

export async function openPersonality(calls: Pick<BoardCalls, 'load' | 'memory'>): Promise<PersonalityEdit> {
  const [board, memory] = await Promise.all([calls.load(), calls.memory()])
  const form = { personality: board.personality, checkIns: board.checkIns, user: memory.user, notes: memory.notes }
  return { saved: { ...form, revision: memory.revision }, form }
}

const facts = (text: string) => text.replace(/\r\n/g, '\n').split(/\n{2,}/).map(fact => fact.trim()).filter(Boolean)
/** Applies what changed on the server since `saved` to the text being edited. */
export function mergeFacts(saved: string, form: string, latest: string) {
  const before = facts(saved), now = facts(latest), mine = facts(form)
  return [...mine.filter(fact => !before.includes(fact) || now.includes(fact)), ...now.filter(fact => !before.includes(fact) && !mine.includes(fact))].join('\n\n')
}

/** Sends only what the user changed. `merged` means newer memories were added to the text instead of saving it. */
export async function savePersonality(calls: Pick<BoardCalls, 'configure' | 'saveMemory' | 'memory'>, { saved, form }: PersonalityEdit): Promise<PersonalityEdit & { merged: boolean }> {
  const settings: Partial<Pick<Board, 'personality' | 'checkIns'>> = {}
  if (form.personality !== saved.personality) settings.personality = form.personality
  if (form.checkIns !== saved.checkIns) settings.checkIns = form.checkIns
  if (Object.keys(settings).length) await calls.configure(settings)
  const next = { ...saved, ...settings }
  const texts: Partial<Memory> = {}
  if (form.user !== saved.user) texts.user = form.user
  if (form.notes !== saved.notes) texts.notes = form.notes
  if (!Object.keys(texts).length) return { saved: next, form, merged: false }
  try {
    const memory = await calls.saveMemory({ ...texts, revision: saved.revision }) ?? { user: form.user, notes: form.notes }
    return { saved: { ...next, ...memory }, form: { ...form, user: memory.user, notes: memory.notes }, merged: false }
  } catch (error) {
    if ((error as { status?: number })?.status !== 409) throw error
    const latest = await calls.memory()
    return { saved: { ...next, ...latest }, form: { ...form, user: mergeFacts(saved.user, form.user, latest.user), notes: mergeFacts(saved.notes, form.notes, latest.notes) }, merged: true }
  }
}
export const mergedNotice = 'Go Bot remembered more while you were editing. It is now in the text. Save again to keep your changes.'

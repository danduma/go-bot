import assert from 'node:assert/strict'
import test from 'node:test'
import { mergeFacts, savePersonality, type PersonalityEdit } from '../src/board/personalityForm.ts'

const saved = { personality: 'Calm', checkIns: 'normal' as const, user: 'Lives in Leeds', notes: 'Likes tea', revision: 'r1' }
const page = (form: Partial<PersonalityEdit['form']>): PersonalityEdit => ({ saved, form: { personality: 'Calm', checkIns: 'normal', user: 'Lives in Leeds', notes: 'Likes tea', ...form } })

test('only changed fields are sent', async () => {
  const sent: unknown[] = []
  const calls = {
    configure: async (value: unknown) => { sent.push(value) }, memory: async () => saved,
    saveMemory: async (value: unknown) => { sent.push(value); return { user: 'Lives in York', notes: 'Likes tea', revision: 'r2' } },
  }
  await savePersonality(calls, page({ checkIns: 'fewer' }))
  assert.deepEqual(sent, [{ checkIns: 'fewer' }])
  sent.length = 0
  const next = await savePersonality(calls, page({ user: 'Lives in York' }))
  assert.deepEqual(sent, [{ user: 'Lives in York', revision: 'r1' }])
  assert.equal(next.saved.revision, 'r2'); assert.equal(next.merged, false)
})

test('newer memories join the text when the page was out of date', async () => {
  const result = await savePersonality({
    configure: async () => {}, saveMemory: async () => { throw Object.assign(new Error('memory_changed'), { status: 409 }) },
    memory: async () => ({ user: 'Lives in Leeds\n\nHas a dog', notes: 'Likes tea', revision: 'r2' }),
  }, page({ user: 'Lives in York' }))
  assert.equal(result.merged, true)
  assert.equal(result.form.user, 'Lives in York\n\nHas a dog')
  assert.equal(result.saved.revision, 'r2')
})

test('facts removed on the server stay removed unless the user edited them', () => {
  assert.equal(mergeFacts('a\n\nb', 'a\n\nb edited', 'b'), 'b edited')
})

test('other failures reach the page', async () => {
  await assert.rejects(savePersonality({ configure: async () => {}, memory: async () => saved, saveMemory: async () => { throw new Error('offline') } }, page({ user: 'x' })), /offline/)
})

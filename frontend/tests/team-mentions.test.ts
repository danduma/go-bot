import test from 'node:test'
import assert from 'node:assert/strict'
import { changeMentionText, emptyMentionDraft, insertMention, mentionOptions, mentionQuery, mentionTargets, type MentionDraft, type MentionOption } from '../src/team/mentions.ts'

const members = [
  { id: 'a', name: '产品助手', identity: '分析需求', active: true },
  { id: 'b', name: 'Technical Reviewer', active: true },
  { id: 'inactive', name: 'Disabled', active: false },
]
function select(draft: MentionDraft, text: string, option: MentionOption) {
  const next = changeMentionText(draft, text), caret = text.length
  const query = mentionQuery(next, { start: caret, end: caret })
  assert.ok(query)
  return insertMention(next, query, option).draft
}

test('@ opens only active members, supports Chinese and names containing spaces', () => {
  const draft = changeMentionText(emptyMentionDraft(), '请@产品')
  assert.equal(mentionQuery(draft, { start: 4, end: 4 })?.query, '产品')
  assert.deepEqual(mentionOptions(members, '').map(m => m.id), ['a', 'b'])
  assert.deepEqual(mentionOptions(members, 'technical rev').map(m => m.id), ['b'])
  for (const query of ['all', 'everyone', '所有人', '全员']) assert.deepEqual(mentionOptions(members, query), [])
})

test('selecting multiple mentions routes to stable IDs and preserves the text', () => {
  let draft = select(emptyMentionDraft(), '@产', members[0])
  draft = select(draft, draft.text + '请分析，@Tech', members[1])
  assert.equal(draft.text, '@产品助手 请分析，@Technical Reviewer ')
  assert.deepEqual(mentionTargets(draft, members), ['a', 'b'])
  assert.equal(mentionQuery(draft, { start: draft.text.length, end: draft.text.length }), undefined)
})

test('selecting an already typed full name creates a new draft without mutating old routing', () => {
  const draft = changeMentionText(emptyMentionDraft(), '@产品助手 ')
  const query = mentionQuery(draft, { start: draft.text.length, end: draft.text.length })!
  const next = insertMention(draft, query, members[0]).draft
  assert.notEqual(next, draft)
  assert.deepEqual(draft.mentions, [])
  assert.deepEqual(mentionTargets(next, members), ['a'])
})

test('editing before a mention moves its range without changing the recipient', () => {
  let draft = select(emptyMentionDraft(), '@', members[0])
  draft = changeMentionText(draft, '你好，' + draft.text)
  draft = changeMentionText(draft, draft.text + '帮我分析')
  assert.deepEqual(mentionTargets(draft, members), ['a'])
  assert.equal(draft.mentions[0].start, 3)
})

test('deleting or editing a selected mention removes its recipient', () => {
  const draft = select(emptyMentionDraft(), '@', members[0])
  for (const text of ['', '请帮我分析', '@产品助 ', '@产品助手改名 ']) {
    assert.deepEqual(mentionTargets(changeMentionText(draft, text), members), [], text)
  }
})

test('removing one of multiple mentions leaves only the remaining recipient', () => {
  let draft = select(emptyMentionDraft(), '@', members[0])
  draft = select(draft, draft.text + '@', members[1])
  draft = changeMentionText(draft, draft.text.replace('@产品助手 ', ''))
  assert.deepEqual(mentionTargets(draft, members), ['b'])
})

test('only selected member IDs route; a removed broadcast token has no special meaning', () => {
  let draft = select(emptyMentionDraft(), '@', members[0])
  draft = select(draft, draft.text + '@all', { id: '@all', name: '所有人' })
  assert.deepEqual(mentionTargets(draft, members), ['a'])
  assert.deepEqual(mentionTargets(draft, [...members, { id: 'new', name: 'New', active: true }]), ['a'])
})

test('duplicate labels and renames do not reroute a selected ID', () => {
  const duplicates = [{ id: 'one', name: 'Reviewer', active: true }, { id: 'two', name: 'Reviewer', active: true }]
  const draft = select(emptyMentionDraft(), '@Rev', duplicates[1])
  assert.deepEqual(mentionTargets(draft, duplicates), ['two'])
  assert.deepEqual(mentionTargets(draft, duplicates.map(m => ({ ...m, name: 'Renamed' }))), ['two'])
  assert.deepEqual(mentionTargets(draft, [{ ...duplicates[1], active: false }]), [])
})

test('removing the first of identically named mentions preserves the chosen second ID', () => {
  const duplicates = [{ id: 'one', name: 'Reviewer', active: true }, { id: 'two', name: 'Reviewer', active: true }]
  let draft = select(emptyMentionDraft(), '@', duplicates[0])
  const end = draft.text.length
  draft = select(draft, draft.text + '@', duplicates[1])
  draft = changeMentionText(draft, draft.text.slice(end), { start: 0, end })
  assert.deepEqual(mentionTargets(draft, duplicates), ['two'])
})

test('emails and plain pasted text do not become hidden recipients', () => {
  for (const text of ['dev@example.com', '@产品助手 请分析', 'hello @@']) {
    const draft = changeMentionText(emptyMentionDraft(), text)
    assert.deepEqual(mentionTargets(draft, members), [])
    if (text !== '@产品助手 请分析') assert.equal(mentionQuery(draft, { start: text.length, end: text.length }), undefined)
  }
})

test('a selected text range does not open autocomplete', () => {
  const draft = changeMentionText(emptyMentionDraft(), '@产品')
  assert.equal(mentionQuery(draft, { start: 0, end: 3 }), undefined)
})

import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { readCard } from '../src/chat/cards/card.ts'

// What the Host saves, from the file that its own tests use.
type Example = { name: string; arguments: Record<string, unknown>; card: Record<string, unknown> }
const examples = JSON.parse(readFileSync(new URL('../../internal/cards/testdata/cards.json', import.meta.url), 'utf8')) as { saved: Example[]; refused: Example[] }

test('every card the Host saves is shown as its component, with nothing lost', () => {
  for (const { name, card } of examples.saved) {
    const shown = JSON.parse(JSON.stringify(readCard(card)))
    assert.equal(shown.component, card.component, name)
    // The client adds these when the Host leaves them out.
    if (shown.component === 'Choice' && !('multiple' in card)) delete shown.multiple
    for (const day of shown.days ?? []) for (const event of day.events) if (!event.replies.length) delete event.replies
    assert.deepEqual({ version: 1, ...shown }, card, name)
  }
})

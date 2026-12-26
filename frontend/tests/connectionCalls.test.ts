import assert from 'node:assert/strict'
import test from 'node:test'
import { refusal } from '../src/api/connectionCalls.ts'

test('a refusal keeps its whole text, with or without an error code', () => {
  assert.equal(refusal('invalid_connector: the key was refused: try again', 'Failed'), 'The key was refused: try again')
  assert.equal(refusal('the key was refused', 'Failed'), 'The key was refused')
  assert.equal(refusal(undefined, 'Failed'), 'Failed')
})

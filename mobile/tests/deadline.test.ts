import test from 'node:test'
import assert from 'node:assert/strict'
import { requestDeadline } from '../src/deadline.ts'

test('a large attachment gets time to upload', () => {
  assert.equal(requestDeadline(), 20_000)
  const mib = 1024 * 1024
  // 32 MB at 1 Mbit/s takes about 270 seconds.
  assert.ok(requestDeadline([{ size: 32 * mib }]) > 270_000)
  assert.ok(requestDeadline([{ size: 32 * mib }, { size: 32 * mib }]) > requestDeadline([{ size: 32 * mib }]))
})

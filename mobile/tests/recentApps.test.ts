import assert from 'node:assert/strict'
import { test } from 'node:test'
import { recentApps } from '../src/apps/recentApps.ts'

test('the last three apps stay in memory, newest first', () => {
  const kept = () => false
  let recent: string[] = []
  for (const id of ['a', 'b', 'c', 'a', 'd']) recent = recentApps(recent, id, kept)
  assert.deepEqual(recent, ['d', 'a', 'c'])
  assert.equal(recentApps(recent, undefined, kept), recent, 'leaving for the chat keeps them')
  assert.equal(recentApps(recent, 'd', kept), recent)
  assert.deepEqual(recentApps(recent, undefined, id => id === 'a'), ['d', 'c'])
  assert.deepEqual(recentApps(recent, 'a', id => id === 'a'), ['d', 'c'])
})

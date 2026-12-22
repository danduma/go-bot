import { strict as assert } from 'node:assert'
import { test } from 'node:test'
import { latestRun } from '../src/latestRun.ts'

test('a burst of reloads costs one load now and one after it', async () => {
  const finish: (() => void)[] = []
  const load = latestRun(() => new Promise<void>(resolve => finish.push(resolve)))
  const first = load(), burst = [load(), load(), load()]
  assert.equal(finish.length, 1)
  finish[0](); await first
  await new Promise(resolve => setImmediate(resolve))
  assert.equal(finish.length, 2)
  finish[1](); await Promise.all(burst)
  assert.equal(finish.length, 2)
  const later = load()
  assert.equal(finish.length, 3)
  finish[2](); await later
})

import test from 'node:test'
import assert from 'node:assert/strict'
import { saveAccount, savedAccount } from '../src/savedAccount.ts'

function useStorage(value: unknown) {
  Object.defineProperty(globalThis, 'localStorage', { configurable: true, value })
}

test('the account survives a reload until it is left', () => {
  const values = new Map<string, string>()
  useStorage({ getItem: (key: string) => values.get(key) ?? null, setItem: (key: string, value: string) => values.set(key, value), removeItem: (key: string) => values.delete(key) })
  assert.equal(savedAccount(), undefined)
  saveAccount({ userId: 'daily-bot', appAccess: 'key' })
  assert.deepEqual(savedAccount(), { userId: 'daily-bot', appAccess: 'key' })
  saveAccount({ userId: 'daily-bot', appAccess: 'key', paused: true })
  assert.deepEqual(savedAccount(), { userId: 'daily-bot', appAccess: 'key', paused: true })
  saveAccount()
  assert.equal(savedAccount(), undefined)
  for (const value of ['daily-bot', '{"userId":"../Not Valid","appAccess":"key"}', '{"userId":"daily-bot"}', 'null']) {
    values.set('kami.web-account', value)
    assert.equal(savedAccount(), undefined, value)
  }
})

test('blocked storage does not stop the app from opening', () => {
  const blocked = () => { throw new Error('blocked') }
  useStorage({ getItem: blocked, setItem: blocked, removeItem: blocked })
  assert.equal(savedAccount(), undefined)
  assert.doesNotThrow(() => { saveAccount({ userId: 'daily-bot', appAccess: 'key' }); saveAccount() })
})

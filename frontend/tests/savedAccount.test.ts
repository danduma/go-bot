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
  saveAccount('daily-bot')
  assert.equal(savedAccount(), 'daily-bot')
  saveAccount()
  assert.equal(savedAccount(), undefined)
  values.set('go-bot.web-account', '../Not Valid')
  assert.equal(savedAccount(), undefined)
})

test('blocked storage does not stop the app from opening', () => {
  const blocked = () => { throw new Error('blocked') }
  useStorage({ getItem: blocked, setItem: blocked, removeItem: blocked })
  assert.equal(savedAccount(), undefined)
  assert.doesNotThrow(() => { saveAccount('daily-bot'); saveAccount() })
})

import assert from 'node:assert/strict'
import { test } from 'node:test'
import { handleAppMessage, type AppRequest } from '../src/apps/bridge.ts'
import { deleteFetchKey, fetchKeyCopy, fetchKeyProblem, saveFetchKey } from '../src/apps/fetchKeys.ts'

const languages = ['en', 'zh-CN', 'zh-TW', 'es', 'ja', 'pt-BR', 'fr', 'de', 'ko']
const synthetic = { name: 'calendar', address: 'https://calendar.example', header: 'Authorization', value: 'Bearer synthetic-not-a-key' }

test('the owner stores, replaces and removes a key of the selected app', async () => {
  const calls: { path: string; options?: RequestInit }[] = []
  let addresses = [{ address: synthetic.address, allowChanges: false }]
  const request: AppRequest = async <T>(path: string, options?: RequestInit) => {
    calls.push({ path, options })
    if (options?.method === 'DELETE') addresses = []
    return { addresses } as T
  }
  const spaced = { name: ' calendar ', address: ' https://calendar.example ', header: ' Authorization ', value: synthetic.value + '\n' }
  assert.deepEqual(await saveFetchKey(request, 'one', spaced), [{ address: synthetic.address, allowChanges: false }])
  assert.equal(calls[0].path, '/v1/apps/one/fetch-keys/calendar')
  assert.equal(calls[0].options?.method, 'PUT')
  assert.deepEqual(JSON.parse(String(calls[0].options?.body)), { address: synthetic.address, header: synthetic.header, value: synthetic.value })
  assert.deepEqual(await deleteFetchKey(request, 'one', ' calendar '), [])
  assert.equal(calls[1].path, '/v1/apps/one/fetch-keys/calendar')
  assert.equal(calls[1].options?.method, 'DELETE')
  assert.equal(calls[1].options?.body, undefined)
})

test('a name that would lead to another path is never sent', async () => {
  const request: AppRequest = async () => { throw Error('must not be asked') }
  for (const name of ['', '.', '..', 'a/b', 'a b', 'x'.repeat(101)]) {
    await assert.rejects(deleteFetchKey(request, 'one', name), { status: 400 })
    await assert.rejects(saveFetchKey(request, 'one', { ...synthetic, name }), { status: 400 })
  }
})

test('every language explains a refusal, and never with the value', () => {
  for (const language of languages) {
    const copy = fetchKeyCopy(language)
    assert.equal(Object.values(copy).filter(Boolean).length, Object.keys(fetchKeyCopy('en')).length)
    if (language !== 'en') assert.notEqual(copy.hint, fetchKeyCopy('en').hint)
    assert.equal(fetchKeyProblem(Object.assign(Error(synthetic.value), { status: 400 }), language), copy.invalid)
    assert.equal(fetchKeyProblem(Object.assign(Error(synthetic.value), { status: 404 }), language), copy.unknown)
    assert.equal(fetchKeyProblem(Error(synthetic.value), language), copy.failed)
  }
})

test('a page cannot store or remove a key', async () => {
  let asked = 0
  const request: AppRequest = async <T>() => { asked++; return {} as T }
  for (const method of ['fetch-keys', 'fetchKeys', 'keys.save', 'keys.delete']) {
    const reply = await handleAppMessage({ channel: 'kami-app', id: '1', method, args: synthetic }, 'one', request)
    assert.ok(reply?.error)
  }
  assert.equal(asked, 0)
})

import assert from 'node:assert/strict'
import { test } from 'node:test'
import { appGrants, saveAppGrants, listAppConnectors, appGrantsCopy, type AppGrantsView } from '../src/apps/grants.ts'
import { handleAppMessage, type AppRequest } from '../src/apps/bridge.ts'

const initial: AppGrantsView = { market: true, declaredNetwork: ['https://weather.example'], hasJobs: false, allowAsk: false, allowJobs: false, networkOrigins: [], connections: [], allowConnectionWrites: false }

test('owner grants use encoded app paths and send only editable flattened fields', async () => {
  const calls: { path: string; options?: RequestInit }[] = []
  const request: AppRequest = async <T>(path: string, options?: RequestInit) => {
    calls.push({ path, options })
    return (options?.method === 'PUT' ? { ...initial, ...JSON.parse(String(options.body)) } : initial) as T
  }
  assert.deepEqual(await appGrants(request, 'one/two'), initial)
  const next = { ...initial, allowAsk: true, allowJobs: true, networkOrigins: ['http://192.168.1.50:8123'], connections: ['calendar'], allowConnectionWrites: true }
  assert.deepEqual(await saveAppGrants(request, 'one/two', next), next)
  assert.deepEqual(calls.map(call => call.path), ['/v1/apps/one%2Ftwo/grants', '/v1/apps/one%2Ftwo/grants'])
  assert.deepEqual(JSON.parse(String(calls[1].options?.body)), { allowAsk: true, allowJobs: true, networkOrigins: next.networkOrigins, connections: ['calendar'], allowConnectionWrites: true })
  assert.equal(calls[1].options?.method, 'PUT')
  assert.deepEqual(calls[1].options?.headers, { 'Content-Type': 'application/json' })
  await assert.rejects(appGrants(async () => { throw Error('offline') }, 'one'))
  await assert.rejects(saveAppGrants(async () => { throw Error('offline') }, 'one', initial))
})

test('connector picker reads Host connections and stays usable when unavailable', async () => {
  const connections = [{ id: 'c1', name: 'Work', service: 'google', account: 'synthetic@example.test' }]
  const request: AppRequest = async <T>(path: string) => { assert.equal(path, '/v1/connectors'); return { connections, services: [] } as T }
  assert.deepEqual(await listAppConnectors(request), connections)
  assert.deepEqual(await listAppConnectors(async () => { throw Error('unavailable') }), [])
})

test('permission copy is complete and translated in all nine locales', () => {
  const english = appGrantsCopy('en')
  for (const language of ['en', 'zh-CN', 'zh-TW', 'es', 'ja', 'pt-BR', 'fr', 'de', 'ko']) {
    const copy = appGrantsCopy(language)
    assert.deepEqual(Object.keys(copy), Object.keys(english))
    for (const value of Object.values(copy)) assert.ok(typeof value === 'string' && value.length > 0)
    if (language !== 'en') assert.notEqual(copy.title, english.title)
  }
  assert.deepEqual(appGrantsCopy('unknown'), english)
})

test('app pages cannot read or edit owner grants or list connected accounts', async () => {
  const paths: string[] = []
  const request: AppRequest = async <T>(path: string) => { paths.push(path); return {} as T }
  for (const method of ['grants', 'grants.get', 'grants.save', 'appGrants', 'saveAppGrants', 'listAppConnectors']) {
    const reply = await handleAppMessage({ channel: 'kami-app', id: '1', method, args: { allowAsk: true } }, 'one', request)
    assert.ok(reply?.error)
  }
  assert.deepEqual(paths, [])
})

import assert from 'node:assert/strict'
import { test } from 'node:test'
import { fetchPermissions, saveFetchPermission, fetchPermissionCopy } from '../src/apps/fetchPermissions.ts'
import type { AppRequest } from '../src/apps/bridge.ts'
test('owner settings read and save one exact origin for the selected app', async () => {
  const calls: any[] = [], saved = new Map<string, boolean>()
  const request: AppRequest = async <T>(path: string, options?: RequestInit) => {
    calls.push({ path, options })
    if (options?.method === 'PUT') {
      const { address, allowChanges } = JSON.parse(String(options.body))
      saved.set(path + address, allowChanges)
    }
    return { addresses: [{ address: 'https://calendar.example', allowChanges: saved.get(path + 'https://calendar.example') ?? false }] } as T
  }
  assert.equal((await fetchPermissions(request, 'one'))[0].allowChanges, false)
  await saveFetchPermission(request, 'one', { address: 'https://calendar.example', allowChanges: true })
  assert.equal((await fetchPermissions(request, 'one'))[0].allowChanges, true)
  assert.equal((await fetchPermissions(request, 'two'))[0].allowChanges, false)
  await saveFetchPermission(request, 'one', { address: 'https://calendar.example', allowChanges: false })
  assert.equal((await fetchPermissions(request, 'one'))[0].allowChanges, false)
  assert.equal(calls[1].path, '/v1/apps/one/fetch-permissions')
  assert.deepEqual(JSON.parse(calls[1].options.body), { address: 'https://calendar.example', allowChanges: true })
  await assert.rejects(saveFetchPermission(async () => { throw Error('offline') }, 'one', { address: 'https://calendar.example', allowChanges: true }))
})
test('permission menu copy covers all nine languages', () => {
  for (const language of ['en', 'zh-CN', 'zh-TW', 'es', 'ja', 'pt-BR', 'fr', 'de', 'ko']) assert.equal(fetchPermissionCopy(language).length, 4)
})

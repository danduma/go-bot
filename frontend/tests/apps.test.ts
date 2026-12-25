import { strict as assert } from 'node:assert'
import { test } from 'node:test'
import { frameDocument, handleAppMessage, type AppRequest } from '../src/apps/bridge.ts'

test('app bridge scopes paths and rejects arbitrary capabilities', async () => {
  const calls: { path: string; options?: RequestInit }[] = []
  const request: AppRequest = async <T>(path: string, options?: RequestInit) => {
    calls.push({ path, options })
    return { records: [], collections: [] } as T
  }
  await handleAppMessage(
    { channel: 'kami-app', id: '1', method: 'records.collections', args: { id: 'other', path: '/v1/settings/models' } },
    'owned',
    request
  )
  assert.equal(calls[0].path, '/v1/apps/owned/records/collections')
  const denied = await handleAppMessage(
    { channel: 'kami-app', id: '2', method: 'shell', args: { command: 'whoami' } },
    'owned',
    request
  )
  assert.ok(denied?.error)
  assert.equal(calls.length, 1)
  const invalid = await handleAppMessage(
    { channel: 'kami-app', id: '3', method: 'records.mutate', args: { changes: {} } },
    'owned',
    request
  )
  assert.ok(invalid?.error)
  assert.equal(calls.length, 1)
  const saved = await handleAppMessage(
    { channel: 'kami-app', id: '4', method: 'records.mutate', args: { changes: [{ changeId: 'c', operation: 'put', collection: 'notes', id: 'n', value: { note: 'kept' } }] } },
    'owned',
    request
  )
  assert.ok(saved?.value)
  assert.deepEqual(JSON.parse(calls[1].options?.body as string), { changes: [{ changeId: 'c', operation: 'put', collection: 'notes', id: 'n', value: { note: 'kept' } }] })
  const failed = await handleAppMessage({ channel: 'kami-app', id: '5', method: 'records.collections' }, 'owned', async () => {
    throw Error('credential-secret')
  })
  assert.ok(failed?.error)
  assert.ok(!failed?.error?.includes('credential-secret'))
})
test('frame document moves executable source into encoded scripts for opaque sandbox frames', () => {
  const frame = frameDocument('<div>Keep me</div><script>const x="<\\/script>";</script>')
  assert.match(frame.document, /<div>Keep me<\/div>/)
  assert.match(frame.document, /<script src="data:text\/javascript;/)
  assert.ok(!frame.document.includes('<script>'))
  frame.dispose()
})

test('app preview permits scoped reads and removed Agent capabilities stay unavailable', async () => {
  const calls: { path: string; options?: RequestInit }[] = []
  const request: AppRequest = async <T>(path: string, options?: RequestInit) => {
    calls.push({ path, options })
    return { sequence: '2', collections: [] } as T
  }
  const send = (method: string, args: Record<string, unknown> = {}, preview = true) =>
    handleAppMessage({ channel: 'kami-app', id: 'read', method, args }, 'owned', request, preview)
  await send('records.collections')
  assert.equal(calls[0].path, '/v1/apps/owned/records/collections')
  await send('state.read')
  assert.equal(calls[1].path, '/v1/apps/owned/state')
  for (const method of ['records.mutate', 'actions.invoke']) {
    assert.equal((await send(method))?.code, 'read_only')
  }
  for (const method of ['records.patch', 'records.delete', 'actions.invoke', 'actionRuns.get', 'actionRuns.confirm', 'actionRuns.cancel', 'http.request', 'builds.publish']) {
    assert.ok((await send(method, {}, false))?.error)
  }
  assert.equal(calls.length, 2)
  const failedWrite = await handleAppMessage(
    {
      channel: 'kami-app',
      id: 'failed-write',
      method: 'records.mutate',
      args: { changes: [] }
    },
    'owned',
    async () => {
      throw Object.assign(Error('private'), { status: 409, code: 'app_record_change_id_reused' })
    }
  )
  assert.equal(failedWrite?.code, 'app_record_change_id_reused')
  assert.equal(calls.length, 2)
})

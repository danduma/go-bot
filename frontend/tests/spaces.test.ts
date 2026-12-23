import { strict as assert } from 'node:assert'
import { test } from 'node:test'
import { frameDocument, handleSpaceMessage, type SpaceRequest } from '../src/spaces/bridge.ts'

test('space bridge scopes paths and rejects arbitrary capabilities', async () => {
  const calls: { path: string; options?: RequestInit }[] = []
  const request: SpaceRequest = async <T>(path: string, options?: RequestInit) => {
    calls.push({ path, options })
    return { value: {} } as T
  }
  await handleSpaceMessage(
    { channel: 'kami-space', id: '1', method: 'data.read', args: { id: 'other', path: '/v1/settings/models' } },
    'owned',
    request
  )
  assert.equal(calls[0].path, '/v1/spaces/owned/data')
  const denied = await handleSpaceMessage(
    { channel: 'kami-space', id: '2', method: 'shell', args: { command: 'whoami' } },
    'owned',
    request
  )
  assert.ok(denied?.error)
  assert.equal(calls.length, 1)
  const invalid = await handleSpaceMessage(
    { channel: 'kami-space', id: '3', method: 'data.write', args: { value: [] } },
    'owned',
    request
  )
  assert.ok(invalid?.error)
  assert.equal(calls.length, 1)
  const saved = await handleSpaceMessage(
    { channel: 'kami-space', id: '4', method: 'data.write', args: { value: { notes: 'kept' } } },
    'owned',
    request
  )
  assert.ok(saved?.value)
  assert.deepEqual(JSON.parse(calls[1].options?.body as string), { value: { notes: 'kept' }, revision: 0 })
  const failed = await handleSpaceMessage({ channel: 'kami-space', id: '5', method: 'data.read' }, 'owned', async () => {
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

test('space preview permits scoped reads and removed Agent capabilities stay unavailable', async () => {
  const calls: { path: string; options?: RequestInit }[] = []
  const request: SpaceRequest = async <T>(path: string, options?: RequestInit) => {
    calls.push({ path, options })
    return { sequence: '2' } as T
  }
  const send = (method: string, args: Record<string, unknown> = {}, preview = true) =>
    handleSpaceMessage({ channel: 'kami-space', id: 'read', method, args }, 'owned', request, preview)
  await send('data.read')
  assert.equal(calls[0].path, '/v1/spaces/owned/data')
  await send('state.read')
  assert.equal(calls[1].path, '/v1/spaces/owned/state')
  for (const method of ['data.write', 'actions.invoke']) {
    assert.equal((await send(method))?.code, 'read_only')
  }
  for (const method of ['records.list', 'records.get', 'records.patch', 'records.delete', 'actions.invoke', 'actionRuns.get', 'actionRuns.confirm', 'actionRuns.cancel', 'http.request', 'builds.publish']) {
    assert.ok((await send(method, {}, false))?.error)
  }
  assert.equal(calls.length, 2)
  const failedWrite = await handleSpaceMessage(
    {
      channel: 'kami-space',
      id: 'failed-write',
      method: 'data.write',
      args: { value: {} }
    },
    'owned',
    async () => {
      throw Object.assign(Error('private'), { status: 409 })
    }
  )
  assert.equal(failedWrite?.code, 'data_changed')
  assert.equal(calls.length, 2)
})

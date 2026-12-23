import test from 'node:test'
import assert from 'node:assert/strict'
import { mediaProgress } from '../src/spaces/media.ts'
import { handleSpaceMessage } from '../src/spaces/bridge.ts'
import type { SpaceMediaTransport } from '../src/spaces/media.ts'

test('native Int64 upload counters are safe for React percentages and JSON', () => {
  const progress = mediaProgress(128n, 256n)
  assert.equal(Math.round(progress.loaded * 100 / progress.total), 50)
  assert.deepEqual(JSON.parse(JSON.stringify(progress)), { loaded: 128, total: 256 })
})

test('media preview reads cache but never opens picker or retry processing', async () => {
  const calls: string[] = []
  const transport = {
    thumbnail: async (space: string, key: string) => { calls.push(space + '/' + key); return { url: 'data:image/jpeg;base64,test' } },
    pick: async () => { throw Error('Picker must not open') },
    retry: async () => { throw Error('Processing must not start') },
  } as unknown as SpaceMediaTransport
  const media = { transport, signal: new AbortController().signal, progress: () => {} }
  const request = async <T>() => { throw Error('Unexpected API request') }
  const send = (method: string) => handleSpaceMessage({ channel: 'kami-space', id: 'reply', method, args: { assetId: 'asset', spaceId: 'untrusted' } }, 'current', request, true, media)
  assert.equal((await send('assets.thumbnail'))?.value && calls[0], 'current/asset')
  for (const method of ['assets.pick','assets.retry','assets.open','assets.download']) assert.equal((await send(method))?.code, 'read_only')
  assert.equal(calls.length, 1)
})

test('cancelled asset upload resolves null without exposing a failure', async () => {
  const transport = { pick: async () => { throw new DOMException('Cancelled', 'AbortError') } } as unknown as SpaceMediaTransport
  const result = await handleSpaceMessage({ channel: 'kami-space', id: 'upload', method: 'assets.pick' }, 'current', async <T>() => { throw Error('Unexpected API request') }, false, { transport, signal: new AbortController().signal, progress: () => {} })
  assert.equal(result?.value, null)
  assert.equal(result?.error, undefined)
})

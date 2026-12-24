import test from 'node:test'
import assert from 'node:assert/strict'
import { APIError, accountStartError, getHostStatus, onSignedOut, openAccount, signIn } from '../src/api/controller.ts'
import { signInError } from '../src/signInError.ts'

test('opening a stopped account checks Controller state before starting its Host', async () => {
  const original = globalThis.fetch
  const calls: { path: string; method: string }[] = []
  globalThis.fetch = async (input, options) => {
    const path = String(input)
    calls.push({ path, method: options?.method ?? 'GET' })
    assert.equal(new Headers(options?.headers).get('X-User-ID'), 'alice')
    if (path === '/v1/host') return Response.json({ status: 'stopped' })
    if (path === '/v1/host/start') return Response.json({ mainSessionId: 'stable-main' })
    throw new Error('Account lookup must not depend on a running Host: ' + path)
  }
  try {
    assert.equal((await getHostStatus('alice')).status, 'stopped')
    assert.equal((await openAccount('alice')).mainSessionId, 'stable-main')
    assert.deepEqual(calls, [{ path: '/v1/host', method: 'GET' }, { path: '/v1/host/start', method: 'POST' }])
  } finally { globalThis.fetch = original }
})

test('legacy settings errors describe the affected account without reporting a server outage', async () => {
  const original = globalThis.fetch
  globalThis.fetch = async () => Response.json({ error: 'legacy_account_settings' }, { status: 409 })
  try {
    await assert.rejects(openAccount('legacy'), error => {
      assert.ok(error instanceof APIError)
      assert.equal(error.status, 409)
      assert.equal(accountStartError(error), 'This account uses an older settings format and cannot be opened by this version. Its data has been preserved.')
      return true
    })
    assert.equal(accountStartError(new Error('private server details')), 'Could not start your Host. Try again.')
  } finally { globalThis.fetch = original }
})

test('only a refused session signs this device out', async () => {
  const original = globalThis.fetch
  let signedOut = 0, reply = () => Response.json({ error: 'sign_in_required' }, { status: 401 })
  globalThis.fetch = async () => reply()
  const stop = onSignedOut(() => { signedOut++ })
  try {
    await assert.rejects(getHostStatus('alice'))
    assert.equal(signedOut, 1)
    reply = () => Response.json({ error: 'wrong_credentials' }, { status: 401 })
    await assert.rejects(signIn('alice', 'wrong horse'), error => {
      assert.equal(signInError(error), 'Wrong account name or password.')
      return true
    })
    // A restarting server or a gateway in front of it must not cost the session.
    for (const status of [401, 502, 503]) {
      reply = () => new Response('gateway', { status })
      await assert.rejects(getHostStatus('alice'))
    }
    globalThis.fetch = async () => { throw new TypeError('offline') }
    await assert.rejects(getHostStatus('alice'))
    assert.equal(signedOut, 1)
  } finally { stop(); globalThis.fetch = original }
})

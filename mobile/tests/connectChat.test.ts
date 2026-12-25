import assert from 'node:assert/strict'
import test from 'node:test'
import { createServer } from 'node:http'
import { mobileConnectChat } from '../src/connections/calls.ts'
import { connectText } from '../../frontend/src/connections/text.ts'
import { googleSetup, signInAddress } from '../../frontend/src/connections/connectChat.ts'

test('phone recovers a saved sign-in and continuation through its signed-in transport', async () => {
  let state = 'signin'
  const requests: { path: string; owner?: string; method?: string }[] = []
  const server = createServer((req, res) => {
    requests.push({ path: req.url!, owner: req.headers['x-user-id'] as string, method: req.method })
    res.setHeader('Content-Type', 'application/json')
    res.end(JSON.stringify({ service: 'google', status: state, ...(state === 'signin' && { url: 'https://accounts.example/authorize' }) }))
  })
  await new Promise<void>(resolve => server.listen(0, '127.0.0.1', resolve))
  const address = server.address() as { port: number }
  const api = { request: async <T>(path: string, options?: RequestInit): Promise<T> => {
    const res = await fetch(`http://127.0.0.1:${address.port}${path}`, { ...options, headers: { 'X-User-Id': 'synthetic-phone' } })
    return res.json() as Promise<T>
  } }
  try {
    const calls = mobileConnectChat(api, 'chat/phone')
    assert.equal(calls('c1'), calls('c1'), 'the hook reads one stable operation per card')
    const signedOut = await calls('c1').read()
    assert.equal(signInAddress(signedOut.url), 'https://accounts.example/authorize')
    state = 'resuming'
    const reopened = mobileConnectChat(api, 'chat/phone')
    assert.equal((await reopened('c1').read()).status, 'resuming')
    state = 'completed'
    assert.equal((await reopened('c1').read()).status, 'completed')
    assert.ok(requests.every(req => req.path === '/v1/connectors/chat/chat%2Fphone/c1' && req.owner === 'synthetic-phone' && req.method === 'GET'))
  } finally { server.closeAllConnections(); await new Promise<void>(resolve => server.close(() => resolve())) }
})

test('both clients have all connection guidance in the nine supported languages', () => {
  const keys = [
    'New connections can only read. You can allow changes in Settings.',
    'Your task will continue after sign-in, even if you close Kami.',
    'Continuing your task…', 'Your task has continued.', 'Check this step',
    ...Object.values(googleSetup).flatMap(step => [step.title, step.text]),
  ] as const
  for (const language of ['zh-CN', 'zh-TW', 'es', 'ja', 'pt-BR', 'fr', 'de', 'ko']) {
    for (const key of keys) {
      assert.ok(connectText(language, key).trim())
      assert.notEqual(connectText(language, key), key, `${language}: ${key}`)
    }
  }
  assert.equal(signInAddress('javascript:alert(1)'), undefined)
  assert.equal(signInAddress('https://name:secret@example.invalid'), undefined)
})

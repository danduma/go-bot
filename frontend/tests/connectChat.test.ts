import assert from 'node:assert/strict'
import test from 'node:test'
import { createServer } from 'node:http'
import { connectChatCalls, googleSetup } from '../src/connections/connectChat.ts'

test('connect flow uses authenticated transport, durable identity and Host-checked steps', async () => {
  const received: { method: string; path: string; body: unknown; user: string | undefined }[] = []
  let step = 'project', status = 'setup'
  const server = createServer(async (req, res) => {
    let raw = ''; for await (const chunk of req) raw += chunk
    const body = raw ? JSON.parse(raw) : undefined
    received.push({ method: req.method!, path: req.url!, body, user: req.headers['x-user-id'] as string })
    if (req.url!.endsWith('/check')) {
      if (body.step !== step || body.values.invalid) { res.writeHead(400).end('{}'); return }
      step = step === 'project' ? 'personal' : 'credentials'
    }
    res.setHeader('Content-Type', 'application/json')
    res.end(JSON.stringify({ service: 'google', status, step }))
  })
  await new Promise<void>(resolve => server.listen(0, '127.0.0.1', resolve))
  const address = server.address() as { port: number }
  const send = async <T>(path: string, options?: RequestInit): Promise<T> => {
    const response = await fetch(`http://127.0.0.1:${address.port}` + path, { ...options, headers: { ...options?.headers, 'X-User-Id': 'synthetic-owner' } })
    if (!response.ok) throw Error(String(response.status))
    return response.json() as Promise<T>
  }
  try {
    const flow = connectChatCalls(send, 'chat/one', 'call/two')
    assert.equal((await flow.read()).step, 'project')
    await flow.start()
    await flow.start(['mail', 'files'])
    await assert.rejects(flow.check('project', { invalid: 'yes' }))
    assert.equal((await flow.read()).step, 'project')
    assert.equal((await flow.check('project', {})).step, 'personal')
    // A new client gets the Host's saved next step without a local-storage token.
    assert.equal((await connectChatCalls(send, 'chat/one', 'call/two').read()).step, 'personal')
    assert.equal((await flow.check('personal', {})).step, 'credentials')
    status = 'resuming'
    assert.equal((await flow.read()).status, 'resuming')
    status = 'completed'
    assert.equal((await flow.read()).status, 'completed')
    assert.ok(received.every(call => call.user === 'synthetic-owner'))
    assert.ok(received.every(call => call.path.startsWith('/v1/connectors/chat/chat%2Fone/call%2Ftwo')))
    assert.deepEqual(received[1].body, {}, 'the client cannot set access or submit its own continuation')
    assert.deepEqual(received[2].body, { permissions: ['mail', 'files'] })
    assert.deepEqual(received[3].body, { step: 'project', values: { invalid: 'yes' } })
    assert.equal(received.filter(call => /messages|approvals/.test(call.path)).length, 0)
  } finally { server.closeAllConnections(); await new Promise<void>(resolve => server.close(() => resolve())) }
})

test('Google guide has ordered Personal steps, direct links and the Host redirect', () => {
  assert.deepEqual(Object.keys(googleSetup), ['project', 'personal', 'credentials'])
  assert.match(googleSetup.personal.text, /Personal/)
  for (const step of Object.values(googleSetup)) assert.equal(new URL(step.url).hostname, 'console.cloud.google.com')
  assert.equal(new URL(googleSetup.personal.url).pathname, '/auth/overview/personal')
})

import assert from 'node:assert/strict'
import { mock, test } from 'node:test'
import { createServer, type ServerResponse } from 'node:http'
import { registerHooks } from 'node:module'
import { existsSync, readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import ts from 'typescript'
import { handleAppMessage } from '../../frontend/src/apps/bridge.ts'

// Node runs the phone's own client here. Only what the phone provides natively is
// replaced: its files are not used by live calls, and its fetch becomes Node's.
const native = 'data:text/javascript,' + encodeURIComponent(`
  export class Directory { exists = false }
  export class File {}
  export const Paths = {}, Platform = {}, deleteAppData = async () => {}
  export const mobileAppStorage = () => ({ read: async () => undefined, write: async () => {}, remove: async () => {} })
  export const mobileBuildDisk = () => ({}), mobileClientIdentity = async () => ({})
  export class MobileAppMedia {}
  export const fetch = (...args) => globalThis.fetch(...args)`)
registerHooks({
  resolve(specifier, context, next) {
    if (['react-native', 'expo/fetch', 'expo-file-system', '../../modules/app-view', '../appStorage', '../appMedia', './clientIdentity'].includes(specifier)) return { url: native, shortCircuit: true }
    if (specifier.startsWith('.') && context.parentURL?.startsWith('file:')) {
      const url = new URL(specifier + '.ts', context.parentURL)
      if (existsSync(url)) return { url: url.href, shortCircuit: true }
    }
    return next(specifier, context)
  },
  load(url, context, next) {
    if (!url.startsWith('file:') || !url.endsWith('.ts') || url.includes('/node_modules/')) return next(url, context)
    const { outputText } = ts.transpileModule(readFileSync(fileURLToPath(url), 'utf8'), { compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2022 } })
    return { format: 'module', source: outputText, shortCircuit: true }
  },
})
const { Controller } = await import('../src/api.ts')
const { mobileAppCache } = await import('../src/apps/mobile.ts')

async function phone(answer: (path: string, response: ServerResponse) => void) {
  const server = createServer((request, response) => { request.resume(); request.on('end', () => answer(request.url!, response)) })
  await new Promise<void>(resolve => server.listen(0, '127.0.0.1', resolve))
  const address = 'http://127.0.0.1:' + (server.address() as { port: number }).port
  const cache = mobileAppCache(new Controller({ server: address, account: 'synthetic' }, { userId: 'synthetic', token: '', appAccess: '' }))
  return {
    cache,
    call: (method: string) => handleAppMessage({ channel: 'kami-app', id: '1', method, args: { url: 'https://weather.example', prompt: 'x', schema: {} } }, 'owned', cache.request),
    close: () => { server.closeAllConnections(); server.close() },
  }
}

for (const [method, seconds] of [['ask', 300], ['fetch', 30]] as const) test(`the phone waits for kami.${method} as long as the Host may work on it`, async () => {
  let arrived!: (response: ServerResponse) => void
  const waiting = new Promise<ServerResponse>(resolve => { arrived = resolve })
  const app = await phone((_, response) => arrived(response))
  mock.timers.enable({ apis: ['setTimeout'] })
  try {
    const reply = app.call(method)
    const response = await waiting
    mock.timers.tick(seconds * 1000)
    response.setHeader('content-type', 'application/json')
    response.end('{"value":"late"}')
    assert.deepEqual((await reply)?.value, { value: 'late' })
  } finally { mock.timers.reset(); app.close() }
})

test('other app requests on the phone keep the short deadline', async () => {
  let arrived!: () => void
  const waiting = new Promise<void>(resolve => { arrived = resolve })
  const app = await phone(() => arrived())
  mock.timers.enable({ apis: ['setTimeout'] })
  try {
    const refused = assert.rejects(app.cache.request('/v1/apps/ask'))
    await waiting
    mock.timers.tick(20_000)
    await refused
  } finally { mock.timers.reset(); app.close() }
})

test('a live call on the phone reports the refusal of the Host, and a proxy error without a body', async () => {
  const app = await phone((path, response) => {
    if (path.endsWith('/ask')) { response.statusCode = 403; response.end('{"error":"app_ask_refused"}') } else { response.statusCode = 502; response.end() }
  })
  try {
    assert.deepEqual(await app.call('ask'), { channel: 'kami-app-result', id: '1', code: 'app_ask_refused', error: 'app_ask_refused' })
    // The page takes a reply with an empty error for a success.
    assert.deepEqual(await app.call('fetch'), { channel: 'kami-app-result', id: '1', code: 'request_failed', error: 'request_failed' })
  } finally { app.close() }
})

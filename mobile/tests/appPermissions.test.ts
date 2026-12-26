import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createServer } from 'node:http'
import { createRequire } from 'node:module'
import test from 'node:test'
import ts from 'typescript'
import type { AppGrantsView } from '../../frontend/src/apps/grants.ts'

const frontendRequire = createRequire(new URL('../../frontend/package.json', import.meta.url))
const source = () => readFileSync(new URL('../src/apps/AppPermissions.tsx', import.meta.url), 'utf8')
const defaults = (): AppGrantsView => ({ market: true, declaredNetwork: ['https://weather.example/v1'], hasJobs: false, allowAsk: false, allowJobs: false, networkOrigins: [], connections: [], allowConnectionWrites: false })
type Element = { type: unknown; props: Record<string, any> }

// Run the production component and shared HTTP helpers. Native controls are plain
// elements; a small hook driver lets Node press them without a phone or GUI.
async function panel(context: test.TestContext) {
  let current = defaults(), failLoad = false, failSave = false, connectorsUnavailable = false
  let release: (() => void) | undefined
  const calls: { path: string; method: string; body?: any }[] = []
  const server = createServer(async (request, response) => {
    let body = ''
    for await (const part of request) body += part
    const call = { path: request.url!, method: request.method!, ...(body ? { body: JSON.parse(body) } : {}) }
    calls.push(call)
    response.setHeader('Content-Type', 'application/json')
    if (call.path === '/v1/connectors') {
      if (connectorsUnavailable) { response.writeHead(503).end('{}'); return }
      response.end(JSON.stringify({ connections: [{ id: 'calendar', name: 'Work calendar', service: 'Google', account: 'test@example.invalid' }] })); return
    }
    assert.equal(call.path, '/v1/apps/market/grants')
    if ((call.method === 'PUT' && failSave) || (call.method === 'GET' && failLoad)) { response.writeHead(500).end('{}'); return }
    if (call.method === 'PUT') {
      if (release) await new Promise<void>(resolve => { release = resolve })
      current = { ...current, ...call.body }
    }
    response.end(JSON.stringify(current))
  })
  await new Promise<void>(resolve => server.listen(0, '127.0.0.1', resolve))
  context.after(() => { server.closeAllConnections(); server.close() })
  const address = 'http://127.0.0.1:' + (server.address() as { port: number }).port
  let pending = 0
  const cache = { request: async (path: string, init?: RequestInit) => {
    pending++
    try {
      const response = await fetch(address + path, init)
      if (!response.ok) throw Error('request failed')
      return await response.json()
    } finally { pending-- }
  } }
  const states: any[] = [], effects: { deps: unknown[]; cleanup?: () => void }[] = []
  let index = 0, effectIndex = 0, dirty = true, tree: Element, language = 'en'
  const react = {
    useState(initial: any) {
      const slot = index++
      if (!(slot in states)) states[slot] = typeof initial === 'function' ? initial() : initial
      return [states[slot], (next: any) => { states[slot] = typeof next === 'function' ? next(states[slot]) : next; dirty = true }]
    },
    useEffect(effect: () => (() => void) | undefined, deps: unknown[]) {
      const slot = effectIndex++, previous = effects[slot]
      if (previous && deps.every((value, i) => Object.is(value, previous.deps[i]))) return
      previous?.cleanup?.()
      effects[slot] = { deps, cleanup: effect() }
    },
  }
  const shared = frontendRequire('./src/apps/grants.ts')
  const exports: Record<string, any> = {}
  const code = ts.transpileModule(source(), { compilerOptions: { module: ts.ModuleKind.CommonJS, jsx: ts.JsxEmit.ReactJSX, target: ts.ScriptTarget.ES2022 } }).outputText
  new Function('require', 'exports', code)((name: string) => {
    if (name === 'react') return react
    if (name === 'react-native') return Object.fromEntries(['Pressable', 'Switch', 'Text', 'TextInput', 'View'].map(key => [key, key]))
    if (name.endsWith('/cacheContext')) return { useAppCache: () => cache }
    if (name.endsWith('/grants')) return shared
    if (name === '../locale') return { useLocale: () => ({ language }) }
    if (name === '../ui') return { Hint: 'Hint' }
    return frontendRequire(name)
  }, exports)
  function render() {
    for (let pass = 0; dirty && pass < 10; pass++) {
      dirty = false; index = 0; effectIndex = 0
      tree = exports.AppPermissions({ id: 'market' })
    }
  }
  function nodes(): Element[] {
    render()
    const walk = (value: any): Element[] => Array.isArray(value) ? value.flatMap(walk) : value?.props ? [value, ...walk(value.props.children)] : []
    return walk(tree)
  }
  async function settle() {
    for (let i = 0; i < 50; i++) {
      await new Promise(resolve => setTimeout(resolve, 5)); render()
      if (!pending && !dirty) return
    }
  }
  const find = (label: string) => {
    const node = nodes().find(node => node.props.accessibilityLabel === label)
    assert.ok(node, 'control: ' + label)
    return node
  }
  context.after(() => effects.forEach(effect => effect.cleanup?.()))
  render()
  return { calls, shared, nodes, find, settle, current: () => current,
    open: async () => { nodes().find(node => node.props.accessibilityRole === 'button')!.props.onPress(); render(); await settle() },
    copy: () => shared.appGrantsCopy(language), language: (value: string) => { language = value; dirty = true },
    failLoad: (value = true) => { failLoad = value }, failSave: () => { failSave = true }, noConnectors: () => { connectorsUnavailable = true },
    holdSave: () => { release = () => {} }, releaseSave: () => { release?.(); release = undefined },
  }
}

test('mobile market permissions load on expansion and save each capability through the shared client', async context => {
  const p = await panel(context), c = p.copy()
  assert.equal(p.calls.length, 0)
  await p.open()
  assert.ok(p.nodes().some(node => node.props.children === 'https://weather.example/v1'))
  assert.ok(p.nodes().some(node => node.props.children === c.noJobs))
  assert.equal(p.find(c.allowConnectionWrites).props.disabled, true)
  for (const label of [c.allowAsk, c.allowJobs, 'Work calendar']) {
    p.find(label).props.onValueChange(true); await p.settle()
  }
  assert.equal(p.find(c.allowConnectionWrites).props.disabled, false)
  p.find(c.allowConnectionWrites).props.onValueChange(true); await p.settle()
  p.nodes().find(node => node.type === 'TextInput')!.props.onChangeText('http://192.168.1.50:8123')
  p.find(c.add).props.onPress(); await p.settle()
  assert.deepEqual(p.current().networkOrigins, ['http://192.168.1.50:8123'])
  p.find(c.remove + ': http://192.168.1.50:8123').props.onPress(); await p.settle()
  assert.deepEqual(p.current(), { ...defaults(), allowAsk: true, allowJobs: true, connections: ['calendar'], allowConnectionWrites: true })
  for (const call of p.calls.filter(call => call.method === 'PUT')) {
    assert.deepEqual(Object.keys(call.body).sort(), ['allowAsk', 'allowJobs', 'networkOrigins', 'connections', 'allowConnectionWrites'].sort())
  }
})

test('mobile controls disable during save and preserve saved values with an inline error on failure', async context => {
  const p = await panel(context), c = p.copy()
  await p.open()
  p.holdSave(); p.find(c.allowAsk).props.onValueChange(true)
  // Wait for the HTTP request to reach the local server.
  while (!p.calls.some(call => call.method === 'PUT')) await new Promise(resolve => setTimeout(resolve, 5))
  assert.equal(p.find(c.allowJobs).props.disabled, true)
  assert.equal(p.nodes().find(node => node.type === 'TextInput')!.props.editable, false)
  p.releaseSave(); await p.settle()
  p.failSave(); p.find(c.allowJobs).props.onValueChange(true); await p.settle()
  assert.equal(p.find(c.allowJobs).props.value, false)
  assert.ok(p.nodes().some(node => node.props.error && node.props.children === c.failed))
})

test('unavailable connectors leave mobile AI and jobs usable; load failures can retry by reopening', async context => {
  const p = await panel(context), c = p.copy()
  p.noConnectors(); await p.open()
  assert.ok(p.nodes().some(node => node.props.children === c.noConnections))
  p.find(c.allowAsk).props.onValueChange(true); await p.settle()
  assert.equal(p.current().allowAsk, true)
  // A new panel exercises the grant-load failure separately.
  const failed = await panel(context)
  failed.failLoad(); await failed.open()
  assert.ok(failed.nodes().some(node => node.props.error && node.props.children === c.failed))
  failed.failLoad(false)
  await failed.open(); await failed.open()
  assert.equal(failed.find(c.allowJobs).props.value, false)
})

test('mobile permissions mount only for the live market app', () => {
  const source = readFileSync(new URL('../src/AppActionsSheet.tsx', import.meta.url), 'utf8')
  const code = ts.transpileModule(source, { compilerOptions: { module: ts.ModuleKind.CommonJS, jsx: ts.JsxEmit.ReactJSX } }).outputText
  for (const [snapshot, market] of [[false, true], [true, false], [false, undefined]]) {
    const exports: Record<string, any> = {}
    const app = { id: 'market', title: 'Test app', market: snapshot }
    const context = {
      react: { useState: (value: unknown) => [value, () => {}], useEffect: () => {}, useContext: () => ({ list: [] }) },
      'react-native': { ActivityIndicator: 'ActivityIndicator', Pressable: 'Pressable', Text: 'Text', View: 'View' },
      '../../frontend/src/apps/cacheContext': { useAppCache: () => ({}), useApps: () => ({ rows: [{ ...app, market }] }) },
      '../../frontend/src/apps/useChange': { useAsked: () => ({}) },
      './locale': { useLocale: () => ({ t: (value: string) => value, language: 'en' }) },
      './apps/AppPermissions': { AppPermissions: 'AppPermissions' },
      './apps/StoredKeyPermissions': { FetchPermissions: 'FetchPermissions' },
      './apps/JobRuns': { JobRuns: 'JobRuns' }, './apps/ModelUse': { ModelUse: 'ModelUse' },
      './AppTopic': { AppTopic: 'AppTopic' },
      './apps/AppHistory': { AppVersions: 'AppVersions', MenuRow: 'MenuRow', UndoChange: 'UndoChange' },
      './ui': { Sheet: 'Sheet', SheetScroll: 'SheetScroll', Hint: 'Hint' },
      './agents/Bell': {}, 'lucide-react-native': { Pin: 'Pin', Trash2: 'Trash2' },
    } as Record<string, any>
    new Function('require', 'exports', code)((name: string) => context[name] ?? (name.includes('jsx-runtime') ? frontendRequire(name) : {}), exports)
    const sheet = exports.AppActionsSheet({ app, onClose() {} })
    const walk = (value: any): Element[] => Array.isArray(value) ? value.flatMap(walk) : value?.props ? [value, ...walk(value.props.children)] : []
    const controls = walk(sheet.props.children(() => {})).filter(node => node.type === 'AppPermissions')
    assert.equal(controls.length, market ? 1 : 0)
    if (market) assert.equal(controls[0].props.id, app.id)
  }
})

test('mobile permissions use the shared copy in all nine languages', async context => {
  const p = await panel(context)
  await p.open()
  for (const language of ['en', 'zh-CN', 'zh-TW', 'es', 'ja', 'pt-BR', 'fr', 'de', 'ko']) {
    p.language(language)
    const c = p.copy()
    assert.ok(p.nodes().some(node => node.props.children === c.title))
    assert.equal(p.find(c.allowAsk).props.value, false)
    assert.equal(p.nodes().find(node => node.type === 'TextInput')!.props.placeholder, c.originPlaceholder)
  }
})

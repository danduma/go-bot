import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createServer, type IncomingHttpHeaders } from 'node:http'
import type { AddressInfo } from 'node:net'
import { createRequire } from 'node:module'
import test, { type TestContext } from 'node:test'
import type * as ReactTypes from 'react'
import ts from 'typescript'
import languages from '../../frontend/src/i18n/languages.cjs'
import { signInError } from '../../frontend/src/signInError.ts'
import { certificateProblem, reachServer } from '../src/signIn/address.ts'
import { readPairing } from '../src/signIn/pairing.ts'
import * as strings from '../src/signIn/strings.ts'

const frontendRequire = createRequire(new URL('../../frontend/package.json', import.meta.url))
const React: typeof ReactTypes = frontendRequire('react')
type Values = Record<string, any>
type Element = ReactTypes.ReactElement<Values>

const source = (file: string) => ts.createSourceFile(file, readFileSync(new URL('../' + file, import.meta.url), 'utf8'), ts.ScriptTarget.Latest, true, ts.ScriptKind.TSX)
function declared(file: string, ...names: string[]) {
  const parsed = source(file), found = new Map<string, string>()
  const visit = (node: ts.Node) => {
    const name = ts.isFunctionDeclaration(node) || ts.isClassDeclaration(node) ? node.name?.text : ts.isVariableStatement(node) ? node.declarationList.declarations[0].name.getText(parsed) : undefined
    if (name && names.includes(name) && !found.has(name)) found.set(name, node.getText(parsed).replace(/^export /, ''))
    ts.forEachChild(node, visit)
  }
  visit(parsed)
  assert.deepEqual([...found.keys()].sort(), [...names].sort(), file)
  return [...found.values()].join('\n')
}
function evaluate(code: string, result: string, bindings: Values) {
  const js = ts.transpileModule(code + `\nexports.result = ${result}`, { compilerOptions: { jsx: ts.JsxEmit.ReactJSX, module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 } }).outputText
  const exports: Values = {}
  new Function('require', 'exports', ...Object.keys(bindings), js)(frontendRequire, exports, ...Object.values(bindings))
  return exports.result
}

// The app's own request code, over real HTTP.
const api = evaluate(declared('src/api.ts', 'ApiError', 'normalizeProfile', 'normalizeServer', 'askServer', 'json', 'Controller'), '{ ApiError, normalizeProfile, normalizeServer, askServer, Controller }', {
  fetch, certificateProblem, SignInProblem: strings.SignInProblem, Platform: { OS: 'android' }, requestDeadline: () => 5000,
})
type Request = { method?: string; path?: string; headers: IncomingHttpHeaders; body: string }
async function server(context: TestContext, redeem: { status: number; body: unknown }) {
  const requests: Request[] = []
  const http = createServer(async (request, response) => {
    let body = ''
    for await (const part of request) body += part
    requests.push({ method: request.method, path: request.url, headers: request.headers, body })
    if (request.url === '/readyz') { response.end(); return }
    response.writeHead(redeem.status, { 'Content-Type': 'application/json' }).end(JSON.stringify(redeem.body))
  })
  await new Promise<void>(resolve => http.listen(0, '127.0.0.1', resolve))
  context.after(() => { http.closeAllConnections(); http.close() })
  return { address: '127.0.0.1:' + (http.address() as AddressInfo).port, requests }
}
const session = { userId: 'synthetic', token: 'synthetic-token', appAccess: 'synthetic-access' }

/** App.tsx's own pairing flow, with React's state in a plain object. */
function app(open = async () => {}) {
  const state: Values = { method: 'scan' }, saved: Values[] = [], opened: Values[] = []
  const set = (name: string) => (value: unknown) => { state[name] = value }
  const pair = evaluate(declared('App.tsx', 'connectionError', 'failed', 'keep', 'pair'), 'pair', {
    ...api, reachServer, signInError, SignInProblem: strings.SignInProblem, problem: String,
    setError: set('error'), setBusy: set('busy'), setSession: set('session'), setFields: set('fields'), setServerView: set('serverView'), setMethod: set('method'),
    saveSession: async (value: Values) => { saved.push(value) }, saveProfile: (profile: Values) => { saved.push(profile) },
    open: async (profile: Values, current: Values) => { opened.push({ profile, current }); await open() },
  }) as (pairing: { server: string; code: string }) => Promise<void>
  return { state, saved, opened, pair }
}

test('a code signs in, and its session is saved and opened like any other', async context => {
  const { address, requests } = await server(context, { status: 200, body: session })
  const page = app()
  await page.pair({ server: 'http://' + address, code: 'synthetic-code' })
  const profile = { server: 'http://' + address, account: 'synthetic' }
  assert.deepEqual(page.saved, [session, profile])
  assert.deepEqual(page.opened, [{ profile, current: session }])
  assert.deepEqual([page.state.error, page.state.busy], ['', false])
  const redeemed = requests.filter(request => request.path === '/v1/pairings/redeem')
  assert.equal(redeemed.length, 1)
  assert.equal(redeemed[0].method, 'POST')
  assert.deepEqual(JSON.parse(redeemed[0].body), { code: 'synthetic-code' })
  assert.equal(redeemed[0].headers['x-kami-session'], 'token')
  assert.equal(redeemed[0].headers.authorization, undefined)
})
test('the manual form signs in to an existing account, and a bare public address uses HTTPS', async () => {
  const requests: Values[] = [], state: Values = {}, opened: Values[] = []
  const { Controller, ...rest } = evaluate(declared('src/api.ts', 'ApiError', 'normalizeProfile', 'normalizeServer', 'askServer', 'json', 'Controller'), '{ ApiError, normalizeProfile, normalizeServer, askServer, Controller }', {
    certificateProblem, SignInProblem: strings.SignInProblem, Platform: { OS: 'android' }, requestDeadline: () => 5000,
    fetch: async (url: string, init: Values) => { requests.push({ url, method: init.method, body: init.body }); return Response.json(session) },
  })
  const connect = evaluate(declared('App.tsx', 'connectionError', 'failed', 'keep', 'connect'), 'connect', {
    ...rest, Controller, reachServer, signInError, SignInProblem: strings.SignInProblem, problem: String,
    fields: { server: 'kami.example.ts.net:42624', account: 'synthetic' }, password: 'pw', known: undefined,
    setError: (value: string) => { state.error = value }, setBusy() {}, setSession() {}, saveSession: async () => {}, saveProfile() {},
    open: async (profile: Values) => { opened.push(profile) },
  }) as () => Promise<void>
  await connect()
  assert.equal(state.error, '')
  assert.deepEqual(opened, [{ server: 'https://kami.example.ts.net:42624', account: 'synthetic' }])
  assert.deepEqual(requests, [
    { url: 'https://kami.example.ts.net:42624/readyz', method: undefined, body: undefined },
    { url: 'https://kami.example.ts.net:42624/v1/session', method: 'POST', body: JSON.stringify({ userId: 'synthetic', password: 'pw' }) },
  ])
})
test('a bare local address finds the plain HTTP server, and only the chosen address gets the code', async context => {
  const { address, requests } = await server(context, { status: 200, body: session })
  const page = app()
  await page.pair({ server: address, code: 'synthetic-code' })
  assert.equal(page.opened[0].profile.server, 'http://' + address)
  const [probe] = requests
  assert.equal(probe.path, '/readyz')
  assert.equal(probe.body, '')
  for (const name of ['authorization', 'cookie', 'x-user-id', 'x-kami-session']) assert.equal(probe.headers[name], undefined, name)
  assert.equal(requests.filter(request => request.body.includes('synthetic-code')).length, 1)
})
for (const [status, reason] of [[400, 'codeExpired'], [410, 'codeExpired'], [404, 'serverTooOld']] as const) {
  test(`a code refused with ${status} says why and signs nobody in`, async context => {
    const { address } = await server(context, { status, body: { error: 'synthetic' } })
    const page = app()
    await page.pair({ server: 'http://' + address, code: 'used' })
    assert.deepEqual([page.state.error, page.state.busy, page.state.method], [reason, false, 'scan'])
    assert.deepEqual([page.saved, page.opened], [[], []])
  })
}
test('when the Host does not start, the used code still leaves the account signed in', async context => {
  const { address } = await server(context, { status: 200, body: session })
  const page = app(async () => { throw new Error('offline') })
  await page.pair({ server: 'http://' + address, code: 'synthetic-code' })
  assert.deepEqual(page.state.session, session)
  assert.equal(page.state.method, 'manual')
  assert.equal(page.state.fields.account, 'synthetic')
  assert.ok(page.state.error)
})

// The forms, drawn by hand so that each press and scan shows its effect.
const named = (name: string) => Object.assign(() => null, { displayName: name })
const parts = Object.fromEntries(['View', 'Text', 'Pressable', 'CameraView', 'Button', 'Field', 'Hint', 'QrCode', 'Link2', 'KeyboardIcon'].map(name => [name, named(name)]))
function form(name: string, props: Values, phone: Values = {}) {
  const cells: unknown[] = []
  let at = 0, cleanup: (() => void) | undefined
  const cell = (first: unknown) => { const i = at++; if (!(i in cells)) cells[i] = first; return i }
  const Component = evaluate(declared('src/signIn/SignInMethods.tsx', name, 'methods', 'useText'), name, {
    ...parts, readPairing, signInText: strings.signInText, styles: {}, s: {}, ink: '', muted: '', StyleSheet: {},
    useLocale: () => ({ language: 'en', t: (key: string) => key }),
    useState: (first: unknown) => { const i = cell(first); return [cells[i], (next: unknown) => { cells[i] = next }] },
    useRef: (first: unknown) => cells[cell({ current: first })],
    useEffect: (effect: () => () => void) => { cleanup ??= effect() },
    ...phone,
  })
  function all(type?: unknown) {
    at = 0
    const found: Element[] = []
    const visit = (node: ReactTypes.ReactNode) => React.Children.forEach(node, child => {
      if (!React.isValidElement<Values>(child)) return
      if (!type || child.type === type) found.push(child)
      visit(child.props.children)
    })
    visit(Component(props))
    return found
  }
  const button = (label: string) => all(parts.Button).find(item => item.props.label === label)
  const hint = () => all(parts.Hint)[0].props.children
  return { all, button, hint, leave: () => cleanup?.() }
}
const settle = () => new Promise(resolve => setImmediate(resolve))
const [valid] = (JSON.parse(readFileSync(new URL('./pairingVectors.json', import.meta.url), 'utf8')) as { valid: { text: string; server: string; code: string }[] }).valid
const en = (key: strings.SignInText) => strings.signInText('en', key)

function scanner(answer: () => Promise<Values>) {
  const seen = { asked: 0, settings: 0, pairings: [] as Values[] }
  const page = form('ScanForm', { busy: false, onEdit() {}, onPairing: (pairing: Values) => seen.pairings.push(pairing) }, {
    Camera: { requestCameraPermissionsAsync: () => { seen.asked++; return answer() } }, Linking: { openSettings: async () => { seen.settings++ } },
  })
  return { seen, page, camera: () => page.all(parts.CameraView)[0] }
}
test('the camera is asked for after a tap, and one code is used once', async () => {
  const { seen, page, camera } = scanner(async () => ({ granted: true }))
  assert.equal(camera(), undefined)
  assert.equal(seen.asked, 0)
  page.button(en('startScan'))!.props.onPress(); await settle()
  assert.equal(seen.asked, 1)
  const { onBarcodeScanned, barcodeScannerSettings } = camera().props
  assert.deepEqual(barcodeScannerSettings, { barcodeTypes: ['qr'] })
  onBarcodeScanned({ data: 'https://example.com' })
  assert.equal(page.hint(), en('notPairing'))
  assert.ok(camera(), 'another QR code leaves the camera on')
  for (let i = 0; i < 3; i++) onBarcodeScanned({ data: valid.text })
  assert.deepEqual(seen.pairings, [{ server: valid.server, code: valid.code }])
  assert.equal(camera(), undefined)
})
test('without the camera, the form offers the settings and can ask again', async () => {
  let granted = false
  const { seen, page, camera } = scanner(async () => ({ granted }))
  page.button(en('startScan'))!.props.onPress(); await settle()
  assert.equal(camera(), undefined)
  assert.equal(page.hint(), en('cameraDenied'))
  page.button(en('openSettings'))!.props.onPress()
  assert.equal(seen.settings, 1)
  granted = true
  page.button(en('startScan'))!.props.onPress(); await settle()
  assert.ok(camera())
  camera().props.onMountError()
  assert.equal(page.hint(), en('cameraFailed'))
  assert.equal(camera(), undefined)
})
test('leaving the tab while the phone asks does not open the camera', async () => {
  const { page, camera } = scanner(async () => ({ granted: true }))
  page.all(); page.button(en('startScan'))!.props.onPress(); page.leave(); await settle()
  assert.equal(camera(), undefined)
})
test('a connection string can be pasted, and password managers leave it alone', async () => {
  const pairings: Values[] = []
  const page = form('StringForm', { busy: false, onEdit() {}, onPairing: (pairing: Values) => pairings.push(pairing) }, { Clipboard: { getStringAsync: async () => valid.text + '\n' } })
  const field = () => page.all(parts.Field)[0].props
  assert.deepEqual([field().autoComplete, field().textContentType, field().importantForAutofill], ['off', 'none', 'no'])
  assert.equal(page.button(en('connect'))!.props.disabled, true)
  field().onChangeText('kami'); page.button(en('connect'))!.props.onPress()
  assert.equal(page.hint(), en('notPairing'))
  assert.deepEqual(pairings, [])
  page.button('Paste')!.props.onPress(); await settle()
  assert.equal(field().value, valid.text)
  assert.ok(!page.hint())
  page.button(en('connect'))!.props.onPress()
  assert.deepEqual(pairings, [{ server: valid.server, code: valid.code }])
})
test('the three tabs say which one is open', () => {
  const chosen: string[] = []
  const tabs = form('SignInTabs', { value: 'string', disabled: false, onChange: (id: string) => chosen.push(id) }).all(parts.Pressable)
  assert.deepEqual(tabs.map(tab => [tab.props.accessibilityLabel, tab.props.accessibilityState.selected]), [['Scan QR', false], ['Connection string', true], ['Manual', false]])
  tabs.forEach(tab => tab.props.onPress())
  assert.deepEqual(chosen, ['scan', 'string', 'manual'])
})
test('every sign-in text is there in all nine languages', () => {
  const keys = [...readFileSync(new URL('../src/signIn/strings.ts', import.meta.url), 'utf8').split("'zh-CN': {")[0].matchAll(/^ {4}(\w+): /gm)].map(match => match[1])
  assert.equal(languages.languages.length, 9)
  assert.ok(keys.length > 10 && keys.every(strings.isSignInText))
  for (const { id } of languages.languages) for (const key of keys) assert.ok(strings.signInText(id, key as strings.SignInText)?.trim(), `${id}: ${key}`)
})

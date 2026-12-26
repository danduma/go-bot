import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import test from 'node:test'
import type * as ReactTypes from 'react'
import ts from 'typescript'

// Use one React instance with its matching server renderer.
const frontendRequire = createRequire(new URL('../../frontend/package.json', import.meta.url))
const React: typeof ReactTypes = frontendRequire('react')
const { renderToStaticMarkup } = frontendRequire('react-dom/server')
type Props = Record<string, unknown>

function parse(file: string) {
  return ts.createSourceFile(file, readFileSync(new URL('../' + file, import.meta.url), 'utf8'), ts.ScriptTarget.Latest, true, ts.ScriptKind.TSX)
}
function evaluate(code: string, bindings: Props) {
  const js = ts.transpileModule(code, { compilerOptions: { jsx: ts.JsxEmit.ReactJSX, module: ts.ModuleKind.CommonJS } }).outputText
  const exports: Props = {}
  new Function('require', 'exports', ...Object.keys(bindings), js)(frontendRequire, exports, ...Object.values(bindings))
  return exports.result
}

const named = (file: string, name: string) => {
  const source = parse(file)
  let found = ''
  const visit = (node: ts.Node) => {
    if (ts.isFunctionDeclaration(node) && node.name?.text === name) found ||= node.getText(source)
    ts.forEachChild(node, visit)
  }
  visit(source)
  assert.ok(found, `${name} is in ${file}`)
  return found
}
const Plain = ({ children }: { children?: ReactTypes.ReactNode }) => React.createElement('div', null, children)
let seen: Props[] = [], buttons: Props[] = []
const Pressable = (props: Props) => { buttons.push(props); return React.createElement('div', null, props.children as ReactTypes.ReactNode) }
const Field = evaluate(named('src/ui.tsx', 'Field') + '\nexports.result = Field', {
  View: Plain, Text: Plain, TextInput: (props: Props) => { seen.push(props); return null }, s: {}, quiet: '',
})
const normalizeServer = evaluate(named('src/api.ts', 'normalizeServer') + '\nexports.result = normalizeServer', {})
const completeServer = evaluate(named('App.tsx', 'completeServer') + '\nexports.result = completeServer', { normalizeServer })
const app = parse('App.tsx')
let card = ''
const findCard = (node: ts.Node) => {
  if (ts.isJsxElement(node) && node.openingElement.getText(app) === '<View style={styles.manualForm}>') card = node.getText(app)
  ts.forEachChild(node, findCard)
}
findCard(app)
assert.ok(card, 'App.tsx has the manual sign-in form')

// Render the manual sign-in form itself through the shared Field, and return what
// reaches the native text inputs. `render` shows the form after a change.
function inputs(create: boolean, address = 'http://192.0.2.1:8080') {
  const edits: Props[] = [], state = { serverView: 'new' }
  function render() {
    seen = []
    buttons = []
    const panel = evaluate(`exports.result = ${card}`, {
      Field, Panel: Plain, View: Plain, Text: Plain, Pressable, Button: Plain, Hint: Plain,
      Server: Plain, Eye: Plain, EyeOff: Plain, LogIn: Plain, styles: {}, s: {}, muted: '',
      create, t: (key: string) => key, fields: { server: address, account: 'synthetic' }, password: '', error: '',
      known: undefined, connecting: false, restoring: false, busy: false, passwordShown: false, ready: false,
      serverView: state.serverView, setServerView: (view: string) => { state.serverView = view }, completeServer,
      edit: (next: Props) => edits.push(next), setPassword() {}, setPasswordShown() {}, setCreate() {}, setError() {}, connect() {},
    }) as ReactTypes.ReactElement<{ children: ReactTypes.ReactNode[] }>
    const html = renderToStaticMarkup(panel)
    const input = (label: string) => seen.find(props => props.accessibilityLabel === label)!
    const slot = panel.props.children.findIndex(child => React.isValidElement<Props>(child) && child.props.label === '账号')
    return { server: input('服务器地址'), account: input('账号'), password: input('Password'), buttons, slot, html }
  }
  return { ...render(), edits, state, render }
}
const reopen = (button: Props) => (button.onPress as () => void)()
// The field takes the focus as it returns, so no password manager is still
// working for the account or password while the address can be filled.
function assertEditing(server: Props, address: string) {
  assert.equal(server.value, address)
  assert.equal(server.autoFocus, true)
}
const hints = ({ autoComplete, textContentType, importantForAutofill }: Props) => ({ autoComplete, textContentType, importantForAutofill })

for (const create of [false, true]) {
  const form = create ? 'account creation' : 'sign in'
  test(`${form}: password managers skip the server address, which still takes typing and paste`, () => {
    const { server, edits } = inputs(create)
    assert.deepEqual(hints(server), { autoComplete: 'off', textContentType: 'none', importantForAutofill: 'no' })
    assert.equal(server.value, 'http://192.0.2.1:8080')
    assert.equal(server.editable, true)
    assert.notEqual(server.contextMenuHidden, true)
    ;(server.onChangeText as (text: string) => void)('http://192.0.2.2:8080')
    assert.deepEqual(edits, [{ server: 'http://192.0.2.2:8080' }])
  })
  test(`${form}: the account and password carry their own hints`, () => {
    const { account, password } = inputs(create)
    // iOS has no separate type for a new user name.
    assert.deepEqual(hints(account), { autoComplete: create ? 'username-new' : 'username', textContentType: 'username', importantForAutofill: 'yes' })
    assert.deepEqual(hints(password), { autoComplete: create ? 'new-password' : 'current-password', textContentType: create ? 'newPassword' : 'password', importantForAutofill: 'yes' })
  })
  for (const field of ['account', 'password'] as const) {
    test(`${form}: focusing the ${field} takes a complete server address out of reach`, () => {
      const page = inputs(create)
      ;(page[field].onFocus as () => void)()
      const after = page.render()
      assert.equal(after.server, undefined)
      assert.match(after.html, /192\.0\.2\.1:8080.*Change server/)
      // The same place among its siblings, so React keeps the focused input.
      assert.ok(page.slot > 0)
      assert.equal(after.slot, page.slot)
      assert.ok(after.account && after.password)
      reopen(after.buttons[0])
      assertEditing(page.render().server, 'http://192.0.2.1:8080')
    })
    test(`${form}: focusing the ${field} takes an empty or incomplete address out of reach, and a tap brings it back`, () => {
      for (const address of ['', '192.0.2.1:8080', 'http://', 'http://192.0.2.1 :8080']) {
        const page = inputs(create, address)
        assert.equal(page.server.value, address)
        assert.notEqual(page.server.autoFocus, true)
        ;(page[field].onFocus as () => void)()
        const after = page.render()
        assert.equal(after.server, undefined)
        assert.ok(after.account && after.password)
        assert.equal(after.slot, page.slot)
        assert.ok(after.html.includes(`>${address || '服务器地址'}<`))
        assert.equal(after.buttons[0].accessibilityLabel, '服务器地址')
        reopen(after.buttons[0])
        assertEditing(page.render().server, address)
        assert.deepEqual(page.edits, [])
      }
    })
  }
}

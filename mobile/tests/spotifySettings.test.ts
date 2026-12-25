import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import test from 'node:test'
import type * as ReactTypes from 'react'
import ts from 'typescript'
import { accessLabels, methodLabels, type ConnectionService } from '../../frontend/src/api/connectionCalls.ts'
import { dictionaries, translate, type Language } from '../../frontend/src/i18n/translate.ts'

// Use one React instance with its matching server renderer.
const frontendRequire = createRequire(new URL('../../frontend/package.json', import.meta.url))
const React: typeof ReactTypes = frontendRequire('react')
const { renderToStaticMarkup } = frontendRequire('react-dom/server')
const root = new URL('../../', import.meta.url)
const read = (file: string) => readFileSync(new URL(file, root), 'utf8')
// Use the catalog's actual setup metadata, including the single client-ID field.
const catalog = read('thirdparty/accounts/catalog.go').split('{ID: "spotify",')[1].split('OAuth:')[0]
const spotify: ConnectionService = {
  name: 'Spotify', category: 'Music', about: '', id: 'spotify', methods: ['app'], help: 'https://developer.spotify.com/dashboard',
  fields: [...catalog.split('Fields:')[1].split('Help:')[0].matchAll(/ID: "([^"]+)", Label: "([^"]+)"/g)].map(([, id, label]) => ({ id, label })),
  steps: [...catalog.split('Steps:')[1].matchAll(/"([^"\n]+)"/g)].map(([, text]) => text),
}
const redirect = 'http://localhost:47215/callback'
const pkce = 'Spotify uses PKCE; only your client ID is needed.'

function render(client: 'frontend' | 'mobile', service: ConnectionService, language: Language = 'en') {
  const source = read(client === 'frontend' ? 'frontend/src/settings/Connections.tsx' : 'mobile/src/connections/Connections.tsx')
  const parsed = ts.createSourceFile('Connections.tsx', source, ts.ScriptTarget.Latest, true, ts.ScriptKind.TSX)
  // Render the production form and fields with real React hooks. Native visual
  // primitives use HTML hosts so this copy/field check needs no phone runtime.
  const functions = parsed.statements.filter(node => ts.isFunctionDeclaration(node) && ['AddService', 'Fields'].includes(node.name?.text ?? '')).map(node => node.getText(parsed)).join('\n')
  const code = ts.transpileModule(functions + '\nexports.Form = AddService', { compilerOptions: { jsx: ts.JsxEmit.ReactJSX, module: ts.ModuleKind.CommonJS } }).outputText
  const t = (key: string) => translate(language, key)
  const Text = ({ children }: { children: ReactTypes.ReactNode }) => React.createElement('span', null, children)
  const Field = ({ label, secureTextEntry, ...props }: { label: string; secureTextEntry?: boolean; value?: string }) => React.createElement('label', null, label, React.createElement('input', { type: secureTextEntry ? 'password' : 'text', value: props.value, readOnly: true }))
  const Steps = ({ steps, children }: { steps: string[]; children?: ReactTypes.ReactNode }) => React.createElement('div', null, ...steps.map(step => React.createElement('p', { key: step }, t(step))), children)
  const Choice = ({ value }: { value: string }) => React.createElement('select', { value, readOnly: true }, React.createElement('option', { value }, value))
  const Button = ({ label, disabled }: { label: string; disabled?: boolean }) => React.createElement('button', { disabled }, label)
  const result: { Form?: ReactTypes.ComponentType<Record<string, unknown>> } = {}
  const bindings = {
    useState: React.useState, useLocale: () => ({ t }), useChange: () => ({ busy: false, error: '', change: () => {} }),
    accessLabels, accessOptions: Object.keys(accessLabels).map(value => ({ value, label: accessLabels[value as keyof typeof accessLabels] })), methodLabels, Steps, Text, Field, Hint: Text, Choice, Button, s: { meta: {} },
  }
  new Function('require', 'exports', ...Object.keys(bindings), code)(frontendRequire, result, ...Object.values(bindings))
  return renderToStaticMarkup(React.createElement(result.Form!, { service, redirect, reload() {}, onAdded() {}, user: 'synthetic', calls: {} }))
}

for (const client of ['frontend', 'mobile'] as const) {
  test(`${client} Spotify Settings shows the numeric callback and client-ID-only PKCE setup`, () => {
    const html = render(client, spotify)
    assert.ok(html.replace(/<[^>]*>/g, '').includes('Redirect address: http://127.0.0.1:47215/callback'), html)
    assert.ok(!html.includes(redirect), 'Spotify must not also instruct the owner to register localhost')
    assert.ok(html.includes(pkce))
    assert.deepEqual(spotify.fields!.map(field => field.id), ['clientId'])
    assert.equal((html.match(/<input/g) ?? []).length, 1)
    assert.ok(html.includes('Client ID'))
    assert.ok(!html.includes('type="password"'))
    assert.ok(html.includes('value="read"'), 'new connections start read-only')
  })
  test(`${client} other app providers keep their redirect and credential fields`, () => {
    const html = render(client, { name: 'Google', category: 'Mail', about: '', id: 'google', methods: ['app'], help: '', steps: [], fields: [{ id: 'clientId', label: 'Client ID' }, { id: 'clientSecret', label: 'Client secret', secret: true }] })
    assert.ok(html.includes(redirect))
    assert.ok(!html.includes(pkce))
    assert.equal((html.match(/<input/g) ?? []).length, 2)
    assert.ok(html.includes('type="password"'))
  })
}

test('Spotify setup copy is available in all nine languages', () => {
  for (const language of ['en', 'zh-CN', 'zh-TW', 'es', 'ja', 'pt-BR', 'fr', 'de', 'ko'] as const) {
    for (const key of [pkce, 'Saved tracks, top tracks, search and private playlists', ...spotify.steps!]) {
      assert.ok(language === 'en' || dictionaries[language][key], `${language}: ${key}`)
      assert.ok(translate(language, key).trim())
    }
  }
})

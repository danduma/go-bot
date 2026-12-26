import assert from 'node:assert/strict'
import test from 'node:test'
import type { Permission } from '../src/api/connectionCalls.ts'
import type { ConnectFlow } from '../src/connections/connectChat.ts'
import { connectView, explanation, permissionHints, toggled } from '../src/connections/permissions.ts'
import { permissionText, permissionTexts } from '../src/connections/permissionText.ts'

const part = (id: string, name: string, more: Partial<Permission> = {}): Permission => ({ id, name, chosen: false, allowed: false, changes: false, ...more })
const flow = (more: Partial<ConnectFlow>): ConnectFlow => ({ service: 'google', status: 'setup', ...more })
const gmail = { service: 'google', permissions: ['mail'] }

test('a card ticks only what the task needs and sends only what is ticked', () => {
  const view = connectView(gmail, undefined, {})!
  assert.equal(view.title, 'Gmail')
  assert.deepEqual(view.rows.map(row => [row.id, row.ticked]), [['mail', true], ['calendar', false], ['files', false]])
  assert.deepEqual(view.send, ['mail'])
  assert.deepEqual(connectView(gmail, undefined, { files: true })!.send, ['mail', 'files'])
  assert.equal(connectView(gmail, undefined, { mail: false })!.ready, false)
  assert.equal(connectView({ service: 'google', permissions: ['mail', 'files'] }, undefined, {})!.title, 'Google')
})

test('cards from before single permissions, and unknown names, still work', () => {
  assert.deepEqual(connectView({ service: 'google' }, flow({}), {})!.send, ['mail'])
  assert.deepEqual(connectView({ service: 'google', permissions: ['later'] }, flow({}), {})!.send, ['mail'])
  assert.equal(connectView({ service: 'notion' }, undefined, {}), undefined)
})

test('what is already allowed stays, and more can be added to it', () => {
  const permissions = [part('mail', 'Gmail', { chosen: true, allowed: true }), part('calendar', 'Calendar'), part('files', 'Drive', { chosen: true })]
  const view = connectView({ service: 'google', permissions: ['files'] }, flow({ status: 'signin', permissions }), { mail: false })!
  assert.deepEqual(view.rows.map(row => [row.id, row.ticked, row.fixed]), [['mail', true, true], ['calendar', false, false], ['files', true, false]])
  assert.deepEqual(view.send, ['files'])
})

test('a finished card names what the service refused', () => {
  const permissions = [part('mail', 'Gmail', { chosen: true, allowed: true }), part('calendar', 'Calendar', { chosen: true }), part('files', 'Drive')]
  const view = connectView(gmail, flow({ status: 'completed', permissions }), {})!
  assert.deepEqual(view.connected, ['Gmail'])
  assert.deepEqual(view.refused, ['Calendar'])
})

test('a card for changes asks for nothing else', () => {
  const permissions = [part('mail', 'Gmail', { chosen: true, allowed: true }), part('calendar', 'Calendar', { chosen: true, allowed: true }), part('files', 'Drive')]
  const view = connectView(gmail, flow({ status: 'signin', changes: true, permissions }), {})!
  assert.deepEqual(view.rows.map(row => row.id), ['mail'])
  assert.deepEqual(view.send, ['mail'])
  assert.deepEqual(connectView(gmail, flow({ status: 'completed', changes: true, permissions }), {})!.refused, ['Gmail'])
})

test('Settings adds and removes parts, but never leaves none', () => {
  const permissions = [part('mail', 'Gmail', { chosen: true }), part('calendar', 'Calendar'), part('files', 'Drive')]
  assert.deepEqual(toggled(permissions, 'files'), ['mail', 'files'])
  assert.equal(toggled(permissions, 'mail'), undefined)
})

test('every text is translated and keeps its names', () => {
  for (const [heading, text] of explanation) assert.ok(permissionTexts.includes(heading) && permissionTexts.includes(text))
  for (const hint of Object.values(permissionHints)) assert.ok(permissionTexts.includes(hint))
  const names = (text: string) => (text.match(/\{\w+\}/g) ?? []).sort()
  for (const language of ['zh-CN', 'zh-TW', 'es', 'ja', 'pt-BR', 'fr', 'de', 'ko']) for (const key of permissionTexts) {
    const text = permissionText(language, key)
    assert.ok(text.trim() && text !== key, `${language}: ${key}`)
    assert.deepEqual(names(text), names(key), `${language}: ${key}`)
  }
})

import assert from 'node:assert/strict'
import test from 'node:test'
import fs from 'node:fs'
import path from 'node:path'
import { createServer, type ServerResponse } from 'node:http'
import { AgentsManager } from '../../frontend/src/agents/AgentsManager.ts'
import { WaitingList, type WaitingPage } from '../../frontend/src/agents/waiting.ts'
import { agentCalls, type AgentAccount, type AgentSignIn } from '../../frontend/src/api/agentCalls.ts'
import { translateMobile } from '../../frontend/src/i18n/translate.ts'
import locale from '../../frontend/src/i18n/languages.cjs'
import { BackgroundWork } from '../src/backgroundWork.ts'
import { noticeTarget, signInNotice, whenWaiting } from '../src/agents/notices.ts'
import { RequestFinder } from '../src/cards/requestFinder.ts'
import { resumeSignIn, SignInNote } from '../src/agents/resume.ts'

const settle = async () => { for (let i = 0; i < 20; i++) await Promise.resolve() }
const attempt = (more: Partial<AgentSignIn> = {}): AgentSignIn => ({ id: 'try-1', cli: 'claude', accountId: 'one', state: 'waiting', url: 'https://claude.example/login', needsCode: true, askedAt: '2026-12-26T10:00:00Z', ...more })
const account = (signIn?: AgentSignIn): AgentAccount => ({ account: { id: 'one', cli: 'claude', name: 'Claude', enabled: true, source: 'signed-in' }, signedIn: !signIn, quota: { known: false, blocked: false }, models: [], signIn })

/** The phone's saved text, which outlives the app. */
function memory(text = '') {
  const disk = { text }
  return { disk, note: () => new SignInNote({ read: () => disk.text, write: value => { disk.text = value } }) }
}
/** A Host over real HTTP, as the phone reaches it. */
async function host(accounts: () => AgentAccount[]) {
  const requests: string[] = []
  let revision = 0
  const json = (res: ServerResponse, value: unknown) => { res.setHeader('Content-Type', 'application/json'); res.end(JSON.stringify(value)) }
  const server = createServer((req, res) => {
    requests.push(req.method + ' ' + req.url)
    if (req.url === '/v1/agents') json(res, { bootId: 'boot', revision: ++revision, clis: [], accounts: accounts() })
    else if (req.url === '/v1/agents/tasks') json(res, { bootId: 'boot', revision: ++revision, tasks: [] })
    else if (req.url === '/v1/agents/sign-ins/try-1/code') json(res, attempt({ state: 'checking' }))
    else { res.statusCode = 404; json(res, { error: 'not_found' }) }
  })
  await new Promise<void>(resolve => server.listen(0, '127.0.0.1', resolve))
  const { port } = server.address() as { port: number }
  const send = async <T>(url: string, options?: RequestInit) => await (await fetch(`http://127.0.0.1:${port}${url}`, options)).json() as T
  return { requests, manager: () => new AgentsManager(agentCalls(send), () => true), close: () => { server.closeAllConnections(); server.close() } }
}

test('after the system closed the app, it opens the sign-in that went to the browser', async () => {
  const phone = memory(), server = await host(() => [account(attempt())])
  try {
    phone.note().keep('try-1') // The browser opens, and the system ends the app.
    const manager = server.manager(), opened: string[] = [], note = phone.note()
    const stop = resumeSignIn(manager, note, id => opened.push(id))
    assert.deepEqual(opened, [], 'nothing is known before the Host has answered')
    const leave = manager.start(); await manager.refresh()
    assert.deepEqual(opened, ['try-1'])
    assert.equal(manager.signIn('try-1')?.needsCode, true)
    assert.equal(phone.disk.text, 'try-1', 'a second end of the app returns to it too')
    await manager.giveCode('try-1', 'a code')
    assert.ok(server.requests.includes('POST /v1/agents/sign-ins/try-1/code'))
    await manager.refresh()
    assert.equal(opened.length, 1, 'later answers do not open it again')
    leave(); stop()
  } finally { server.close() }
})

test('a sign-in that has ended meanwhile, or belongs to another owner, is not opened', async () => {
  for (const signIn of [attempt({ state: 'expired' }), attempt({ id: 'other' }), undefined]) {
    const phone = memory('try-1'), server = await host(() => [account(signIn)])
    try {
      const manager = server.manager(), opened: string[] = []
      resumeSignIn(manager, phone.note(), id => opened.push(id))
      const leave = manager.start(); await manager.refresh(); leave()
      assert.deepEqual(opened, [])
      assert.equal(phone.disk.text, '')
    } finally { server.close() }
  }
})

test('leaving one sign-in on the page does not forget another that is in the browser', () => {
  const phone = memory(), note = phone.note()
  note.keep('try-2'); note.forget('try-1')
  assert.equal(phone.disk.text, 'try-2')
  note.forget('try-2')
  assert.equal(phone.disk.text, '')
  const broken = new SignInNote({ read: () => { throw Error('gone') }, write: () => { throw Error('full') } })
  broken.keep('try-1'); assert.equal(broken.read(), 'try-1')
})

test('a notification says which chat or sign-in to open', () => {
  assert.deepEqual(noticeTarget('chat:abc'), { chat: 'abc' })
  const signIn = { kind: 'agent' as const, id: 'one:two', name: 'Claude' }
  assert.deepEqual(noticeTarget(signInNotice(signIn)), { signIn: { kind: 'agent', id: 'one:two' } })
  for (const key of [null, undefined, '', 'chat:', 'sign-in:agent', 'other:abc']) assert.equal(noticeTarget(key), undefined)
})

const approval = (id: string, chat: string) => ({ id, hash: 'h', chat, kind: 'agent.command', state: 'waiting', title: 'Publish the page' })
test('the opened chat shows its waiting request once the Host has said which', async () => {
  let page: WaitingPage = { approvals: [approval('old', 'garden')] }, broken = false
  const list = new WaitingList(async () => { if (broken) throw Error('offline'); return page })
  await list.refresh()
  page = { approvals: [approval('elsewhere', 'main'), approval('new', 'garden')] }; broken = true
  const opened: string[] = [], stop = whenWaiting(list, 'garden', id => opened.push(id))
  await settle()
  assert.deepEqual(opened, [], 'an old list may name a request that is already answered')
  broken = false; await list.refresh()
  assert.deepEqual(opened, ['new'])
  await list.refresh()
  assert.equal(opened.length, 1)
  stop()
  // A chat where nothing waits is left alone, also when something comes later.
  whenWaiting(list, 'empty', id => opened.push(id)); await settle()
  page = { approvals: [approval('later', 'empty')] }; await list.refresh()
  assert.equal(opened.length, 1)
})

test('a request comes into view when its card does, and stays while earlier cards load', () => {
  const log: (number | 'found')[] = []
  let now = 0
  const finder = new RequestFinder(y => log.push(y), () => log.push('found'), () => now)
  finder.placed('other', 40); finder.want('card')
  assert.deepEqual(log, [])
  finder.placed('card', 300); finder.placed('other', 60); finder.placed('card', 700)
  assert.deepEqual(log, ['found', 300, 700])
  finder.release(); finder.placed('card', 900)
  assert.equal(log.length, 3, 'a drag wins')
  finder.want('other'); assert.deepEqual(log.splice(3), ['found', 60], 'a card that is there already')
  now = 5000; finder.placed('other', 80)
  finder.want('card'); finder.want(undefined); finder.gone('card'); finder.want('card')
  assert.deepEqual(log.splice(3), ['found', 900], 'and not one that has gone')
})

test('while a reply is made in the background, new requests and sign-ins are announced once', async () => {
  let page: WaitingPage = { approvals: [approval('seen', 'main')] }
  const list = new WaitingList(async () => page), log: string[] = [], listeners = new Set<() => void>()
  await list.refresh()
  const work = new BackgroundWork({
    notifier: { working: () => true, show: (key, _title, text) => { log.push(key + '|' + text) }, clear: () => {}, takeOpened: () => null },
    chats: { running: () => ['main'], summary: () => ({ generating: true, pending: null }), subscribe: (_, listener) => { listeners.add(listener); return () => { listeners.delete(listener) } } },
    connection: { start: () => {}, stop: () => {} }, waiting: list,
    name: () => 'Luna', chatReply: () => '', text: { working: 'Working', ready: 'Ready', waiting: 'Waiting', signIn: 'Sign-in needed' },
  })
  page = { approvals: [approval('seen', 'main'), approval('before', 'main')] }; await list.refresh()
  assert.deepEqual(log, [], 'the open app shows its own bell')
  work.leave()
  page = { approvals: [...page.approvals, approval('new', 'garden')], signIns: [{ kind: 'agent', id: 'one', name: 'Claude' }] }
  await list.refresh(); await list.refresh()
  assert.deepEqual(log, ['chat:garden|Waiting', 'sign-in:agent:one|Sign-in needed: Claude'])
  page = { approvals: [approval('second', 'garden')] }; await list.refresh()
  assert.equal(log.length, 3, 'another request in the same chat is news')
  work.enter(); page = { approvals: [approval('third', 'garden')] }; await list.refresh()
  assert.equal(log.length, 3)
  work.dispose()
})

test('every text of the phone’s agent screens is there in all nine languages', () => {
  const folder = path.resolve(import.meta.dirname, '../src/agents'), keys = new Set<string>()
  for (const file of fs.readdirSync(folder)) {
    const source = fs.readFileSync(path.join(folder, file), 'utf8')
    for (const [call] of source.matchAll(/\bt\((?:[^()'"]|'[^']*')*/g)) for (const [, key] of call.matchAll(/'([A-Z][^']*)'/g)) keys.add(key)
    for (const [, key] of source.matchAll(/\blabel="([^"]+)"/g)) keys.add(key)
  }
  assert.ok(keys.size > 40, 'the screens were read')
  assert.equal(locale.languages.length, 9)
  // Names and words that are the same in some languages.
  const same = new Set(['Agents', 'API key', 'Version', 'Name', 'Details', 'Log', 'Stop'])
  for (const { id } of locale.languages) for (const key of keys) {
    const text = translateMobile(id, key)
    assert.ok(text.trim())
    if (id !== 'en' && !same.has(key)) assert.notEqual(text, key, `${id}: ${key}`)
  }
})

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import { setTimeout as sleep } from 'node:timers/promises'
import { appColors, contrast, type AppColors } from '../src/apps/environment.ts'
import { AppShell } from '../src/apps/shell.ts'
import { shellText } from '../src/apps/shellText.ts'
import { handleAppMessage, type AppRequest } from '../src/apps/bridge.ts'
import locale from '../src/i18n/languages.cjs'

const never: AppRequest = async path => { throw Error('unexpected ' + path) }
const call = (shell: AppShell, method: string, args: object = {}, readOnly = false) =>
  handleAppMessage({ channel: 'kami-app', id: '1', method, args }, 'owned', never, readOnly, undefined, shell)

test('questions of an app wait their turn, and a closed one says no', async () => {
  const shell = new AppShell()
  const first = call(shell, 'ui.confirm', { title: 'Delete\nit?', danger: true }), second = call(shell, 'ui.prompt', { title: 'Name', value: 'Ana' }), third = call(shell, 'ui.sheet', { items: [{ id: 'a', label: 'A' }, null, { id: 'b' }] })
  assert.equal(shell.state.dialog?.title, 'Delete it?')
  const old = shell.state.dialog!.id
  shell.answer(old)
  shell.answer(old, true) // A second tap on a question that is gone must not answer the next one.
  assert.equal(shell.state.dialog?.kind, 'prompt')
  shell.answer(shell.state.dialog!.id, '')
  assert.deepEqual(shell.state.dialog?.items, [{ id: 'a', label: 'A', danger: false }])
  shell.answer(shell.state.dialog!.id, 'a')
  assert.deepEqual((await Promise.all([first, second, third])).map(reply => reply?.value), [false, '', 'a'])
  assert.equal(shell.state.dialog, undefined)
})

test('only https addresses are offered, and a preview draws nothing', async () => {
  const shell = new AppShell()
  for (const url of ['http://a.example', 'javascript:alert(1)', 'file:///etc/passwd', 'intent://x', '', 'https://']) assert.equal((await call(shell, 'ui.open', { url }))?.code, 'app_link_refused', url)
  for (const method of ['ui.title', 'ui.confirm', 'error']) assert.equal((await call(shell, method, { title: 'x', message: 'x' }, true))?.code, 'read_only')
  assert.equal(shell.state.dialog, undefined); assert.equal(shell.state.problem, undefined)
  const open = call(shell, 'ui.open', { url: 'https://пример.example/a?b=1' })
  assert.equal(shell.state.dialog?.text, 'https://xn--e1afmkfd.example/a?b=1')
  shell.answer(shell.state.dialog!.id, true)
  assert.equal((await open)?.value, true)
})

test('back asks the app, and leaves when it has nowhere to go or does not answer', async () => {
  const shell = new AppShell(), sent: any[] = []
  shell.send = message => sent.push(message)
  assert.equal(await shell.back(), false)
  await call(shell, 'ui.back', { on: true })
  const handled = shell.back(); await call(shell, 'ui.backed', { id: sent[0].id, handled: true })
  assert.equal(await handled, true)
  const declined = shell.back(); await call(shell, 'ui.backed', { id: sent[1].id, handled: false })
  assert.equal(await declined, false)
  assert.equal(await shell.back(), false, 'a silent app cannot hold the owner')
  const question = call(shell, 'ui.confirm', { title: 'Sure?' })
  assert.equal(await shell.back(), true); assert.equal((await question)?.value, false)
})

test('back waits for the answer to a question of the app, however long the owner takes', async () => {
  for (const leave of [false, true]) {
    const shell = new AppShell()
    let presses = 0
    shell.send = (message: any) => {
      presses++
      // What the page does for onBack(async () => !(await kami.ui.confirm(…))).
      void call(shell, 'ui.confirm', { title: 'Discard the draft?' }).then(reply => call(shell, 'ui.backed', { id: message.id, handled: !reply?.value }))
    }
    await call(shell, 'ui.back', { on: true })
    let settled = false
    const back = shell.back().finally(() => { settled = true })
    await sleep(700)
    assert.equal(settled, false, 'the app is not left while its question is open')
    assert.equal(shell.state.dialog?.title, 'Discard the draft?')
    shell.answer(shell.state.dialog!.id, leave)
    assert.equal(await back, !leave)
    assert.equal(presses, 1)
  }
})

test('pressing back again closes the question, and does not ask or leave twice', async () => {
  const shell = new AppShell(), sent: any[] = []
  shell.send = message => sent.push(message)
  await call(shell, 'ui.back', { on: true })
  const first = shell.back()
  assert.equal(await shell.back(), true, 'the app still decides about the first press')
  assert.equal(sent.length, 1)
  const question = call(shell, 'ui.confirm', { title: 'Discard?' })
  assert.equal(await shell.back(), true); assert.equal((await question)?.value, false)
  await call(shell, 'ui.backed', { id: sent[0].id, handled: true })
  assert.equal(await first, true)
})

test('an app that goes silent after its question is left, and one that is gone takes nothing with it', async () => {
  const shell = new AppShell()
  shell.send = () => { void call(shell, 'ui.confirm', { title: 'One' }); void call(shell, 'ui.confirm', { title: 'Two' }) }
  await call(shell, 'ui.back', { on: true })
  const silent = shell.back()
  shell.answer(shell.state.dialog!.id, true); shell.answer(shell.state.dialog!.id, true)
  assert.equal(await silent, false)
  // The owner opened another app while the question waited: the old press must not close that one.
  const replaced = shell.back()
  shell.reset()
  assert.equal(await replaced, true)
})

test('errors reach the Host at most 20 times a page, and a new page starts clean', async () => {
  const shell = new AppShell(), reported: string[] = []
  shell.report = problem => reported.push(problem.message)
  for (let n = 0; n < 30; n++) await call(shell, 'error', { message: 'broken ' + n, detail: { not: 'text' } })
  assert.equal(reported.length, 20); assert.deepEqual(shell.state.problem, { message: 'broken 0', detail: '' })
  await call(shell, 'ui.title', { title: 'x'.repeat(500) }); assert.equal(shell.state.title.length, 80)
  shell.reset()
  assert.deepEqual([shell.state.title, shell.state.problem, shell.state.ready], ['', undefined, false])
  await call(shell, 'error', { message: 'again' }); assert.equal(reported.at(-1), 'again')
})

test('a request that waits for approval is announced by Kami', async () => {
  const shell = new AppShell()
  await handleAppMessage({ channel: 'kami-app', id: '1', method: 'fetch', args: { url: 'https://a.example' } }, 'owned', (async () => ({ pending: true })) as AppRequest, false, undefined, shell)
  assert.equal(shell.state.waiting, true)
})

test('any accent stays readable in both themes', () => {
  const base = { canvas: '#fff', ink: '#111' } as AppColors
  for (const accent of ['#ffd400', '#000000', '#ffffff', '#0a7f5c', '#7f7f7f']) for (const dark of [false, true]) {
    const colors = appColors(base, dark, accent)
    assert.ok(contrast(colors.accent, dark ? '#141416' : '#ffffff') >= 4.5, accent)
    assert.ok(contrast(colors.button, colors.buttonText) >= 4.5, accent)
    assert.equal(colors.button, accent)
  }
  assert.equal(appColors(base, true, 'red;}'), base)
})

test('the shell speaks all nine languages', () => {
  const source = readFileSync(new URL('../src/apps/shellText.ts', import.meta.url), 'utf8')
  const keys = [.../^type Key = (.*)$/m.exec(source)![1].matchAll(/'(\w+)'/g)].map(match => match[1]) as Parameters<typeof shellText>[1][]
  assert.equal(locale.languages.length, 9)
  for (const { id } of locale.languages) for (const key of keys) {
    const text = shellText(id, key, '$& app')
    assert.ok(text); assert.equal(text.includes('$& app'), key === 'asks')
    if (id !== 'en' && key === 'problem') assert.notEqual(text, shellText('en', key))
  }
})

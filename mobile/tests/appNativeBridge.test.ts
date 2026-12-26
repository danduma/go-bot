import assert from 'node:assert/strict'
import { test } from 'node:test'
import { readFile } from 'node:fs/promises'
import { runInNewContext } from 'node:vm'
import { webcrypto } from 'node:crypto'
import { nativeStartScript } from '../src/apps/nativeBridge.ts'
import { appBuildText } from '../src/apps/strings.ts'
import { changeText } from '../../frontend/src/apps/changeText.ts'

test('the existing SDK talks to the native channel before author modules start', async () => {
  const go = await readFile(new URL('../../internal/apps/runtime.go', import.meta.url), 'utf8')
  const runtime = /const bridgeJS = `([\s\S]*?)`/.exec(go)![1]
  const sent: string[] = []
  const window = {
    kamiNative: { onmessage: undefined as undefined | ((event: { data: string }) => void), postMessage: (data: string) => { sent.push(data); return true } },
    addEventListener: () => {},
    parent: {},
  } as any
  runInNewContext(nativeStartScript('<html><head><script>' + runtime + '</script><script>throw Error("author code")</script></head></html>'), { window, crypto: webcrypto, setTimeout, clearTimeout })
  assert.equal(typeof window.kami.records.collection, 'function')
  const reading = window.kami.records.collection('items').list()
  const message = JSON.parse(sent[0])
  assert.equal(message.method, 'records.list')
  assert.equal(message.args.collection, 'items')
  window.kamiNative.onmessage!({ data: JSON.stringify({ channel: 'kami-app-result', id: message.id, value: [{ id: 'one', value: { count: 3 } }] }) })
  assert.deepEqual(JSON.parse(JSON.stringify(await reading)), [{ id: 'one', value: { count: 3 } }])
})

test('build status text is present in all nine languages', () => {
  for (const language of ['en', 'zh-CN', 'zh-TW', 'es', 'ja', 'pt-BR', 'fr', 'de', 'ko'] as const) {
    for (const key of ['downloading', 'closed', 'changePlaceholder', 'sendChange', 'changeSent', 'changeFailed'] as const) assert.ok(appBuildText(language, key).length)
    for (const key of ['ready', 'change', 'chat', 'fixRequest'] as const) {
      assert.ok(changeText(language, key).length)
      // changeText falls back to English, which would hide a missing language.
      if (language !== 'en') assert.notEqual(changeText(language, key), changeText('en', key))
    }
  }
})

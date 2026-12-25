import assert from 'node:assert/strict'
import { test } from 'node:test'
import { handleAppMessage, type AppRequest } from '../src/apps/bridge.ts'
import { modelUse, modelUseCopy, modelUseLines, type ModelUseReport } from '../src/apps/askUsage.ts'

const none = { calls: 0, inputTokens: 0, outputTokens: 0, totalTokens: 0 }
const used: ModelUseReport = { last30Days: { calls: 3, inputTokens: 1000, outputTokens: 234, totalTokens: 1234 }, total: { calls: 12, inputTokens: 50000, outputTokens: 6789, totalTokens: 56789 } }

test('the owner sees the use of the selected app', async () => {
  const paths: string[] = []
  const request: AppRequest = async <T>(path: string) => { paths.push(path); return used as T }
  assert.deepEqual(modelUseLines(await modelUse(request, 'one'), 'en'), ['Last 30 days: 1,234 tokens, model calls: 3', 'In total: 56,789 tokens, model calls: 12'])
  assert.deepEqual(paths, ['/v1/apps/one/ask-usage'])
  await assert.rejects(modelUse(async () => { throw Error('offline') }, 'one'))
})

test('every language says it in full', () => {
  const languages = ['en', 'zh-CN', 'zh-TW', 'es', 'ja', 'pt-BR', 'fr', 'de', 'ko']
  assert.equal(new Set(languages.map(language => modelUseCopy(language).none)).size, languages.length)
  for (const language of languages) {
    const lines = modelUseLines(used, language)
    assert.equal(lines.length, 2)
    assert.match(lines[0], /3/); assert.match(lines[1], /12/)
    assert.doesNotMatch(lines.join(), /[{}]/)
    assert.deepEqual(modelUseLines({ last30Days: none, total: none }, language), [modelUseCopy(language).none])
  }
})

test('a page can ask but cannot read the use', async () => {
  const paths: string[] = []
  const request: AppRequest = async <T>(path: string) => { paths.push(path); return { value: 1 } as T }
  for (const method of ['ask-usage', 'askUsage', 'usage']) {
    const reply = await handleAppMessage({ channel: 'kami-app', id: '1', method, args: {} }, 'one', request)
    assert.ok(reply?.error)
  }
  await handleAppMessage({ channel: 'kami-app', id: '2', method: 'ask', args: { prompt: 'x', schema: {}, market: false } }, 'one', request)
  assert.deepEqual(paths, ['/v1/apps/one/ask'])
})

import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import locale from '../src/i18n/languages.cjs'
import welcomes from '../../internal/clientlocale/welcome.json' with { type: 'json' }
import reminders from '../../internal/clientlocale/reminder.json' with { type: 'json' }
import source from '../src/i18n/en.json' with { type: 'json' }
import { dictionaries, translate, translateMobile, type Language } from '../src/i18n/translate.ts'
import { mobileKey } from '../src/i18n/mobile.ts'
import { loadDictionary } from '../src/i18n/load.ts'
import { intervalLabel, weekdayLabels } from '../src/i18n/format.ts'
import { localize, selectTutorial } from '../src/extensions/catalog.ts'

test('language matching respects saved choices and ordered system preferences', () => {
  assert.equal(locale.resolveLanguage(['ja-JP'], 'fr'), 'fr')
  assert.equal(locale.resolveLanguage(['xx', 'es-MX', 'de']), 'es')
  assert.equal(locale.resolveLanguage(['xx', 'fr-CA'], 'invalid'), 'fr')
  assert.equal(locale.resolveLanguage(['pt-PT']), 'pt-BR')
  assert.equal(locale.resolveLanguage(['zh-Hant-HK']), 'zh-TW')
  assert.equal(locale.resolveLanguage(['zh_HK']), 'zh-TW')
  assert.equal(locale.resolveLanguage(['zh-MO']), 'zh-TW')
  assert.equal(locale.resolveLanguage(['zh-Hans-TW']), 'zh-CN')
  assert.equal(locale.resolveLanguage(['zh-SG']), 'zh-CN')
  assert.equal(locale.resolveLanguage(['en-GB', 'ja']), 'en')
  assert.equal(locale.resolveLanguage(['ar', 'xx']), 'en')
  assert.equal(locale.resolveLanguage([]), 'en')
  assert.equal(locale.isLanguage('__proto__'), false)
  assert.deepEqual(locale.languages.map(item => item.id), ['en', 'zh-CN', 'zh-TW', 'es', 'ja', 'pt-BR', 'fr', 'de', 'ko'])
})

test('the web shows the greeting that a Host stores, with the name of the user', () => {
  for (const { id } of locale.languages) assert.equal(translate(id, "Hi, I'm {name}, and it's lovely to meet you!", { name: 'Kami' }), welcomes[id])
})

test('the web reminds in the words of the notice', () => {
  for (const { id } of locale.languages) assert.equal(translate(id, reminders.en), reminders[id])
})

test('every new dictionary covers client and native menu messages and preserves placeholders', () => {
  const tokens = (text: string) => (text.match(/\$?\{[^{}]+\}/g) ?? []).sort()
  for (const { id } of locale.languages) {
    if (id === 'en') continue
    const dictionary = dictionaries[id]
    for (const key of Object.keys(source)) {
      assert.ok(Object.hasOwn(dictionary, key) && dictionary[key].trim(), `${id}: ${key}`)
      assert.deepEqual(tokens(dictionary[key]), tokens(key), `${id}: ${key}`)
      assert.doesNotMatch(dictionary[key], /ZXQ\d|⟦\d|⟧/, `${id}: ${key}`)
      for (const protocol of ['OpenAI Responses', 'Anthropic Messages']) {
        if (key.includes(protocol)) assert.ok(dictionary[key].includes(protocol), `${id}: changed protocol name ${protocol}`)
      }
    }
  }
})

test('Web, Desktop and mobile resolve shared labels, interpolate values and fall back to English', () => {
  for (const { id } of locale.languages) {
    assert.equal(translateMobile(id, '语言'), translate(id, 'Language'))
    assert.equal(translateMobile(id, '模型'), translate(id, 'Models'))
    assert.equal(translate(id, 'New untranslated message'), 'New untranslated message')
    assert.equal(translateMobile(id, 'New untranslated message'), 'New untranslated message')
    assert.equal(translate(id, 'Keep {name}', { name: 'client' }), 'Keep client')
    assert.ok(translate(id, '{count} tool calls', { count: 3 }).includes('3'))
    assert.ok(!translate(id, '{count} tool calls', { count: 3 }).includes('{count}'))
    assert.equal(translate(id, 'toString'), 'toString')
  }
  assert.equal(translate('zh-TW', 'Models'), '模型')
  assert.equal(translate('zh-TW', 'Save'), '儲存')
  assert.equal(translate('ja', 'Working'), '作業中')
  assert.equal(translate('ko', 'Every'), '매')
  assert.equal(translate('en', 'Keep {name}'), 'Keep {name}')
})

test('weekday and interval formatting uses the selected language', () => {
  assert.equal(weekdayLabels('ja')[0], '月')
  assert.match(weekdayLabels('de')[0], /Mo/)
  const interval = (id: Language, count: number, unit: 'hour') => intervalLabel(message => translate(id, message), id, count, unit)
  assert.equal(interval('en', 1, 'hour'), 'Every 1 hour')
  assert.equal(interval('en', 2, 'hour'), 'Every 2 hours')
  assert.match(interval('es', 2, 'hour'), /Cada 2 horas/)
  assert.match(interval('ko', 2, 'hour'), /매 2시간/)
})

test('plugin metadata and tutorials use exact translations or English fallback', () => {
  const text = { en: 'Browser', 'zh-CN': '浏览器', ja: 'ブラウザー' }
  assert.equal(localize(text, 'ja'), 'ブラウザー')
  assert.equal(localize(text, 'fr'), 'Browser')
  assert.equal(localize({ ...text, ja: '' }, 'ja'), 'Browser')
  const en = { language: 'en', title: 'Guide', video: 'en.mp4' }
  const ja = { language: 'ja', title: 'ガイド', video: 'ja.mp4' }
  assert.equal(selectTutorial([en, ja], 'ja'), ja)
  assert.equal(selectTutorial([en, ja], 'fr'), en)
})

test('the web loads the same dictionary for each language as the other clients', async () => {
  assert.equal(await loadDictionary('en'), undefined)
  for (const { id } of locale.languages) if (id !== 'en') assert.deepEqual(await loadDictionary(id), dictionaries[id], id)
})

test('every text the interface asks for is in the catalogue', () => {
  const missing = new Set<string>()
  for (const root of ['../src/', '../../mobile/src/']) {
    const folder = new URL(root, import.meta.url)
    for (const name of fs.readdirSync(folder, { recursive: true }) as string[]) {
      if (!name.endsWith('.tsx')) continue
      for (const [, , key] of fs.readFileSync(new URL(name, folder), 'utf8').matchAll(/\bt\((['"])((?:(?!\1)[^\\\n]|\\.)*)\1/g)) {
        // Mobile still asks for some texts by their Chinese source label.
        if (/[a-z]/i.test(key) && !/[\u3400-\u9fff]/.test(key) && !Object.hasOwn(source, key)) missing.add(key)
      }
    }
  }
  assert.deepEqual([...missing], [])
})

test('every text the phone asks for by its Chinese label has an English key', () => {
  const mobile = new URL('../../mobile/', import.meta.url)
  const files = ['App.tsx', ...(fs.readdirSync(new URL('src/', mobile), { recursive: true }) as string[]).map(name => 'src/' + name)]
  const missing = new Set<string>()
  for (const name of files) {
    if (!/\.tsx?$/.test(name)) continue
    for (const [, , key] of fs.readFileSync(new URL(name, mobile), 'utf8').matchAll(/\bt\((['"])((?:(?!\1)[^\\\n]|\\.)*)\1/g)) {
      if (/[\u3400-\u9fff]/.test(key) && !Object.hasOwn(source, mobileKey('en', key))) missing.add(key)
    }
  }
  assert.deepEqual([...missing], [])
})

test('the Android notification for a running reply is in the chosen language', () => {
  const app = fs.readFileSync(new URL('../../mobile/App.tsx', import.meta.url), 'utf8')
  const key = app.match(/text: \{ working: t\('([^']+)'\)/)?.[1]
  assert.ok(key)
  assert.deepEqual(Object.fromEntries(locale.languages.map(({ id }) => [id, translateMobile(id, key)])), {
    en: 'Generating…', 'zh-CN': '正在生成…', 'zh-TW': '正在生成…', es: 'Generando…', ja: '生成中…',
    'pt-BR': 'Gerando…', fr: 'Génération…', de: 'Generieren…', ko: '생성 중…',
  })
})

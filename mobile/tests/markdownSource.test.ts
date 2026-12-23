import test from 'node:test'
import assert from 'node:assert/strict'
import { createRequire } from 'node:module'
import { keepSource, placeKeys } from '../src/markdownSource.ts'

type Token = { type: string; content: string; meta?: { markdownSource?: string } | null; children?: Token[] | null }
// react-native-markdown-display imports this parser and reads its tokens.
const load = createRequire(import.meta.url)
const MarkdownIt = load('markdown-it') as new (options: object) => { parse(text: string, env: object): Token[] } & Parameters<typeof keepSource>[0]
const parse = (text: string) => keepSource(new MarkdownIt({ typographer: true })).parse(text, {})

test('tables and code keep their source for the copy buttons', () => {
  const table = '| a | b |\n|---|---|\n| 1 | **2** |', code = '```js\nconst a = 1\n```'
  const tokens = parse('Before\n\n' + table + '\n\n' + code + '\n\n    indented\n')
  const source = (type: string) => tokens.find(token => token.type === type)?.meta?.markdownSource
  assert.equal(source('table_open'), table)
  assert.equal(source('fence'), code)
  assert.equal(source('code_block'), '    indented')
})
test('the parser gives the token names the renderer has rules for', () => {
  const types = (text: string) => parse(text).flatMap(token => [token.type, ...(token.children ?? []).map(child => child.type)])
  assert.deepEqual(types('# T'), ['heading_open', 'inline', 'text', 'heading_close'])
  assert.deepEqual(types('*a* **b** ~~c~~ `d` [e](https://f.g)').filter(type => type !== 'text'), ['paragraph_open', 'inline',
    'em_open', 'em_close', 'strong_open', 'strong_close', 's_open', 's_close', 'code_inline', 'link_open', 'link_close', 'paragraph_close'])
  assert.deepEqual(types('- a').filter(type => type !== 'text'), ['bullet_list_open', 'list_item_open', 'paragraph_open', 'inline', 'paragraph_close', 'list_item_close', 'bullet_list_close'])
  assert.deepEqual(types('&amp; \\*'), ['paragraph_open', 'inline', 'text', 'paragraph_close'])
})

test('text that arrives later leaves the keys of earlier nodes alone', () => {
  const node = (type: string, ...children: { key: string; type: string; children: never[] }[]) => ({ key: String(Math.random()), type, children })
  const keys = (nodes: { key: string; children: { key: string }[] }[]) => nodes.map(item => [item.key, item.children.map(child => child.key)])
  const short = keys(placeKeys([node('paragraph', node('text')), node('list', node('item'))]))
  const long = keys(placeKeys([node('paragraph', node('text')), node('list', node('item'), node('item')), node('paragraph')]))
  assert.equal(long[0][0], short[0][0])
  assert.deepEqual(long[0], short[0])
  assert.equal(long[1][0], short[1][0])
  assert.equal(long[1][1][0], short[1][1][0])
  assert.equal(new Set(long.flat(2)).size, 6)
})

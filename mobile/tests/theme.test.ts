import assert from 'node:assert/strict'
import test from 'node:test'
import { createRequire } from 'node:module'
import { fileURLToPath } from 'node:url'
import { darkColor } from '../src/darkColor.ts'

const require = createRequire(import.meta.url)
const luminance = (color: string) => {
  const channels = color.match(/\d+/g)!.slice(0, 3).map(Number)
  const [r, g, b] = channels.map(value => { const x = value / 255; return x <= .04045 ? x / 12.92 : ((x + .055) / 1.055) ** 2.4 })
  return .2126 * r + .7152 * g + .0722 * b
}
const contrast = (a: string, b: string) => { const [x, y] = [luminance(darkColor(a)), luminance(darkColor(b))].sort((p, q) => q - p); return (x + .05) / (y + .05) }

test('dark text stays readable on the surfaces it is used on', () => {
  for (const surface of ['#fff', '#fafafa', '#f7f7f8', '#f1f2f3', '#e9ebeb', '#cce4fc']) {
    assert.ok(contrast('#17191c', surface) >= 7, 'ink on ' + surface)
    assert.ok(contrast('#70747a', surface) >= 4.5, 'muted on ' + surface)
    assert.ok(contrast('#a54343', surface) >= 4.5, 'error on ' + surface)
  }
  assert.ok(contrast('#fff', '#222427') >= 7, 'primary button label')
})

test('transparency is kept and other values pass through', () => {
  assert.match(darkColor('rgba(255,255,255,0.69)'), /,0\.69\)$/)
  assert.match(darkColor('#ffffff80'), /,0\.5\)$/)
  assert.equal(darkColor('transparent'), 'transparent')
  assert.equal(darkColor('rgba(23,25,28,0.18)'), 'rgba(0,0,0,.55)')
})

test('the build wraps colours in screens and leaves media viewers alone', () => {
  const babel = require('@babel/core')
  const run = (file: string, code: string) => babel.transformSync(code, {
    filename: fileURLToPath(new URL('../src/' + file, import.meta.url)), babelrc: false, configFile: false,
    parserOpts: { plugins: ['jsx', 'typescript'] }, plugins: [require('../plugins/babel-theme-colors.js')],
  }).code as string
  const out = run('board/Goals.tsx', `const a = { color: '#fff', shadow: '0 1px 2px rgba(0,0,0,0.1)' }; const b = <Icon color="white" name="white-ish" />`)
  assert.match(out, /from "\.\.\/theme"/)
  assert.match(out, /color: _theme\.tone\("#fff"\)/)
  assert.match(out, /color=\{_theme\.tone\("white"\)\}/)
  assert.match(out, /'0 1px 2px rgba\(0,0,0,0\.1\)'/)
  assert.doesNotMatch(run('ImageViewer.tsx', `const a = '#000'`), /tone/)
})

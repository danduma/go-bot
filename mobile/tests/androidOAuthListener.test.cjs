const test = require('node:test')
const assert = require('node:assert/strict')
const { readFileSync, readdirSync } = require('node:fs')
const { join } = require('node:path')

const root = join(__dirname, '../modules/oauth-loopback/android')
const file = readdirSync(root, { recursive: true }).find(name => name.endsWith('OAuthLoopbackModule.kt'))
const source = readFileSync(join(root, file), 'utf8')
test('returning to the app keeps the Android sign-in receiver listening', () => {
  assert.doesNotMatch(source, /OnActivityEntersForeground/)
  assert.match(source, /AsyncFunction\("cancel"\)/)
  assert.match(source, /main\.postDelayed\(expiry, 15 \* 60 \* 1000L\)/)
})

const test = require('node:test')
const assert = require('node:assert/strict')
const { readFileSync } = require('node:fs')
const { join } = require('node:path')

const main = join(__dirname, '../modules/turn-notifier/android/src/main')
const read = name => readFileSync(join(main, 'java/com/kami/notify', name), 'utf8')

test('only a swiped notification reports its messages as dismissed', () => {
  const notifications = read('Notifications.kt')
  assert.equal(notifications.match(/setDeleteIntent\(DismissReceiver\.intent\(context, session, announced\)\)/g).length, 1)
  assert.match(readFileSync(join(main, 'AndroidManifest.xml'), 'utf8'), /DismissReceiver" android:exported="false"/)
  // Fetching notices says nothing about the owner.
  assert.doesNotMatch(read('NoticeWorker.kt') + read('TurnNotifierModule.kt') + read('NotifyPackage.kt'), /\/outcome|opened"/)
})

test('a dismissal goes to the account that got the message, or nowhere', () => {
  const source = read('Dismissed.kt')
  for (const part of ['class DismissReceiver', 'class DismissWorker']) {
    const body = source.slice(source.indexOf(part))
    assert.match(body, /getString\("server", null\) != /)
    assert.match(body, /getString\("account", null\) != /)
  }
})

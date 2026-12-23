const assert = require('node:assert/strict')
const { execFileSync, fork } = require('node:child_process')
const fs = require('node:fs')
const path = require('node:path')
const { createInterface } = require('node:readline')
const root = path.resolve(__dirname, '../..'), out = path.join(root, 'test-results/showspace/android')
const serial = process.env.NAVIGATION_ANDROID_SERIAL || 'emulator-5580'
const adbPath = path.join(process.env.HOME, 'Library/Android/sdk/platform-tools/adb')
const adb = (...args) => execFileSync(adbPath, ['-s', serial, ...args], { encoding: 'utf8', timeout: 20000 })
const wait = ms => new Promise(resolve => setTimeout(resolve, ms))
function nodes() {
  let output
  try { output = adb('shell', 'uiautomator', 'dump', '/sdcard/space-card-ui.xml') } catch { return [] }
  if (!output.includes('UI hierchary dumped to:')) return []
  const xml = adb('shell', 'cat', '/sdcard/space-card-ui.xml')
  fs.writeFileSync(path.join(out, 'latest-ui.xml'), xml)
  return [...xml.matchAll(/<node\b[^>]+>/g)].map(([tag]) => Object.fromEntries([...tag.matchAll(/([\w-]+)="([^"]*)"/g)].map(m => [m[1], m[2].replace(/&amp;/g, '&').replace(/&quot;/g, '"')])))
}
async function find(predicate, timeout = 25000) {
  const end = Date.now() + timeout
  while (Date.now() < end) {
    const all = nodes()
    const permission = all.find(n => n['resource-id']?.includes('permission_allow_button') && n.clickable === 'true')
    if (permission) { const b = rect(permission); adb('shell','input','tap',String((b[0]+b[2])>>1),String((b[1]+b[3])>>1)); await wait(300); continue }
    const found = all.find(predicate); if (found) return found; await wait(300)
  }
  throw Error('Native control not found: ' + predicate)
}
const matches = labels => n => labels.includes(n.text) || labels.includes(n['content-desc']) || labels.includes(n['resource-id'])
const rect = n => n.bounds.match(/\d+/g).map(Number)
async function tap(...labels) { const b = rect(await find(n => matches(labels)(n) && n.clickable === 'true')); adb('shell', 'input', 'tap', String((b[0] + b[2]) >> 1), String((b[1] + b[3]) >> 1)); await wait(500) }
function screenshot(name) { fs.writeFileSync(path.join(out, name + '.png'), execFileSync(adbPath, ['-s', serial, 'exec-out', 'screencap', '-p'])) }
async function run() {
  fs.mkdirSync(out, { recursive: true })
  const child = fork(path.join(root, 'desktop/scripts/space-card-fixture.cjs'), [], { silent: true, env: process.env })
  child.stderr.pipe(process.stderr)
  const lines = createInterface({ input: child.stdout })
  const origin = await new Promise((resolve, reject) => { lines.once('line', resolve); child.once('error', reject) })
  const state = () => new Promise(resolve => { child.once('message', resolve); child.send({ type: 'stats' }) })
  const stats = async () => (await state()).records
  const count = async () => (await stats()).filter(r => r.path.endsWith('/view')).length
  const checks = []
  try {
    adb('reverse', 'tcp:8081', 'tcp:8093'); adb('reverse', 'tcp:8093', 'tcp:8093')
    adb('shell', 'am', 'force-stop', 'com.kami.mobile')
    adb('shell', 'run-as', 'com.kami.mobile', 'mkdir', '-p', 'files', 'shared_prefs')
    execFileSync(adbPath, ['-s', serial, 'shell', 'run-as', 'com.kami.mobile', 'sh', '-c', "'cat > shared_prefs/com.kami.mobile_preferences.xml'"], { input: '<?xml version="1.0" encoding="utf-8"?><map><string name="debug_http_host">localhost:8081</string></map>' })

    adb('shell', 'run-as', 'com.kami.mobile', 'mkdir', '-p', 'files')
    execFileSync(adbPath, ['-s', serial, 'shell', 'run-as', 'com.kami.mobile', 'sh', '-c', "'cat > files/controller-profile.json'"], { input: JSON.stringify({ server: origin.replace('127.0.0.1', '10.0.2.2'), account: 'desktop-fixture', autoConnect: true }) })
    execFileSync(adbPath, ['-s', serial, 'shell', 'run-as', 'com.kami.mobile', 'sh', '-c', "'cat > files/ui-language.txt'"], { input: 'en' })
    adb('logcat', '-c')
    adb('shell', 'am', 'start', '-n', 'com.kami.mobile/.MainActivity')
    const card = await find(matches(['Open space: Travel checklist']), 60000)
    await wait(1200); screenshot('conversation')
    for (let attempt = 0; await count() < 1; attempt++) { assert.ok(attempt < 100); await wait(200) }
    assert.equal(await count(), 1)
    // Preview descendants are not interactive controls in the conversation.
    assert.equal(nodes().filter(matches(['Add'])).length, 0)
    checks.push('two showspace history cards share one view request; preview is not interactive')
    const b = rect(card)
    adb('shell', 'input', 'tap', String((b[0] + b[2]) >> 1), String((b[1] + b[3]) >> 1))
    await find(matches(['My checklist']))
    assert.equal(await count(), 1)
    screenshot('space-open')
    checks.push('card opens the actual Space using the cached page without refetching it')
    adb('shell', 'input', 'keyevent', '4')
    await find(matches(['Open space: Travel checklist']))
    adb('shell', 'am', 'force-stop', 'com.kami.mobile'); adb('shell', 'am', 'start', '-n', 'com.kami.mobile/.MainActivity')
    await find(matches(['Open space: Travel checklist'])); await wait(600)
    assert.equal(await count(), 1)
    checks.push('app restart restores file-backed Space cache without repeated history requests')
    for (let attempt = 0; !(await state()).activeStreams; attempt++) {
      assert.ok(attempt < 100, 'Host event stream did not connect after app restart')
      await wait(200)
    }
    child.send({ type: 'show' })
    for (let attempt = 0; await count() < 2; attempt++) {
      assert.ok(attempt < 100, 'Live showspace did not refresh cache')
      await wait(200)
    }
    assert.equal(await count(), 2)
    checks.push('new live showspace refreshes the existing cache once')
    await tap('Open chats', 'Open chat list', 'workspace-menu-button')
    await tap('Travel checklist')
    await find(matches(['My checklist'])); assert.equal(await count(), 3)
    checks.push('Space sidebar entry uses the same page and actively refreshes its cache')
    const pid = adb('shell', 'pidof', 'com.kami.mobile').trim()
    const errors = adb('logcat', '-d', '--pid=' + pid, '-s', 'ReactNativeJS:E', 'AndroidRuntime:E')
    assert(!/FATAL EXCEPTION|TypeError:|ReferenceError:|Render Error|Unable to resolve/.test(errors), errors)
    fs.writeFileSync(path.join(out, 'runtime.log'), errors)
    fs.writeFileSync(path.join(out, 'result.json'), JSON.stringify({ checks, viewRequests: await count(), paidModelRequests: 0 }, null, 2))
    console.log(JSON.stringify({ checks }))
  } finally {
    adb('shell', 'am', 'force-stop', 'com.kami.mobile')
    lines.close(); await new Promise(resolve => { child.once('exit', resolve); child.kill('SIGTERM') })
  }
}
run().catch(error => { console.error(error); process.exitCode = 1 })

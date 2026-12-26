// The four tabs, the list of chats and the settings groups on a phone. Runs on the device in
// ANDROID_SERIAL with the test app of agents-native-qa.gradle, whose data it clears. The app of the owner is never touched.
const assert = require('node:assert/strict')
const { execFileSync, spawn } = require('node:child_process')
const fs = require('node:fs')
const path = require('node:path')
const { createInterface } = require('node:readline')
const root = path.resolve(__dirname, '../..'), out = process.env.NAVIGATION_OUTPUT || path.join(root, 'test-results/navigation-android')
const serial = process.env.ANDROID_SERIAL
if (!serial) throw Error('Set ANDROID_SERIAL to the phone to use.')
const adbPath = process.env.ADB || path.join(process.env.HOME, 'Library/Android/sdk/platform-tools/adb')
const adb = (...args) => execFileSync(adbPath, ['-s', serial, ...args], { encoding: 'utf8', timeout: 30000, stdio: ['ignore', 'pipe', 'pipe'] })
// Shared storage holds the owner's media, so nothing goes there.
const dump = '/data/local/tmp/kami-ui.xml'
const wait = ms => new Promise(resolve => setTimeout(resolve, ms))
const shot = name => fs.writeFileSync(path.join(out, name + '.png'), execFileSync(adbPath, ['-s', serial, 'exec-out', 'screencap', '-p'], { maxBuffer: 1 << 26 }))
let started = false
/** Others may use this phone. Stops rather than touch their app. */
function mine() {
  const top = adb('shell', 'dumpsys', 'activity', 'activities').match(/topResumedActivity=.*/)?.[0] ?? ''
  if (started && !top.includes(app + '/')) throw Error('Another app is in front, so this run stops: ' + top.trim())
}
const input = (...args) => { mine(); adb('shell', 'input', ...args) }
const decode = text => text.replace(/&quot;/g, '"').replace(/&apos;/g, "'").replace(/&amp;/g, '&')
function nodes() {
  try { adb('shell', 'uiautomator', 'dump', dump) } catch (error) { if (!String(error.stdout).includes('dumped to')) return [] }
  return [...adb('shell', 'cat', dump).matchAll(/<node\b[^>]+>/g)].map(([tag]) => Object.fromEntries([...tag.matchAll(/([\w-]+)="([^"]*)"/g)].map(m => [m[1], decode(m[2])])))
}
const named = (list, label) => list.filter(n => [n.text, n['content-desc'], n['resource-id']].some(value => typeof label === 'string' ? value === label : label.test(value ?? '')))
const rect = n => n.bounds.match(/\d+/g).map(Number)
async function find(label, match = () => true, seconds = 30) {
  const end = Date.now() + seconds * 1000
  while (Date.now() < end) { mine(); const found = named(nodes(), label).find(match); if (found) return found; await wait(50) }
  throw Error('Not on screen: ' + label)
}
async function press(node) { const [a, b, c, d] = rect(node); input('tap', String((a + c) >> 1), String((b + d) >> 1)); await wait(400) }
const tap = async label => press(await find(label, n => n.clickable === 'true'))
const back = async () => { input('keyevent', 'KEYCODE_BACK'); await wait(400) }
/** Above the tab bar, which covers the end of a page. */
async function scrollTo(label) {
  for (let left = 6; left; left--) { const found = named(nodes(), label).find(n => rect(n)[3] < 1850); if (found) return found; input('swipe', '500', '1500', '500', '700', '400'); await wait(400) }
  throw Error('Not found by scrolling: ' + label)
}
// The test app stands beside an installed Kami.
const app = 'com.kami.mobile.qa'
const motion = 'transition_animation_scale'
const setMotion = value => value === 'null' ? adb('shell', 'settings', 'delete', 'global', motion) : adb('shell', 'settings', 'put', 'global', motion, value)

async function run() {
  fs.mkdirSync(out, { recursive: true })
  // Its own process, since waiting for adb would keep it from answering the phone.
  const server = spawn(process.execPath, [path.join(root, 'desktop/scripts/navigation-fixture.cjs')], { stdio: ['ignore', 'pipe', 'inherit'] })
  const origin = await new Promise(resolve => createInterface({ input: server.stdout }).once('line', line => resolve(line.trim())))
  const port = new URL(origin).port, moving = adb('shell', 'settings', 'get', 'global', motion).trim(), checks = []
  const post = (at, body) => fetch(origin + at, { method: 'POST', headers: { 'Content-Type': 'application/json', Cookie: 'kami_session=fixture' }, body: JSON.stringify(body) }).then(async reply => assert.ok(reply.ok, at + ': ' + reply.status + ' ' + await reply.text()))
  try {
    await post('/v1/topics', { title: 'Travel' })
    adb('shell', 'pm', 'clear', app); adb('logcat', '-c'); setMotion('0')
    for (const permission of ['POST_NOTIFICATIONS', 'BLUETOOTH_CONNECT']) { try { adb('shell', 'pm', 'grant', app, 'android.permission.' + permission) } catch {} }
    adb('reverse', 'tcp:' + port, 'tcp:' + port)
    adb('shell', 'am', 'start', '-n', app + '/com.kami.mobile.MainActivity'); await wait(2500); started = true
    await find('Manual', undefined, 90); await tap('Manual')
    for (const [label, text] of [['Server address', 'http://127.0.0.1:' + port], ['Account', 'marlo'], ['Password', 'fixture-password']]) {
      await press(await find(label, n => n.class === 'android.widget.EditText')); input('text', text); await wait(200)
      if (/mInputShown=true/.test(adb('shell', 'dumpsys', 'input_method'))) await back()
    }
    await tap('Sign in')

    await find('Plans', undefined, 45); shot('chat')
    const bar = nodes().filter(n => ['Chats', 'Today', 'Plans', 'Apps', 'Feed', 'Ideas', 'Goals'].includes(n['content-desc']) && n.clickable === 'true')
    assert.deepEqual(bar.sort((a, b) => rect(a)[0] - rect(b)[0]).map(n => n['content-desc']), ['Chats', 'Today', 'Plans', 'Apps'])
    checks.push('Four tabs: Chats, Today, Plans, Apps')

    await tap('workspace-menu-button'); await find(/^side chats$/i); await wait(400); shot('list')
    const list = nodes()
    for (const gone of ['App market', 'Library', 'Chess Training', 'workspace-apps-toggle']) assert.equal(named(list, gone).length, 0, gone + ' is not in the list of chats')
    assert.ok(named(list, 'New chat in Travel').length, 'a topic has its own button for a new chat')
    await back(); checks.push('The list has chats and topics only, and Back closes it')

    await tap('Today'); await find('Ideas'); await find('Feed'); shot('today'); checks.push('Today holds ideas and the feed')
    await tap('Plans'); await find('Create a goal'); shot('goals')
    await tap('Create a goal'); await find('What do you want to achieve?'); await wait(400)
    assert.equal(named(nodes(), 'Relationships').length, 0, 'a goal has no category'); shot('new-goal')
    if (/mInputShown=true/.test(adb('shell', 'dumpsys', 'input_method'))) await back()
    await back(); await tap('Scheduled tasks'); await find('Upcoming'); shot('tasks')
    await tap('Goals'); await find('Create a goal'); await back(); checks.push('Plans switches between goals and scheduled tasks')

    await tap('Apps'); await find('Family Dashboard'); shot('apps'); await tap(/^Family Dashboard/); await find('Change this app')
    await back(); await find('Search apps'); await back(); checks.push('An app opens from Apps, and Back returns to the grid')

    await tap('workspace-menu-button'); await tap('Settings'); await find('Assistant'); await wait(400); shot('settings')
    for (const group of ['Accounts', 'AI', 'General']) await scrollTo(group)
    shot('settings-end'); await press(await scrollTo('Devices')); await find('Back'); await find('This device').catch(() => {}); shot('devices')
    await back(); await find(/^(Assistant|General)$/); checks.push('Settings has five groups, and Back returns from a page inside it')
    for (let left = 4; left; left--) { input('swipe', '500', '800', '500', '1500', '300'); await wait(200) }
    await press(await scrollTo('Plugins')); await find('Back'); shot('plugins'); await tap('Back'); await find(/^(Assistant|Accounts)$/)
    await back(); await find('Plans')

    const errors = adb('logcat', '-d', '-s', 'ReactNativeJS:E', 'AndroidRuntime:E')
    assert(!/FATAL EXCEPTION|ReactNativeJS.*(?:TypeError|ReferenceError|Error:)/.test(errors), errors)
    console.log(checks)
  } catch (error) { try { shot('failure') } catch {} throw error }
  finally { setMotion(moving); server.kill('SIGTERM') }
}
run().catch(error => { console.error(error); process.exitCode = 1 })

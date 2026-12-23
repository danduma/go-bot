const assert = require('node:assert/strict')
const { execFileSync, fork } = require('node:child_process')
const fs = require('node:fs')
const path = require('node:path')
const { createInterface } = require('node:readline')
const root = path.resolve(__dirname, '../..'), out = path.join(root, 'test-results/companions')
const serial = process.env.COMPANION_ANDROID_SERIAL || 'emulator-5580'
const adbPath = process.env.ADB || path.join(process.env.HOME, 'Library/Android/sdk/platform-tools/adb')
const adb = (...args) => execFileSync(adbPath, ['-s', serial, ...args], { encoding: 'utf8', timeout: 20000 })
const wait = ms => new Promise(resolve => setTimeout(resolve, ms))
const rect = n => n.bounds.match(/\d+/g).map(Number)
function nodes() {
  try { adb('shell', 'uiautomator', 'dump', '/sdcard/companion-ui.xml') }
  catch (error) { if (!String(error.stdout).includes('UI hierchary dumped to:')) throw error }
  const xml = adb('shell', 'cat', '/sdcard/companion-ui.xml')
  fs.writeFileSync(path.join(out, 'android-latest-ui.xml'), xml)
  return [...xml.matchAll(/<node\b[^>]+>/g)].map(([tag]) => Object.fromEntries([...tag.matchAll(/([\w-]+)="([^"]*)"/g)].map(m => [m[1], m[2].replace(/&amp;/g, '&').replace(/&quot;/g, '"')])))
}
async function find(label, predicate = () => true) {
  const end = Date.now() + 30000
  while (Date.now() < end) {
    const all = nodes()
    const permission = all.find(n => n['resource-id']?.includes('permission_allow_button') && n.clickable === 'true')
    if (permission) {
      const b = rect(permission)
      adb('shell', 'input', 'tap', String((b[0] + b[2]) >> 1), String((b[1] + b[3]) >> 1)); await wait(300)
      continue
    }
    const found = all.find(n => [n.text, n['content-desc'], n['resource-id']].includes(label) && predicate(n))
    if (found) return found
    await wait(200)
  }
  throw Error('Native companion control missing: ' + label)
}
async function tap(label) {
  const b = rect(await find(label, n => n.clickable === 'true'))
  adb('shell', 'input', 'tap', String((b[0] + b[2]) >> 1), String((b[1] + b[3]) >> 1)); await wait(350)
}
const screenshot = name => fs.writeFileSync(path.join(out, name + '.png'), execFileSync(adbPath, ['-s', serial, 'exec-out', 'screencap', '-p']))
function writeLocal(name, content) {
  execFileSync(adbPath, ['-s', serial, 'shell', 'run-as', 'com.kami.mobile', 'sh', '-c', "'cat > files/" + name + "'"], { input: content })
}
async function run() {
  fs.mkdirSync(out, { recursive: true })
  const fixture = fork(path.join(__dirname, 'companions-fixture.cjs'), { silent: true })
  fixture.stderr.pipe(process.stderr)
  const lines = createInterface({ input: fixture.stdout })
  const origin = await new Promise(resolve => lines.once('line', resolve))
  const control = type => new Promise(resolve => { fixture.once('message', resolve); fixture.send({ type }) })
  const checks = []
  try {
    adb('shell', 'am', 'force-stop', 'com.kami.mobile')
    adb('shell', 'run-as', 'com.kami.mobile', 'mkdir', '-p', 'files')
    writeLocal('controller-profile.json', JSON.stringify({ server: origin.replace('127.0.0.1', '10.0.2.2'), account: 'marlo', autoConnect: true }))
    writeLocal('ui-language.txt', 'en')
    writeLocal('companion.txt', 'invalid-value')
    for (const permission of ['android.permission.POST_NOTIFICATIONS', 'android.permission.ACCESS_LOCAL_NETWORK']) {
      try { adb('shell', 'pm', 'grant', 'com.kami.mobile', permission) } catch {}
    }
    adb('logcat', '-c')
    adb('shell', 'am', 'start', '-n', 'com.kami.mobile/.MainActivity')
    await find('floating-companion-daydreaming')
    const idleBounds = rect(await find('Kami · Daydreaming…'))
    screenshot('android-main-idle')
    checks.push('Main chat starts daydreaming; invalid local choice uses default third character')
    await control('start'); await find('floating-companion-thinking')
    const thinkingBounds = rect(await find('Kami · Thinking…'))
    assert(idleBounds[2] - idleBounds[0] > thinkingBounds[2] - thinkingBounds[0], 'Floating state label expands and shrinks with its content')
    screenshot('android-thinking')
    checks.push('New turn with empty Assistant stream stays thinking despite historical replies; labels use ellipses and fit their content')
    await control('first'); await find('floating-companion-working'); screenshot('android-working')
    await find('assistant-companion-original')
    await control('retry'); await find('floating-companion-working')
    checks.push('First delta switches to working and an empty retry keeps working')
    await control('finish'); await find('floating-companion-daydreaming')
    await control('start'); await find('floating-companion-thinking')
    await control('finish'); await find('floating-companion-daydreaming')
    checks.push('Turn end returns to daydreaming; a subsequent turn starts thinking again')
    await tap('Me'); await tap('Settings'); await tap('Companion')
    await find('Headphone fluff', n => n.selected === 'true')
    await tap('Working'); await find('Working', n => n.selected === 'true'); await wait(600); screenshot('android-settings-working')
    for (const label of ['Original', 'Thinking', 'Working', 'Daydreaming']) await tap(label)
    await tap('Orange cat')
    await find('Orange cat', n => n.selected === 'true')
    assert.equal(adb('shell', 'run-as', 'com.kami.mobile', 'cat', 'files/companion.txt').trim(), 'orange-cat')
    screenshot('android-settings-selected')
    // Scroll the actual selector to inspect the lower four cards as well.
    adb('shell', 'input', 'swipe', '280', '1800', '280', '550', '450'); await wait(400)
    for (const label of ['Mushroom dog', 'Capybara', 'Ivory robot', 'Yellow robot']) await find(label)
    screenshot('android-settings-lower')
    checks.push('Native selector exposes all eight roles and four state previews; selection writes only a local ID')
    await tap('Close')
    adb('shell', 'am', 'force-stop', 'com.kami.mobile')
    adb('shell', 'am', 'start', '-n', 'com.kami.mobile/.MainActivity')
    await find('floating-companion-daydreaming')
    assert.equal(adb('shell', 'run-as', 'com.kami.mobile', 'cat', 'files/companion.txt').trim(), 'orange-cat')
    screenshot('android-selection-restored')
    checks.push('Selected character survives native force-stop and restart')
    await tap('Open chat list'); await tap('Project notes')
    await find('floating-companion-original')
    await control('ordinary'); await find('Ordinary chat is working.')
    await find('floating-companion-original'); await find('assistant-companion-original'); screenshot('android-ordinary-original')
    checks.push('Ordinary chat floating avatar remains original during an active turn')
    adb('shell', 'am', 'force-stop', 'com.kami.mobile')
    writeLocal('ui-language.txt', 'zh-CN')
    adb('shell', 'am', 'start', '-n', 'com.kami.mobile/.MainActivity')
    await find('floating-companion-daydreaming')
    await tap('我的'); await tap('设置'); await tap('虚拟形象')
    await tap('耳机卷毛小兽'); await find('耳机卷毛小兽', n => n.selected === 'true')
    await tap('工作中'); await find('工作中', n => n.selected === 'true'); await wait(600)
    screenshot('android-settings-zh')
    checks.push('Chinese native selector and state labels render correctly')
    const stats = await control('stats')
    assert(!stats.records.some(r => ['PUT', 'PATCH', 'DELETE'].includes(r.method) || r.path.includes('/companions')), 'Companion changes send no backend settings request')
    const errors = adb('logcat', '-d', '-s', 'ReactNativeJS:E', 'AndroidRuntime:E')
    fs.writeFileSync(path.join(out, 'android-runtime.log'), errors)
    assert(!/FATAL EXCEPTION|ReactNativeJS.*(?:TypeError|ReferenceError|Error:)/.test(errors), errors)
    fs.writeFileSync(path.join(out, 'android-checks.json'), JSON.stringify({ checks, native: true, physicalDevice: false }, null, 2))
    console.log(checks)
  } catch (error) { screenshot('android-failure'); throw error }
  finally { lines.close(); fixture.kill('SIGTERM') }
}
run().catch(error => { console.error(error); process.exitCode = 1 })

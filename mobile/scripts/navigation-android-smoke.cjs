const assert = require('node:assert/strict')
const { execFileSync, spawn } = require('node:child_process')
const fs = require('node:fs')
const path = require('node:path')
const { createInterface } = require('node:readline')
const root = path.resolve(__dirname, '../..'), out = process.env.NAVIGATION_OUTPUT || path.join(root, 'test-results/navigation-redesign')
const serial = process.env.NAVIGATION_ANDROID_SERIAL || 'emulator-5580'
const language = process.env.NAVIGATION_LANGUAGE || 'en'
const suffix = language === 'zh-CN' ? '-zh' : ''
const adbPath = process.env.ADB || path.join(process.env.HOME, 'Library/Android/sdk/platform-tools/adb')
const adb = (...args) => execFileSync(adbPath, ['-s', serial, ...args], { encoding: 'utf8', timeout: 20000 })
const wait = ms => new Promise(resolve => setTimeout(resolve, ms))
function nodes() {
  let output
  try { output = adb('shell', 'uiautomator', 'dump', '/sdcard/navigation-ui.xml') }
  catch (error) { if (!String(error.stdout).includes('UI hierchary dumped to:')) throw error; output = error.stdout }
  if (!output.includes('UI hierchary dumped to:')) return []
  const xml = adb('shell', 'cat', '/sdcard/navigation-ui.xml')
  fs.writeFileSync(path.join(out, 'android-latest-ui.xml'), xml)
  return [...xml.matchAll(/<node\b[^>]+>/g)].map(([tag]) => Object.fromEntries([...tag.matchAll(/([\w-]+)="([^"]*)"/g)].map(m => [m[1], m[2].replace(/&amp;/g, '&').replace(/&quot;/g, '"')])))
}
async function find(labels, timeout = 30000, predicate = () => true) {
  const end = Date.now() + timeout
  while (Date.now() < end) {
    const all = nodes()
    const permission = all.find(n => n['resource-id']?.includes('permission_allow_button') && n.clickable === 'true')
    if (permission) { const b=rect(permission); adb('shell','input','tap',String((b[0]+b[2])>>1),String((b[1]+b[3])>>1)); await wait(300); continue }
    const matches = all.filter(n => (labels.includes(n.text) || labels.includes(n['content-desc']) || labels.includes(n['resource-id'])) && predicate(n))
    const found = matches.find(n => n.clickable === 'true') || matches[0]
    if (found) return found
    await wait(300)
  }
  throw new Error('Native control not found: ' + labels.join(' / '))
}
const rect = n => n.bounds.match(/\d+/g).map(Number)
async function tap(...labels) { const b = rect(await find(labels, 30000, n => n.clickable === 'true')); adb('shell', 'input', 'tap', String((b[0] + b[2]) >> 1), String((b[1] + b[3]) >> 1)); await wait(400) }
function screenshot(name) { fs.writeFileSync(path.join(out, name + suffix + '.png'), execFileSync(adbPath, ['-s', serial, 'exec-out', 'screencap', '-p'])) }
async function startFixture() {
  // ADB inspection is synchronous. Serve HTTP in another process so inspecting
  // the native UI cannot stall its API requests and produce false timeouts.
  const child = spawn(process.execPath, [path.join(root, 'desktop/scripts/navigation-fixture.cjs')], { stdio: ['ignore', 'pipe', 'inherit'] })
  const lines = createInterface({ input: child.stdout })
  const origin = await new Promise((resolve, reject) => {
    const timer = setTimeout(() => { child.kill(); reject(Error('Navigation fixture did not start')) }, 10000)
    lines.once('line', line => { clearTimeout(timer); resolve(line.trim()) })
    child.once('error', error => { clearTimeout(timer); reject(error) })
  })
  return { origin, close: () => new Promise(resolve => { lines.close(); child.once('exit', resolve); child.kill('SIGTERM') }) }
}
async function run() {
  fs.mkdirSync(out, { recursive: true })
  const fixture = await startFixture(), checks = []
  let recording
  try {
    for (const permission of ['android.permission.BLUETOOTH_CONNECT', 'android.permission.NEARBY_WIFI_DEVICES', 'android.permission.POST_NOTIFICATIONS']) {
      try { adb('shell', 'pm', 'grant', 'com.kami.mobile', permission) } catch {}
    }
    adb('reverse', 'tcp:8081', 'tcp:8093'); adb('reverse', 'tcp:8093', 'tcp:8093')
    adb('shell', 'am', 'force-stop', 'com.kami.mobile')
    adb('shell', 'run-as', 'com.kami.mobile', 'mkdir', '-p', 'files')
    execFileSync(adbPath, ['-s', serial, 'shell', 'run-as', 'com.kami.mobile', 'sh', '-c', "'cat > files/controller-profile.json'"], { input: JSON.stringify({ server: fixture.origin.replace('127.0.0.1', '10.0.2.2'), account: 'marlo', autoConnect: true }), timeout: 10000 })
    execFileSync(adbPath, ['-s', serial, 'shell', 'run-as', 'com.kami.mobile', 'sh', '-c', "'cat > files/ui-language.txt'"], { input: language, timeout: 10000 })
    adb('logcat', '-c')
    adb('shell', 'am', 'start', '-n', 'com.kami.mobile/.MainActivity')
    await find(['Open chats', 'Open chat list', '打开会话列表'])
    recording = spawn(adbPath, ['-s', serial, 'shell', 'screenrecord', '--bit-rate', '4000000', '/sdcard/navigation.mp4'], { stdio: 'ignore' })
    const menuRect = () => {
      const buttons = nodes().filter(n => n['resource-id'] === 'workspace-menu-button')
      assert.equal(buttons.length, 1, 'exactly one foreground menu button is exposed')
      return rect(buttons[0])
    }
    const closedMenu = menuRect()
    const edgeX = Math.max(1, closedMenu[0] / 2)
    const swipeOpen = y => adb('shell', 'input', 'swipe', String(edgeX), String(y), '350', String(y), '420')
    const swipeClose = y => {
      const exposedX = menuRect()[0] + 8
      adb('shell', 'input', 'swipe', String(exposedX), String(y), '25', String(y), '420')
    }
    swipeOpen(570)
    await find(['Family Dashboard'])
    const openedMenu = menuRect()
    assert.equal(openedMenu[2] - openedMenu[0], closedMenu[2] - closedMenu[0], 'button width stays fixed')
    assert.equal(openedMenu[3] - openedMenu[1], closedMenu[3] - closedMenu[1], 'button height stays fixed')
    assert.equal(openedMenu[1], closedMenu[1], 'button keeps its vertical position')
    assert(openedMenu[0] > closedMenu[0] + 250, 'the same foreground control moves with the page')
    screenshot('android-chat-swipe-open')
    swipeClose(500)
    await find(['Open chats', 'Open chat list', '打开会话列表'])
    assert.deepEqual(menuRect(), closedMenu, 'left swipe restores the original menu bounds')
    checks.push('A left-edge chat swipe opens the sidebar; a left swipe from the exposed page closes it; the menu button keeps its size')
    await tap('Open chats', 'Open chat list', '打开会话列表')
    await find(['Family Dashboard'])
    screenshot('android-sidebar')
    let all = nodes(), account = all.find(n => n.text === 'marlo'), spaces = all.find(n => n.text === 'Spaces' || n.text === 'SPACES' || n.text === '空间')
    assert(all.some(n => n.text === (language === 'zh-CN' ? '会话' : 'CHATS')), 'conversation caption follows the selected interface language')
    assert.equal(spaces.text, language === 'zh-CN' ? '空间' : 'SPACES', 'Spaces caption follows the selected interface language')
    checks.push('Localized section labels preserve conversation and Space titles verbatim')
    const initial = { account: rect(account), spaces: rect(spaces) }
    const scroll = all.find(n => n['resource-id'] === 'workspace-chats-scroll')
    assert(scroll, 'actual independent conversation ScrollView is present')
    const b = rect(scroll), x = (b[0] + b[2]) >> 1
    adb('shell', 'input', 'swipe', String(x), String(b[3] - 20), String(x), String(b[1] + 20), '450')
    await wait(400)
    all = nodes(); account = all.find(n => n.text === 'marlo'); spaces = all.find(n => n.text === 'Spaces' || n.text === 'SPACES' || n.text === '空间')
    assert.deepEqual(rect(account), initial.account, 'scrolling conversations keeps the account heading fixed')
    assert.deepEqual(rect(spaces), initial.spaces, 'scrolling conversations keeps the Spaces section fixed')
    const conversation = all.find(n => n['content-desc'] === 'Conversation 1')
    assert(conversation && rect(conversation)[1] >= b[1] && rect(conversation)[3] > rect(conversation)[1] && rect(conversation)[3] <= b[3], 'a later conversation is visible inside the independent scroll viewport')
    assert(!all.some(n => n['content-desc'] === 'Kami' && rect(n)[0] < b[2] && rect(n)[3] > rect(n)[1]), 'the first conversation has scrolled out of the sidebar viewport')
    screenshot('android-chats-scrolled'); checks.push('Conversation list scrolls independently without moving account or Spaces')
    const row = rect(await find(['Scotland Trip Planner']))
    adb('shell', 'input', 'swipe', '300', String(row[1] + 40), '300', String(Math.max(180, row[1] - 400)), '450')
    await wait(400)
    all = nodes(); account = all.find(n => n.text === 'marlo')
    assert(!account || rect(account)[1] < initial.account[1], 'swiping outside conversations scrolls the entire sidebar')
    screenshot('android-sidebar-scrolled'); checks.push('Outside the conversation region, the complete sidebar scrolls')
    await tap('Close sidebar', '收起会话列表')
    await tap('Open chats', 'Open chat list', '打开会话列表')
    await tap('Family Dashboard')
    await find(['Your ideas, plans and everyday notes.'])
    screenshot('android-space-open'); checks.push('Space opens its actual native WebView from the sidebar')
    assert.deepEqual(menuRect(), closedMenu, 'Space and chat use the same foreground menu geometry')
    swipeOpen(500)
    assert.deepEqual(menuRect(), closedMenu, 'right swipe on a Space leaves the sidebar closed, including at the screen edge')
    await tap('Open chats', 'Open chat list', '打开会话列表')
    await find(['Family Dashboard'], 30000, n => n.clickable === 'true')
    screenshot('android-space-swipe-open')
    swipeClose(500)
    await find(['Your ideas, plans and everyday notes.'])
    assert.deepEqual(menuRect(), closedMenu, 'swiping the Space peek closed restores the same control')
    checks.push('Space swipes never open the sidebar; the menu button opens it and an exposed-page left swipe closes it')
    await tap('Open chats', 'Open chat list', '打开会话列表')
    const selected = await find(['Family Dashboard'], 30000, n => n.clickable === 'true')
    assert.equal(selected.selected, 'true', 'the current Space remains selected when the sidebar reopens')
    assert(!nodes().some(n => /^(Could not (load|open) spaces?\.|无法(?:加载|打开)空间。)/.test(n.text)), 'native navigation shows no Space loading errors')
    screenshot('android-space-selected')
    await tap('Kami')
    await find(['Open chats', 'Open chat list', '打开会话列表'])
    checks.push('Switching back to a conversation restores the chat page')
    await tap('Open chats', 'Open chat list', '打开会话列表')
    adb('shell', 'input', 'keyevent', '4')
    await find(['Open chats', 'Open chat list', '打开会话列表'])
    checks.push('Android Back closes the revealed sidebar')
    await tap('Me', '我的')
    const profile = nodes()
    assert(!profile.some(n => ['Spaces', 'SPACES', '空间'].includes(n.text)), 'Me has no Spaces tab')
    screenshot('android-me-without-spaces')
    checks.push('Me contains no Spaces tab; Spaces remain available from the workspace sidebar')
    const errors = adb('logcat', '-d', '-s', 'ReactNativeJS:E', 'AndroidRuntime:E')
    fs.writeFileSync(path.join(out, 'android-runtime.log'), errors)
    assert(!/FATAL EXCEPTION|ReactNativeJS.*(?:TypeError|ReferenceError|Error:)/.test(errors), errors)
    fs.writeFileSync(path.join(out, 'android-checks' + suffix + '.json'), JSON.stringify({ checks, initial, language, cssViewport: { width: 390, height: 844 }, native: true, physicalDevice: false }, null, 2))
    console.log(checks)
  } catch (error) { screenshot('android-failure'); throw error }
  finally {
    if (recording) { try { adb('shell', 'pkill', '-INT', 'screenrecord'); await wait(700); adb('pull', '/sdcard/navigation.mp4', path.join(out, 'android-navigation' + suffix + '.mp4')) } catch {} }
    await fixture.close()
  }
}
run().catch(error => { console.error(error); process.exitCode = 1 })

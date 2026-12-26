// The coding agents on a real phone: sign in to Codex, be closed by the system while the browser is open, come
// back to the same attempt, bring a code back for Claude, follow tasks, and answer requests from the bell and
// from a notification.
// It uses the test app of agents-native-qa.gradle only. The app of the owner is never opened, stopped or changed.
//   AGENTS_ANDROID_SERIAL=<serial> node mobile/scripts/agents-android-smoke.cjs [folder for screenshots]
const assert = require('node:assert/strict')
const { execFileSync, fork } = require('node:child_process')
const fs = require('node:fs')
const path = require('node:path')
const { createInterface } = require('node:readline')

const serial = process.env.AGENTS_ANDROID_SERIAL, app = 'com.kami.mobile.qa'
const out = path.resolve(process.argv[2] || path.join(__dirname, '../../test-results/agents-android'))
const adbPath = process.env.ADB || path.join(process.env.HOME, 'Library/Android/sdk/platform-tools/adb')
const adb = (...args) => execFileSync(adbPath, ['-s', serial, ...args], { encoding: 'utf8', timeout: 20000 })
const wait = ms => new Promise(resolve => setTimeout(resolve, ms))
const middle = node => { const [left, top, right, bottom] = node.bounds.match(/\d+/g).map(Number); return [String((left + right) >> 1), String((top + bottom) >> 1)] }
const dump = '/data/local/tmp/kami-agents-ui.xml'
const unescape = text => text.replace(/&quot;/g, '"').replace(/&apos;/g, "'").replace(/&#(\d+);/g, (_, code) => String.fromCodePoint(Number(code))).replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&amp;/g, '&')

function nodes() {
  // The dump fails while something on the screen moves. The next look tries again.
  try { adb('shell', 'uiautomator', 'dump', dump) } catch (error) { if (!String(error.stdout).includes('dumped to:')) return [] }
  const xml = adb('shell', 'cat', dump)
  return [...xml.matchAll(/<node\b[^>]+>/g)].map(([tag]) => Object.fromEntries([...tag.matchAll(/([\w-]+)="([^"]*)"/g)].map(([, name, value]) => [name, unescape(value)])))
}
const says = (node, what) => [node.text, node['content-desc'], node['resource-id']].some(text => typeof what === 'string' ? text === what : what.test(text ?? ''))
async function find(what, also = () => true, limit = 30_000) {
  for (const end = Date.now() + limit; Date.now() < end; await wait(250)) {
    const all = nodes(), allow = all.find(node => node['resource-id']?.includes('permission_allow_button'))
    if (allow) { adb('shell', 'input', 'tap', ...middle(allow)); continue }
    const matches = all.filter(node => says(node, what) && also(node)), node = matches.find(node => node.clickable === 'true') ?? matches[0]
    if (node) return node
  }
  throw Error('Not on the screen: ' + what)
}
const gone = async what => { for (const end = Date.now() + 15_000; nodes().some(node => says(node, what)); await wait(250)) assert.ok(Date.now() < end, 'still on the screen: ' + what) }
const tap = async (what, also) => { adb('shell', 'input', 'tap', ...middle(await find(what, also))); await wait(400) }
/** Moves the page up until the control is on it. */
async function reach(what) {
  const [, width, height] = /(\d+)x(\d+)/.exec(adb('shell', 'wm', 'size')).map(Number)
  for (let left = 8; left; left--) {
    if (nodes().some(node => says(node, what))) return
    adb('shell', 'input', 'swipe', String(width >> 1), String(Math.round(height * .7)), String(width >> 1), String(Math.round(height * .4)), '350'); await wait(400)
  }
  throw Error('Not on the page: ' + what)
}
const type = text => adb('shell', 'input', 'text', text.replaceAll(' ', '%s'))
const front = () => /mCurrentFocus=.*?\s([\w.]+)\//.exec(adb('shell', 'dumpsys', 'window'))?.[1]
async function inFront(own, what) { for (const end = Date.now() + 15_000; (front() === app) !== own; await wait(250)) assert.ok(Date.now() < end, what) }
const open = () => adb('shell', 'am', 'start', '-n', app + '/com.kami.mobile.MainActivity')
const screenshot = name => fs.writeFileSync(path.join(out, name + '.png'), execFileSync(adbPath, ['-s', serial, 'exec-out', 'screencap', '-p'], { timeout: 20000 }))
const write = (name, text) => execFileSync(adbPath, ['-s', serial, 'shell', 'run-as', app, 'sh', '-c', `'mkdir -p files && cat > files/${name}'`], { input: text, timeout: 20000 })
async function say(text) { await tap('Message', node => node.class === 'android.widget.EditText'); type(text); await tap('Send message') }

async function run() {
  assert.ok(serial, 'Set AGENTS_ANDROID_SERIAL to the phone for tests.')
  assert.ok(adb('shell', 'pm', 'list', 'packages', app).split(/\s+/).includes('package:' + app), 'Install the test app first, built with agents-native-qa.gradle.')
  fs.mkdirSync(out, { recursive: true })
  const host = fork(path.join(__dirname, 'agents-fixture.cjs'), { silent: true }), lines = createInterface({ input: host.stdout })
  host.stderr.pipe(process.stderr)
  const origin = await new Promise((resolve, reject) => { lines.once('line', resolve); host.once('exit', () => reject(Error('The test Host did not start.'))) })
  const port = 'tcp:' + new URL(origin).port
  const control = (type, more) => new Promise(resolve => { host.once('message', ({ result }) => resolve(result)); host.send({ type, ...more }) })
  const checks = [], passed = text => { checks.push(text); console.log('✓ ' + text) }
  try {
    adb('reverse', port, port)
    adb('shell', 'pm', 'clear', app)
    try { adb('shell', 'pm', 'grant', app, 'android.permission.POST_NOTIFICATIONS') } catch { /* Older Android needs none. */ }
    write('controller-profile.json', JSON.stringify({ server: origin, account: 'marlo', autoConnect: false })); write('ui-language.txt', 'en')
    adb('logcat', '-c'); open()
    await tap('Password', node => node.class === 'android.widget.EditText'); type('synthetic'); adb('shell', 'input', 'keyevent', '66')
    await find('Waiting for you')

    await tap('Open chat list'); await tap('Settings'); await reach(/^Agents/); await tap(/^Agents/)
    await find('Kami needs at least one agent to do bigger work'); screenshot('empty')
    await tap(/^Codex/); await find('Installing Codex…')
    await control('link', { id: 'attempt-1', userCode: 'WXYZ-1234' })
    await find('WXYZ-1234'); await tap('Copy code'); await find('Copied'); screenshot('sign-in')
    await tap('Open sign-in page'); await inFront(false, 'the system browser opens')
    adb('shell', 'am', 'kill', app); await wait(1000)
    assert.throws(() => adb('shell', 'pidof', app), 'the system has closed the app')
    open(); await find('WXYZ-1234'); screenshot('returned')
    passed('an app that the system closed returns to the attempt that is open on the Host')
    await control('signedIn', { id: 'attempt-1' }); await find('Signed in.'); await tap('Done'); await find(/Plus · Ready/); screenshot('accounts')
    await tap('Close')
    passed('Codex is signed in with a code that was copied before leaving')

    await tap('Back to chat'); await say('Sign in to Claude'); await tap('Open sign-in page'); await inFront(false, 'the system browser opens')
    open(); await inFront(true, 'the app comes back')
    await find('Code or address from that page', node => node.class === 'android.widget.EditText' && node.focused === 'true')
    await tap('Paste'); await find('WXYZ-1234', node => node.class === 'android.widget.EditText'); screenshot('code')
    await tap('Continue'); await find('Checking the sign-in…')
    assert.deepEqual(await control('codes'), ['WXYZ-1234'])
    await control('signedIn', { id: 'chat-attempt' }); await find('Signed in.')
    passed('on return from the browser the code field has the keyboard, and Paste fills it')

    await say('Do two things'); await find(/Tasks running: 2/)
    await tap(/Tasks running: 2/); await tap(/Compare train fares to Lyon/); await find('Searching the web'); screenshot('task')
    await tap('Show the work'); await find('I am starting.')
    passed('the bell lists running tasks and opens the card of one')

    await control('hold'); await find(/Waiting for you: 1/); await tap(/Waiting for you: 1/); await tap(/^Run a command/); await find('npm publish --dry-run'); screenshot('approval')
    await tap('Allow once'); await gone(/Waiting for you: 1/)
    passed('the bell opens the approval, and the answer takes it off the list')

    await control('begin'); await wait(500); adb('shell', 'input', 'keyevent', '3'); await inFront(false, 'the phone shows its start screen')
    await control('permit'); await wait(1500)
    adb('shell', 'cmd', 'statusbar', 'expand-notifications'); await tap('Question from the assistant')
    await inFront(true, 'the notification opens the app'); await find('Allow once'); await find(/Write outside the workspace/); screenshot('notification')
    passed('a notification opens the waiting request')

    const errors = adb('logcat', '-d', '-s', 'ReactNativeJS:E', 'AndroidRuntime:E')
    assert.doesNotMatch(errors, /ReactNativeJS.*(?:TypeError|ReferenceError|Error:)/, errors)
    fs.writeFileSync(path.join(out, 'checks.json'), JSON.stringify({ checks, model: adb('shell', 'getprop', 'ro.product.model').trim() }, null, 2))
  } catch (error) { try { screenshot('failed') } catch { /* The first error says more. */ } throw error }
  finally {
    for (const undo of [['shell', 'am', 'force-stop', app], ['reverse', '--remove', port], ['shell', 'rm', '-f', dump]]) try { adb(...undo) } catch { /* The phone may be gone. */ }
    lines.close(); host.kill('SIGTERM')
  }
}
run().catch(error => { console.error(error); process.exitCode = 1 })

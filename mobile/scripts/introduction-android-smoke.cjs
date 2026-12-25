// A newcomer on a phone names Kami, designs it and chooses how it talks. Runs on the
// device in ANDROID_SERIAL with a debug build and Metro on port 8093. Clears the app's data.
const assert = require('node:assert/strict')
const { execFileSync } = require('node:child_process')
const fs = require('node:fs')
const path = require('node:path')
const { startFixture } = require('../../desktop/scripts/controller-fixture.cjs')
const out = path.resolve(__dirname, '../../test-results/introduction')
const serial = process.env.ANDROID_SERIAL
if (!serial) throw Error('Set ANDROID_SERIAL to the phone to use.')
const adb = (...args) => execFileSync('adb', ['-s', serial, ...args], { encoding: 'utf8', timeout: 30000 })
// Shared storage holds the owner's media, so nothing goes there.
const dump = '/data/local/tmp/kami-ui.xml'
const wait = ms => new Promise(resolve => setTimeout(resolve, ms))
const shot = name => fs.writeFileSync(path.join(out, 'android-' + name + '.png'), execFileSync('adb', ['-s', serial, 'exec-out', 'screencap', '-p'], { maxBuffer: 1 << 26 }))
const decode = text => text.replace(/&#(\d+);/g, (_, code) => String.fromCodePoint(code)).replace(/&quot;/g, '"').replace(/&apos;/g, "'").replace(/&amp;/g, '&')
function nodes() {
  try { adb('shell', 'uiautomator', 'dump', dump) } catch (error) {
    if (String(error.stderr).includes('REFUSED')) throw error
    if (!String(error.stdout).includes('dumped to')) return []
  }
  return [...adb('shell', 'cat', dump).matchAll(/<node\b[^>]+>/g)].map(([tag]) => Object.fromEntries([...tag.matchAll(/([\w-]+)="([^"]*)"/g)].map(m => [m[1], decode(m[2])])))
}
/** Others may use this phone. Stops rather than touch their app. */
function mine() {
  const top = adb('shell', 'dumpsys', 'activity', 'activities').match(/topResumedActivity=.*/)?.[0] ?? ''
  if (started && !top.includes('com.kami.mobile/')) throw Error('Another app is in front, so this run stops: ' + top.trim())
}
let started = false
const input = (...args) => { mine(); adb('shell', 'input', ...args) }
async function find(label, match = () => true, seconds = 30) {
  const end = Date.now() + seconds * 1000
  while (Date.now() < end) {
    mine()
    const found = nodes().find(n => [n.text, n['content-desc'], n['resource-id']].some(value => typeof label === 'string' ? value === label : label.test(value ?? '')) && match(n))
    if (found) return found
    await new Promise(resolve => setImmediate(resolve))
  }
  throw Error('Not on screen: ' + label)
}
async function press(node) { const [a, b, c, d] = node.bounds.match(/\d+/g).map(Number); input('tap', String((a + c) >> 1), String((b + d) >> 1)); await wait(350) }
const tap = async label => press(await find(label, n => n.clickable === 'true'))
const type = async (label, text) => { await press(await find(label, n => n.class === 'android.widget.EditText')); input('text', text); await wait(200) }

async function run() {
  fs.mkdirSync(out, { recursive: true })
  assert.equal(adb('get-state').trim(), 'device')
  const fixture = await startFixture({ newcomer: true }), port = new URL(fixture.origin).port
  try {
    adb('shell', 'pm', 'clear', 'com.kami.mobile'); adb('logcat', '-c')
    adb('reverse', 'tcp:8081', 'tcp:8093'); adb('reverse', 'tcp:' + port, 'tcp:' + port)
    adb('shell', 'am', 'start', '-n', 'com.kami.mobile/.MainActivity')
    await wait(2500); started = true
    const first = await find(/./, n => n.class === 'android.widget.EditText', 90)
    shot('sign-in'); assert.ok(first)
    const fields = nodes().filter(n => n.class === 'android.widget.EditText')
    for (const [i, text] of ['http://127.0.0.1:' + port, 'desktop-fixture', 'fixture-password'].entries()) { await press(nodes().filter(n => n.class === 'android.widget.EditText')[i]); input('text', text); await wait(200) }
    assert.equal(fields.length, 3); shot('filled')
    if (nodes().some(n => n.text === 'Sign in' || n['content-desc'] === 'Sign in')) await tap('Sign in')
    else { input('keyevent', 'KEYCODE_ENTER'); await wait(500) }

    await find('introduction', undefined, 45); await find('Hi, I’m Kami!'); shot('hello')
    await type('Name', 'Luna'); await find('Hi, I’m Luna!'); await wait(500); shot('named')
    const button = await find('Continue', n => n.clickable === 'true')
    assert.ok(button, 'Continue stays above the keyboard'); await press(button)
    await find('Now make me yours'); await tap('Teal'); await tap('Capsule'); await wait(700); shot('design')
    await tap('Continue'); await find('How should I talk to you?'); shot('manner')
    await tap('Playful'); await find(/do we clone you/); await wait(600); shot('manner-playful')
    await tap('Continue'); await find('I run your marketing')
    await tap('Skip'); await find('floating-bit-idle'); await find('Luna'); await wait(600); shot('chat')
    await find(/^Hi, I'm Luna, your personal/)
    const { name, look, personality, introduced } = fixture.assistant
    assert.deepEqual([name, look, introduced], ['Luna', 'bit:capsule.dot.sort.teal', true]); assert.match(personality, /^Be playful/)
    await tap('Open chat list'); await find('Luna', n => n.clickable === 'true'); await wait(400); shot('sidebar')

    started = false; adb('shell', 'am', 'force-stop', 'com.kami.mobile'); adb('shell', 'am', 'start', '-n', 'com.kami.mobile/.MainActivity'); await wait(2500); started = true
    await find('floating-bit-idle', undefined, 60); await wait(1500)
    assert.ok(!nodes().some(n => n['resource-id'] === 'introduction'), 'it asks once'); await find('Luna')
    const errors = adb('logcat', '-d', '-s', 'ReactNativeJS:E', 'AndroidRuntime:E')
    assert.ok(!/FATAL EXCEPTION|TypeError|ReferenceError/.test(errors), errors)
    console.log('The phone names, designs and tunes Kami once, and keeps it after a restart.')
  } catch (error) { try { mine(); shot('failure') } catch { /* The phone may be gone. */ } throw error }
  finally { try { adb('shell', 'rm', '-f', dump); adb('reverse', '--remove', 'tcp:' + port) } catch { /* It ends with the connection. */ } await fixture.close() }
}
run().catch(error => { console.error(error); process.exitCode = 1 })

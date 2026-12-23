const assert = require('node:assert/strict')
const { execFileSync } = require('node:child_process')
const fs = require('node:fs')
const path = require('node:path')
const { startFixture } = require('../../desktop/scripts/controller-fixture.cjs')
const root = path.resolve(__dirname, '../..'),
  serial = process.env.SPACES_ANDROID_SERIAL || 'emulator-5580'
const adbPath = process.env.ADB || path.join(process.env.HOME, 'Library/Android/sdk/platform-tools/adb')
const adb = (...args) => execFileSync(adbPath, ['-s', serial, ...args], { encoding: 'utf8', timeout: 20000 })
const wait = (ms) => new Promise((r) => setTimeout(r, ms))
const visible = n => { const b=n.bounds.match(/\d+/g).map(Number);return b[2]>b[0]&&b[3]>b[1] }
function nodes() {
  let output
  try { output = adb('shell', 'uiautomator', 'dump', '/sdcard/spaces-ui.xml') } catch { return [] }
  if (!output.includes('UI hierchary dumped to:')) return []
  const xml = adb('shell', 'cat', '/sdcard/spaces-ui.xml')
  return [...xml.matchAll(/<node\b[^>]+>/g)].map(([tag]) =>
    Object.fromEntries([...tag.matchAll(/([\w-]+)="([^"]*)"/g)].map((m) => [m[1], m[2].replace(/&amp;/g, '&').replace(/&quot;/g, '"')]))
  )
}
async function find(labels, timeout = 20000) {
  const end = Date.now() + timeout
  while (Date.now() < end) {
    const all = nodes()
    const permission = all.find(n=>n['resource-id']?.includes('permission_allow_button')&&n.clickable==='true')
    if (permission) {
      const b=permission.bounds.match(/\d+/g).map(Number)
      adb('shell','input','tap',String((b[0]+b[2])>>1),String((b[1]+b[3])>>1));await wait(300);continue
    }
    const matches = all.filter((n) => visible(n) && labels.some((label) => n.text === label || n['content-desc'] === label || n['resource-id'] === label))
    const found = matches.find((n) => n.class === 'android.widget.EditText') ?? matches.find((n) => n.clickable === 'true') ?? matches[0]
    if (found) return found
    await wait(300)
  }
  throw Error('Android control not found: ' + labels.join(' / '))
}
async function tap(...labels) {
  const node = await find(labels)
  const b = node.bounds.match(/\d+/g).map(Number)
  adb('shell', 'input', 'tap', String(Math.floor((b[0] + b[2]) / 2)), String(Math.floor((b[1] + b[3]) / 2)))
  await wait(200)
}
async function main() {
  assert.equal(adb('shell', 'getprop', 'sys.boot_completed').trim(), '1', 'start the isolated read-only emulator first')
  const fixture = await startFixture({ spaceBackend: process.env.SPACES_BACKEND })
  const backend = process.env.SPACES_BACKEND + '/v1/spaces/' + process.env.SPACES_ID
  const get = (tail) => fetch(backend + tail).then((r) => r.json())
  try {
    adb('reverse', 'tcp:8081', 'tcp:8093')
    adb('shell', 'settings', 'put', 'secure', 'show_ime_with_hard_keyboard', '1')
    try {
      adb('uninstall', 'com.kami.mobile')
    } catch {}
    adb('install', '-r', path.join(root, 'mobile/android/app/build/outputs/apk/debug/app-debug.apk'))
    adb('shell', 'pm', 'clear', 'com.kami.mobile')
    adb('shell', 'run-as', 'com.kami.mobile', 'mkdir', '-p', 'shared_prefs', 'files')
    execFileSync(
      adbPath,
      ['-s', serial, 'shell', 'run-as', 'com.kami.mobile', 'sh', '-c', "'cat > shared_prefs/com.kami.mobile_preferences.xml'"],
      { input: '<?xml version="1.0" encoding="utf-8"?><map><string name="debug_http_host">localhost:8081</string></map>', timeout: 10000 }
    )
    for (const [name, contents] of Object.entries({
      'controller-profile.json': JSON.stringify({server:fixture.origin.replace('127.0.0.1','10.0.2.2'),account:'desktop-fixture',autoConnect:true}),
      'ui-language.txt':'en',
    })) {
      execFileSync(adbPath, ['-s',serial,'shell','run-as','com.kami.mobile','sh','-c',"'cat > files/"+name+"'"],{input:contents,timeout:10000})
    }
    adb('shell', 'am', 'start', '-n', 'com.kami.mobile/.MainActivity')
    await wait(1500)
    for (let i = 0; i < 3; i++) {
      const permission = nodes().find((n) => n['resource-id']?.includes('permission_allow') && n.clickable === 'true')
      if (!permission) break
      const b = permission.bounds.match(/\d+/g).map(Number)
      adb('shell', 'input', 'tap', String((b[0] + b[2]) >> 1), String((b[1] + b[3]) >> 1))
      await wait(500)
    }
    adb('shell', 'am', 'force-stop', 'com.kami.mobile')
    adb('shell', 'am', 'start', '-n', 'com.kami.mobile/.MainActivity')
    await find(['Open chats','Open chat list','workspace-menu-button'],120000)
    await tap('Open chats','Open chat list','workspace-menu-button')
    console.log('Android: connected to isolated fixture')
    await tap('Ordinary application')
    await find(['Ordinary application'],30000)
    await find(['Three r187 · Dynamic module loaded · model ready'],45000)
    assert.ok(!nodes().some(n=>n.text==='Manage space'||n['content-desc']==='管理空间'))
    console.log('Android: Three.js canvas, module, model sidecar and texture loaded')
    for(let attempt=0;attempt<6;attempt++){
      if(nodes().some(n=>n.text==='Save count'&&visible(n)))break
      adb('shell','input','swipe','500','1600','500','700','400');await wait(250)
    }
    await tap('Save count')
    const deadline=Date.now()+10000
    while(Date.now()<deadline&&(await get('/data')).value.count!==1)await wait(200)
    assert.equal((await get('/data')).value.count,1)
    const output=path.join(root,'test-results/space-application/android');fs.mkdirSync(output,{recursive:true})
    fs.writeFileSync(path.join(output,'application.png'),execFileSync(adbPath,['-s',serial,'exec-out','screencap','-p']))
    fs.writeFileSync(path.join(output,'result.json'),JSON.stringify({checks:['native application directory opens','Three r187 / dynamic module / GLTF model / texture loaded','SDK data save persisted','management page absent']},null,2))
    console.log('Android native application passed: Three.js, relative resources and SDK data persistence')
  } catch (error) {
    fs.mkdirSync(path.join(root,'test-results/space-application/android'),{recursive:true})
    fs.writeFileSync(path.join(root,'test-results/space-application/android/error.png'),execFileSync(adbPath,['-s',serial,'exec-out','screencap','-p']))
    console.error(JSON.stringify(nodes().filter(n=>n.text||n['content-desc']),null,2).slice(0,18000))
    throw error
  } finally {
    adb('shell', 'am', 'force-stop', 'com.kami.mobile')
    await fixture.close()
  }
}
main().catch((e) => {
  console.error(e)
  process.exitCode = 1
})

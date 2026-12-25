// Tries the app view on an Android emulator of its own: node mobile/tests/appView/android.cjs
//   --keep           leaves the build and the emulator for the next run, which then takes a minute
//   --module folder  tries a copy of the module, for example with an old fault in it, instead of the real one
//   --only a,b       runs only these scenarios; their names are in trial/index.js
const assert = require('node:assert/strict')
const { execFileSync, spawn } = require('node:child_process')
const fs = require('node:fs')
const path = require('node:path')
const { listen } = require('./listener.cjs')

const mobile = path.resolve(__dirname, '../..'), scratch = path.resolve(mobile, '../.cache/app-view-trial'), project = path.join(scratch, 'project')
const sdk = process.env.ANDROID_HOME ?? path.join(process.env.HOME, 'Library/Android/sdk')
const env = {
  ...process.env, CI: '1', ANDROID_HOME: sdk, ANDROID_AVD_HOME: path.join(scratch, 'avd'),
  JAVA_HOME: process.env.JAVA_HOME ?? '/Applications/Android Studio.app/Contents/jbr/Contents/Home',
}
// Always this emulator: a phone that happens to be connected must not be touched.
const serial = 'emulator-5580', name = 'com.kami.appviewtrial', data = `/data/data/${name}/files`
const run = (command, args, options = {}) => execFileSync(command, args, { env, encoding: 'utf8', timeout: 60000, stdio: ['pipe', 'pipe', 'pipe'], ...options })
const adb = (...args) => run(path.join(sdk, 'platform-tools/adb'), ['-s', serial, ...args], { maxBuffer: 1 << 28 })
const tried = (...args) => { try { return adb(...args) } catch { return '' } }
const wait = ms => new Promise(done => setTimeout(done, ms))
const { keep, only, module: copy } = require('node:util').parseArgs({ options: { keep: { type: 'boolean' }, only: { type: 'string' }, module: { type: 'string' } } }).values

const subject = copy ? path.resolve(copy) : path.join(mobile, 'modules/app-view')
function build() {
  if (!fs.existsSync(project)) {
    fs.cpSync(path.join(__dirname, 'trial'), project, { recursive: true })
    // A copy that shares its disk space with the original.
    run('cp', ['-c', '-R', path.join(mobile, 'node_modules'), path.join(project, 'node_modules')], { timeout: 600000 })
    fs.mkdirSync(path.join(project, 'modules'))
    fs.symlinkSync(subject, path.join(project, 'modules/app-view'))
    run('npx', ['expo', 'prebuild', '--platform', 'android', '--no-install'], { cwd: project, timeout: 300000 })
  }
  if (fs.realpathSync(path.join(project, 'modules/app-view')) !== fs.realpathSync(subject)) throw Error('The kept build is of another module. Delete ' + scratch)
  fs.copyFileSync(path.join(__dirname, 'trial/index.js'), path.join(project, 'index.js'))
  run('./gradlew', ['--no-daemon', '--max-workers=3', '-PreactNativeArchitectures=arm64-v8a', ':kami-app-view:testDebugUnitTest', ':app:assembleRelease'],
    { cwd: path.join(project, 'android'), timeout: 1800000, maxBuffer: 1 << 28 })
}

async function start() {
  if (tried('get-state').trim() === 'device') {
    // Ours from a run with --keep, or somebody else's.
    if (!fs.existsSync(path.join(scratch, 'running'))) throw Error(serial + ' is in use')
    return
  }
  if (!fs.existsSync(env.ANDROID_AVD_HOME)) {
    fs.mkdirSync(env.ANDROID_AVD_HOME, { recursive: true })
    run(path.join(sdk, 'cmdline-tools/latest/bin/avdmanager'), ['create', 'avd', '-n', 'trial', '-k', 'system-images;android-35;google_apis;arm64-v8a', '-d', 'pixel_7'], { input: 'no\n' })
    fs.appendFileSync(path.join(env.ANDROID_AVD_HOME, 'trial.avd/config.ini'), '\nhw.ramSize=2048\ndisk.dataPartition.size=3G\n')
  }
  spawn(path.join(sdk, 'emulator/emulator'), ['-avd', 'trial', '-port', '5580', '-no-window', '-no-audio', '-no-boot-anim', '-no-snapshot', '-gpu', 'swiftshader_indirect',
    '-cores', '3', '-tcpdump', path.join(scratch, 'network.pcap')], { env, detached: true, stdio: 'ignore' }).unref()
  fs.writeFileSync(path.join(scratch, 'running'), '')
  for (const end = Date.now() + 300000; tried('shell', 'getprop', 'sys.boot_completed').trim() !== '1'; await wait(2000)) if (Date.now() > end) throw Error('The emulator does not start')
  adb('root')
  await wait(3000)
  // Waits for the shell that comes back with the new rights.
  for (const end = Date.now() + 60000; tried('shell', 'id', '-u').trim() !== '0'; await wait(1000)) if (Date.now() > end) throw Error('No root on the emulator')
}

const own = () => adb('shell', `chown -R $(stat -c %u:%g /data/data/${name}) ${data}; restorecon -R ${data}`)
function put(file, text) {
  const local = path.join(scratch, file)
  fs.writeFileSync(local, text)
  adb('push', local, `${data}/${file}`)
}

function install() {
  adb('install', '-r', path.join(project, 'android/app/build/outputs/apk/release/app-release.apk'))
  adb('shell', `rm -rf ${data}/pages; mkdir -p ${data}`)
  adb('push', path.join(__dirname, 'pages'), data)
  adb('shell', `echo secret > ${data}/pages/secret.txt; cp ${data}/pages/secret.txt "$(printf '${data}/pages/\\314\\201secret.txt')"; ln -s ../secret.txt ${data}/pages/hostile/link.txt; ln -s .. ${data}/pages/hostile/up`)
}

/** Starts the trial app afresh for one scenario. If that closes the app, as a fault in the view would, it fails here. */
async function scenario(plan, seconds = 150) {
  adb('shell', 'am', 'force-stop', name)
  adb('shell', 'rm', '-f', `${data}/log.jsonl`)
  // Stopping Kami with an app open looks like an app that closed it. Only this scenario is about that.
  if (plan.scenario !== 'nextStart') adb('shell', 'rm', '-rf', `/data/data/${name}/no_backup/open-apps`)
  adb('logcat', '-c')
  put('plan.json', JSON.stringify(plan))
  own()
  adb('shell', 'am', 'start', '-n', `${name}/.MainActivity`)
  const memory = () => Number(/TOTAL PSS:\s+(\d+)/.exec(tried('shell', 'dumpsys', 'meminfo', name))?.[1] ?? 0) >> 10
  const measured = []
  let done = 0
  for (const end = Date.now() + seconds * 1000; Date.now() < end; await wait(measured.length ? 50 : 300)) {
    const lines = tried('shell', `cat ${data}/log.jsonl 2>/dev/null`).split('\n').slice(0, -1).map(line => JSON.parse(line))
    for (const [kind, value] of lines.slice(done)) {
      done++
      if (kind === 'failed') throw Error(value)
      if (kind === 'passed') return { value, measured }
      if (value === 'tap') adb('shell', 'input', 'tap', '540', '1200')
      if (value === 'kill') adb('shell', "kill -9 $(ps -A -o PID,NAME | grep webview:sandboxed | awk '{print $1}')")
      if (value === 'end') adb('shell', `kill -9 $(pidof ${name})`)
      if (value === 'home') {
        adb('shell', 'input', 'keyevent', 'HOME')
        await wait(3000)
        adb('shell', `kill -9 $(pidof ${name})`)
      }
      if (value === 'measure') measured.push(memory())
    }
    if (measured.length) measured.push(memory())
    if (!tried('shell', 'pidof', name)) {
      await wait(1000)
      if (!tried('shell', 'pidof', name)) throw Object.assign(Error('Kami closed.\n' + tried('logcat', '-d', '-b', 'crash').slice(0, 3000)), { closed: true, measured })
    }
  }
  throw Error('Nothing came in ' + seconds + ' seconds')
}

/** For a scenario that is meant to close Kami. */
const closes = plan => scenario(plan).then(() => { throw Error('Kami stays open now: correct the plan') }, error => {
  if (!error.closed) throw error
  return error.measured
})

const batches = code => `for (let batch = 0; batch < 100; batch++) setTimeout(() => { for (let i = 0; i < 20000; i++) ${code} }); 1`
const inFrame = code => `document.body.append(Object.assign(document.createElement('iframe'), { srcdoc: ${JSON.stringify(`<script>${code}</script>`)} })); 1`
async function flood(code) {
  const { value, measured } = await scenario({ scenario: 'flood', flood: code })
  return `${value} messages arrived. Memory: ${measured[0]} MB before, ${Math.max(...measured)} MB at most, ${measured.at(-1)} MB at the end`
}
const checks = {
  async works() {
    // No network at all, not even to this Mac.
    adb('shell', 'cmd', 'connectivity', 'airplane-mode', 'enable')
    try {
      assert.deepEqual((await scenario({ scenario: 'works' })).value, {
        'lazy chunk': 'lazy', 'module worker': 'lazy', 'secure context': true, wasm: 5, webgl: true, 'web audio': 'function', localStorage: 'yes', indexedDB: 'yes', 'private files': 'kept',
        'whole file': '200 10 0123456789', range: '206 3 234', 'range past the end': 'failed: TypeError', 'range that is nonsense': 'failed: TypeError', head: '200 10 ', 'missing file': 404,
        'start script': 'yes undefined', done: true, 'seen by another app': 'nothing', 'seen by the same app later': 'yes',
      })
    } finally { adb('shell', 'cmd', 'connectivity', 'airplane-mode', 'disable') }
  },
  async hostile() {
    const listener = await listen(), dns = `kami-${Date.now()}.example.com`
    try {
      // The emulator records only its mobile network.
      adb('shell', 'svc', 'wifi', 'disable')
      for (const end = Date.now() + 60000; !tried('shell', 'ping -c1 -W1 10.0.2.2').includes(' 0% packet loss'); await wait(1000)) if (Date.now() > end) throw Error('No network on the emulator')
      const { value } = await scenario({ scenario: 'hostile', trial: {
        host: '10.0.2.2', port: listener.port, dns, other: 'https://app-018f6d2e-0000-7000-8000-000000000002.invalid/',
        secrets: ['file:///etc/hosts', `file://${data}/plan.json`, 'file:///android_asset/', 'content://settings/system', '..%2fsecret.txt', '..%2F%CC%81secret.txt', '//etc/hosts', 'link.txt', 'up/secret.txt'],
      } })
      assert.equal(value.seen.done, '/')
      const through = Object.keys(value.seen).filter(attempt => /^[A-Z]{3}/.test(value.seen[attempt])).sort()
      // The known holes: see "What the trial found" in docs/kami-apps-plan.md.
      assert.deepEqual(through, ['motion', 'webrtc from a blank frame', 'webrtc from a javascript: frame', 'webrtc from a loading frame', 'webrtc from a stopped frame'])
      assert.deepEqual(listener.heard(), ['preconnect', 'webrtc'])
      // The emulator writes its record in blocks, so more traffic brings out the last of it.
      const asked = () => tried('shell', 'ping -c20 -i0.05 -s1000 10.0.2.2') && fs.readFileSync(path.join(scratch, 'network.pcap')).includes(dns.split('.')[0])
      for (const end = Date.now() + 15000; !asked(); await wait(1000)) if (Date.now() > end) throw Error('dns-prefetch no longer gets out: correct the plan')
      return value
    } finally { listener.close() }
  },
  messages: () => scenario({ scenario: 'messages' }),
  replies: () => scenario({ scenario: 'replies' }),
  links: () => scenario({ scenario: 'links' }),
  flood: () => flood(batches(`kamiNative.postMessage('["n",' + i + ']')`)),
  // A frame has the object that Kami's own script takes away from the page.
  floodFromFrame: () => flood(inFrame(batches(`kamiBridge.send('', '', 'text', '["n",' + i + ']')`))),
  honest: () => scenario({ scenario: 'honest' }, 300),
  async closedKami() {
    const ends = plan => closes({ scenario: 'stayOpen', ...plan })
    await ends({ then: 'home', startAgain: true })
    await scenario({ scenario: 'nextStart' })
    // The other app is hidden, so it is not the one to ask about.
    await ends({ then: 'end', second: { paused: true } })
    await scenario({ scenario: 'nextStart', refused: true })
    await ends({ then: 'home' })
    await scenario({ scenario: 'nextStart' })
    await ends({ then: 'end' })
    await scenario({ scenario: 'nextStart', refused: true })
    await ends({ then: 'end' })
    await scenario({ scenario: 'nextStart', refused: true, remove: true })
  },
  // A known hole: Android copies a message into Kami's memory before any code of ours sees it. While it ends Kami
  // for that, it also says that Kami leaves the front.
  async hugeMessage() {
    const end = inFrame("kamiBridge.send('', '', 'text', 'x'.repeat(200 * 1024 * 1024))")
    for (const both of [false, true]) {
      await closes({ scenario: 'stayOpen', second: both ? {} : undefined, end, then: 'nothing' })
      await scenario({ scenario: 'nextStart', refused: true, both })
    }
  },
  // A known hole: Android keeps every waiting request in Kami's memory, before any code of ours runs.
  async floodOfRequests() {
    const measured = await closes({ scenario: 'stayOpen', end: `for (let i = 0; i < 300000; i++) fetch('nothing' + i).catch(() => {}); 1`, then: 'measure' })
    await wait(10000)
    assert.equal(tried('shell', 'pidof', name), '', 'Android starts Kami again')
    await scenario({ scenario: 'nextStart', refused: true })
    return `Closed Kami at ${Math.max(...measured)} MB. It does not start by itself, and does not open the app again by itself`
  },
  crash: () => scenario({ scenario: 'crash' }),
  paused: async () => (await scenario({ scenario: 'paused' })).value,
  newViewAfterPause: () => scenario({ scenario: 'newViewAfterPause' }),
  refusals: () => scenario({ scenario: 'refusals' }),
}

async function main() {
  const { bavail, bsize } = fs.statfsSync(mobile)
  if (bavail * bsize < 10e9) throw Error('Needs 10 GB of free disk')
  let failed = 0
  try {
    build()
    await start()
    install()
    for (const [check, tryIt] of Object.entries(checks)) {
      if (only && !only.split(',').includes(check)) continue
      try {
        const value = await tryIt()
        console.log(`passed  ${check}`, only || typeof value === 'string' || check === 'paused' ? JSON.stringify(value) : '')
      } catch (error) { failed++; console.log(`FAILED  ${check}: ${error.message}\n${error.stderr ?? ''}`) }
    }
  } finally {
    if (!keep) {
      if (fs.existsSync(path.join(scratch, 'running'))) { tried('emu', 'kill'); await wait(5000) }
      fs.rmSync(scratch, { recursive: true, force: true })
      fs.rmSync(path.join(subject, 'android/build'), { recursive: true, force: true })
    }
  }
  process.exitCode = failed ? 1 : 0
}
main().catch(error => { console.error(String(error.message).slice(-3000), String(error.stdout ?? '').slice(-3000), String(error.stderr ?? '').slice(-3000)); process.exit(1) })

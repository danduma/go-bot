const { test } = require('node:test')
const assert = require('node:assert/strict')
const { execFileSync, spawn } = require('node:child_process')
const { mkdtempSync, rmSync } = require('node:fs')
const { homedir, tmpdir } = require('node:os')
const path = require('node:path')
const { createInterface } = require('node:readline')
const { listen } = require('./appView/listener.cjs')

// The page and its files are plain WebKit and Foundation, so they run on a Mac without a simulator.
test('Apple app view serves an app from its folder and keeps a hostile page inside', { skip: process.platform !== 'darwin', timeout: 300000 }, async () => {
  const directory = mkdtempSync(path.join(tmpdir(), 'kami-app-view-tests-')), listener = await listen()
  let tests
  try {
    // WebKit keeps each program's data under the program's name. Two runs with one name share that folder,
    // and the first to finish deletes it under the other.
    const name = path.basename(directory), binary = path.join(directory, name)
    const platform = execFileSync('xcrun', ['--sdk', 'macosx', '--show-sdk-platform-path'], { encoding: 'utf8' }).trim()
    const frameworks = path.join(platform, 'Developer/Library/Frameworks')
    const libraries = path.join(platform, 'Developer/usr/lib')
    const privateFrameworks = path.join(platform, 'Developer/Library/PrivateFrameworks')
    const module = path.join(__dirname, '../modules/app-view/ios')
    execFileSync('xcrun', ['swiftc', '-swift-version', '5', '-parse-as-library', '-I', libraries, '-L', libraries,
      '-F', frameworks, '-Xlinker', '-rpath', '-Xlinker', frameworks, '-Xlinker', '-rpath', '-Xlinker', libraries,
      '-Xlinker', '-rpath', '-Xlinker', privateFrameworks,
      ...['AppFiles', 'AppAddress', 'AppFileHandler', 'AppPage', 'MessageAllowance', 'OpenApps'].map(name => path.join(module, name + '.swift')),
      path.join(__dirname, 'native/AppViewTests.swift'), '-o', binary], { timeout: 120000, stdio: 'pipe' })

    // Pages here stand for apps, and the listener for everything outside the phone.
    tests = spawn(binary, { stdio: ['pipe', 'pipe', 'pipe'], env: { ...process.env, KAMI_PAGES: path.join(__dirname, 'appView/pages'), KAMI_LISTENER: String(listener.port) } })
    const lines = [], heard = {}, ended = new Promise(done => tests.once('close', done))
    tests.stderr.on('data', data => lines.push(String(data)))
    const limit = setTimeout(() => { lines.push('Stopped after two minutes, in the last test that says "started" above.'); tests.kill('SIGKILL') }, 120000)
    for await (const line of createInterface({ input: tests.stdout })) {
      lines.push(line)
      if (!line.startsWith('Listener: ')) continue
      heard[line.slice(10)] = listener.heard()
      listener.forget()
      tests.stdin.write('\n')
    }
    clearTimeout(limit)
    const code = await ended, output = lines.join('\n')
    if (process.env.KAMI_APP_VIEW_LOG) console.log(output)
    assert.equal(code, 0, output)
    assert.match(output, /Stored data is kept per app and can be deleted/)
    assert.match(output, /All 21 tests passed/)
    assert.deepEqual(heard, { 'heard with WebRTC': ['webrtc'], 'heard in Lockdown Mode': [] })
  } finally {
    tests?.kill('SIGKILL')
    listener.close()
    rmSync(directory, { recursive: true, force: true })
    for (const kept of ['WebKit', 'Caches']) rmSync(path.join(homedir(), 'Library', kept, path.basename(directory)), { recursive: true, force: true })
  }
})

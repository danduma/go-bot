const { test } = require('node:test')
const assert = require('node:assert/strict')
const { execFileSync } = require('node:child_process')
const { mkdtempSync, rmSync } = require('node:fs')
const { homedir, tmpdir } = require('node:os')
const path = require('node:path')

// The page and its files are plain WebKit and Foundation, so they run on a Mac without a simulator.
test('Apple app view serves an app from its folder and keeps a hostile page inside', { skip: process.platform !== 'darwin', timeout: 180000 }, () => {
  const directory = mkdtempSync(path.join(tmpdir(), 'kami-app-view-'))
  try {
    const binary = path.join(directory, 'app-view-tests')
    const platform = execFileSync('xcrun', ['--sdk', 'macosx', '--show-sdk-platform-path'], { encoding: 'utf8' }).trim()
    const frameworks = path.join(platform, 'Developer/Library/Frameworks')
    const libraries = path.join(platform, 'Developer/usr/lib')
    const privateFrameworks = path.join(platform, 'Developer/Library/PrivateFrameworks')
    const module = path.join(__dirname, '../modules/app-view/ios')
    execFileSync('xcrun', ['swiftc', '-swift-version', '5', '-parse-as-library', '-I', libraries, '-L', libraries,
      '-F', frameworks, '-Xlinker', '-rpath', '-Xlinker', frameworks, '-Xlinker', '-rpath', '-Xlinker', libraries,
      '-Xlinker', '-rpath', '-Xlinker', privateFrameworks,
      ...['AppFiles', 'AppAddress', 'AppFileHandler', 'AppPage'].map(name => path.join(module, name + '.swift')),
      path.join(__dirname, 'native/AppViewTests.swift'), '-o', binary], { timeout: 120000, stdio: 'pipe' })
    const output = execFileSync(binary, { timeout: 60000, encoding: 'utf8' })
    assert.match(output, /Stored data is kept per app and can be deleted/)
    assert.match(output, /Executed 6 tests, with 0 failures/)
  } finally {
    rmSync(directory, { recursive: true, force: true })
    for (const kept of ['WebKit', 'Caches']) rmSync(path.join(homedir(), 'Library', kept, 'app-view-tests'), { recursive: true, force: true })
  }
})

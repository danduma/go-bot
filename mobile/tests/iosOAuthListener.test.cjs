const { test } = require('node:test')
const assert = require('node:assert/strict')
const { execFileSync } = require('node:child_process')
const { mkdtempSync, rmSync } = require('node:fs')
const { tmpdir } = require('node:os')
const path = require('node:path')

test('Apple native OAuth listener accepts IPv4/IPv6, releases its port and stays on loopback', { skip: process.platform !== 'darwin', timeout: 120000 }, () => {
  const directory = mkdtempSync(path.join(tmpdir(), 'kami-oauth-listener-'))
  try {
    const binary = path.join(directory, 'listener-tests')
    const platform = execFileSync('xcrun', ['--sdk', 'macosx', '--show-sdk-platform-path'], { encoding: 'utf8' }).trim()
    const frameworks = path.join(platform, 'Developer/Library/Frameworks')
    const libraries = path.join(platform, 'Developer/usr/lib')
    const privateFrameworks = path.join(platform, 'Developer/Library/PrivateFrameworks')
    execFileSync('xcrun', ['swiftc', '-swift-version', '5', '-I', libraries, '-L', libraries,
      '-F', frameworks, '-Xlinker', '-rpath', '-Xlinker', frameworks, '-Xlinker', '-rpath', '-Xlinker', libraries,
      '-Xlinker', '-rpath', '-Xlinker', privateFrameworks,
      path.join(__dirname, '../modules/oauth-loopback/ios/OAuthLoopbackListener.swift'),
      path.join(__dirname, 'native/OAuthLoopbackListenerTests.swift'), '-o', binary], { timeout: 60000, stdio: 'pipe' })
    const output = execFileSync(binary, { timeout: 30000, encoding: 'utf8' })
    assert.match(output, /Executed 3 tests, with 0 failures/)
  } finally {
    rmSync(directory, { recursive: true, force: true })
  }
})

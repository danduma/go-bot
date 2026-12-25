const assert = require('node:assert/strict')
const fs = require('node:fs')
const fsp = require('node:fs/promises')
const os = require('node:os')
const path = require('node:path')
const { chromium, _electron } = require('playwright')
const { startFixture } = require('./controller-fixture.cjs')
const { signIn } = require('./sign-in.cjs')

async function run() {
  const root = path.resolve(__dirname, '../..')
  const csp = fs.readFileSync(path.join(root, 'internal/controller/web.go'), 'utf8').match(/Set\("Content-Security-Policy", "([^"]+)"\)/)[1]
  const fixture = await startFixture({ webRoot: path.join(root, 'frontend/dist'), appBackend: process.env.APPS_BACKEND, csp })
  const origin = fixture.origin
  const native = process.env.APPS_NATIVE_DESKTOP === '1'
  const profile = await fsp.mkdtemp(path.join(os.tmpdir(), 'apps-browser-'))
  let app, browser, page
  try {
    if (native) {
      app = await _electron.launch({
        args: [path.join(root, 'desktop')],
        env: { ...process.env, KAMI_DESKTOP_USER_DATA: profile, KAMI_DESKTOP_CONTROLLER: origin }
      })
      page = await app.firstWindow()
    } else {
      const chrome = '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome'
      browser = await chromium.launch({ headless: true, ...(fs.existsSync(chrome) ? { executablePath: chrome } : {}) })
      page = await browser.newPage({ viewport: { width: 1280, height: 900 }, locale: 'en-US' })
      await page.goto(origin)
    }
    const errors = []
    page.on('pageerror', (error) => errors.push(error.message))
    page.on('console', (msg) => {
      if (msg.type() === 'error') console.error('browser:', msg.text())
    })
    if (native) {
      await page.evaluate(() => {
        localStorage.setItem('kami.desktop-language', 'en')
      })
      await page.reload()
    }
    await signIn(page)
    await page.getByRole('button', { name: 'Apps', exact: true }).click()
    await page.locator('.app-entry').filter({ hasText: 'Travel checklist' }).click()
    const frame = page.frameLocator('iframe.app-frame')
    await frame.getByRole('heading', { name: 'My checklist' }).waitFor()
    await frame.getByLabel('New item').fill('Passport')
    await frame.getByRole('button', { name: 'Add', exact: true }).click()
    await frame.getByRole('checkbox', { name: 'Passport' }).click()
    await frame.locator('input[type=checkbox]:checked').waitFor()
    await page.waitForFunction(async id => { const response = await fetch('/v1/apps/' + id + '/records/items'); return (await response.json()).records?.[0]?.value.done === true }, process.env.APPS_ID)
    const saved = await fetch(process.env.APPS_BACKEND + '/v1/apps/' + process.env.APPS_ID + '/records/items').then((r) => r.json())
    assert.equal(saved.records[0].value.done, true)
    await page.getByRole('button', { name: 'Apps', exact: true }).click()
    await page.locator('.app-entry').filter({ hasText: 'Travel checklist' }).click()
    assert.equal(await frame.getByRole('checkbox', { name: 'Passport' }).isChecked(), true)
    assert.equal(
      await frame.locator('body').evaluate(() => {
        try {
          return parent.document.body.innerHTML.length > 0
        } catch {
          return false
        }
      }),
      false,
      'frame cannot access main DOM'
    )
    const before = await fetch(process.env.APPS_BACKEND + '/v1/apps/' + process.env.APPS_ID + '/records/items').then((r) => r.json())
    await frame
      .locator('body')
      .evaluate(() => parent.postMessage({ channel: 'kami-app', id: 'forged', method: 'shell', args: { command: 'whoami' } }, '*'))
    if (!native) {
      await page.setViewportSize({ width: 390, height: 844 })
      await frame.getByRole('heading', { name: 'My checklist' }).waitFor()
      assert.ok(await frame.locator('body').evaluate(() => document.documentElement.scrollWidth <= window.innerWidth))
    }
    const output = path.join(root, 'test-results/apps')
    await fsp.mkdir(output, { recursive: true })
    await page.screenshot({ path: path.join(output, native ? 'desktop.png' : 'web.png'), fullPage: true })
    const after = await fetch(process.env.APPS_BACKEND + '/v1/apps/' + process.env.APPS_ID + '/records/items').then((r) => r.json())
    assert.deepEqual(after, before)
    assert.deepEqual(errors, [])
    console.log(
      (native ? 'Electron' : 'Browser') +
        ' passed: real React, save, check, reopen, opaque iframe, denied arbitrary action' +
        (!native ? ', narrow layout' : '')
    )
  } catch (error) {
    if (page) {
      console.log(
        'failure page:',
        page.url(),
        await page
          .locator('body')
          .innerText()
          .catch(() => '')
      )
      await page.screenshot({ path: path.join(root, 'test-results/apps/failure.png') }).catch(() => {})
    }
    throw error
  } finally {
    await browser?.close()
    await app?.close()
    await fixture.close()
    await fsp.rm(profile, { recursive: true, force: true })
  }
}
run().catch((error) => {
  console.error(error)
  process.exitCode = 1
})

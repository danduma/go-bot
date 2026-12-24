const assert = require('node:assert/strict')
const fs = require('node:fs')
const fsp = require('node:fs/promises')
const path = require('node:path')
const os = require('node:os')
const { chromium, _electron } = require('playwright')
const { startFixture } = require('./controller-fixture.cjs')

async function run() {
  const root = path.resolve(__dirname, '../..'), native = process.env.APPS_NATIVE_DESKTOP === '1'
  const output = path.join(root, 'test-results/show_app', native ? 'desktop' : 'web')
  await fsp.mkdir(output, { recursive: true })
  const id = process.env.APPS_ID, backend = process.env.APPS_BACKEND
  const csp = fs.readFileSync(path.join(root, 'internal/controller/web.go'), 'utf8').match(/Set\("Content-Security-Policy", "([^"]+)"\)/)[1]
  const fixture = await startFixture({ webRoot: path.join(root, 'frontend/dist'), appBackend: backend, appCard: id, csp })
  const profile = await fsp.mkdtemp(path.join(os.tmpdir(), 'app-card-'))
  let browser, app, page
  const checks = [], errors = []
  try {
    if (native) {
      app = await _electron.launch({ args: [path.join(root, 'desktop')], env: { ...process.env, KAMI_DESKTOP_USER_DATA: profile, KAMI_DESKTOP_CONTROLLER: fixture.origin } })
      page = await app.firstWindow(); page.setDefaultTimeout(15000)
    } else {
      browser = await chromium.launch({ headless: true, executablePath: '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome' })
      page = await browser.newPage({ viewport: { width: 390, height: 844 }, locale: 'en-US' })
      page.setDefaultTimeout(15000); await page.goto(fixture.origin)
    }
    page.on('pageerror', e => errors.push(e.message))
    if (native) { await page.evaluate(() => localStorage.setItem('kami.desktop-language', 'en')); await page.reload() }
    async function login() {
      const input = page.getByLabel('Account name', { exact: true })
      await input.fill('desktop-fixture'); await page.getByRole('button', { name: 'Open account', exact: true }).click()
      await page.locator('.chat-app-card').first().waitFor()
    }
    const count = () => fixture.records.filter(r => r.path.endsWith('/view')).length
    await login()
    const card = page.locator('.chat-app-card').first()
    const frame = card.frameLocator('iframe')
    await frame.getByRole('heading', { name: 'My checklist', includeHidden: true }).waitFor()
    assert.equal(await page.locator('.chat-app-card').count(), 2)
    assert.equal(count(), 1)
    assert.equal(await page.locator('.tool-card').filter({ hasText: 'Show app' }).count(), 0)
    const dimensions = await card.evaluate(node => {
      const preview = node.querySelector('.chat-app-preview'), outer = node.getBoundingClientRect(), inner = preview.getBoundingClientRect()
      return { width: node.clientWidth, height: node.clientHeight, radius: getComputedStyle(node).borderRadius, previewWidth: inner.width, insetLeft: inner.left - outer.left, insetTop: inner.top - outer.top, previewRadius: getComputedStyle(preview).borderRadius }
    })
    assert.ok(dimensions.width <= 304 && dimensions.width >= 280)
    assert.ok(Math.abs(dimensions.height - (dimensions.previewWidth * 5 / 8 + 64 + 16)) <= 1)
    assert.equal(dimensions.radius, '20px'); assert.equal(dimensions.previewRadius, '14px')
    assert.equal(dimensions.insetLeft, 8); assert.equal(dimensions.insetTop, 8)
    assert.equal(dimensions.width - dimensions.previewWidth, 16)
    checks.push('two historical cards use one cached App; 8px outer padding wraps the 8:5 preview, with 20px/14px corners; no extra tool tile')
    // Exercise the bridge directly: generated JS still cannot save from a preview.
    const denied = await frame.locator('body').evaluate(async () => {
      try { await window.kami.data.write({ items: [{ title: 'must not save' }] }); return 'saved' } catch (error) { return error.code }
    })
    assert.equal(denied, 'read_only')
    assert.equal(fixture.records.filter(r => r.method === 'PUT' && r.path.endsWith('/data')).length, 0)
    checks.push('preview refuses saves and reads business JSON from cache')
    await card.screenshot({ path: path.join(output, 'card.png') })
    await page.screenshot({ path: path.join(output, 'conversation.png') })
    await card.click()
    await page.locator('.app-content > .app-view iframe').waitFor()
    assert.equal(count(), 1)
    const full = page.frameLocator('.app-content > .app-view iframe')
    await full.getByLabel('New item').fill('Passport')
    await full.getByRole('button', { name: 'Add', exact: true }).click()
    await full.getByRole('checkbox', { name: 'Passport' }).waitFor()
    checks.push('card opens the existing App page without a second view request; full page remains writable')
    await page.getByRole('button', { name: 'Chats', exact: true }).click()
    await card.waitFor()
    await frame.getByRole('checkbox', { name: 'Passport', includeHidden: true }).waitFor()
    checks.push('saving in the App updates the same cached chat preview')
    await page.reload(); await card.waitFor()
    await frame.getByRole('checkbox', { name: 'Passport', includeHidden: true }).waitFor()
    assert.equal(count(), 1)
    checks.push('reloading the app restores IndexedDB cache without refetching repeated historical cards')
    // A new live show_app refreshes even when the App is cached.
    fixture.durable('assistant/message', { turn: 2, step: 1, message: { id: 'new-show', blocks: [{ id: 'live-show', type: 'tool', name: 'show_app', callId: 'live-show' }] } })
    fixture.durable('tool/result', { callId: 'live-show', status: 'succeeded', app: { id } })
    await page.waitForFunction(() => document.querySelectorAll('.chat-app-card').length === 3)
    await page.waitForTimeout(250)
    assert.equal(count(), 2)
    fixture.disconnect(); await page.waitForTimeout(800)
    assert.equal(count(), 2)
    checks.push('new live show_app refreshes once; reconnect does not repeat it')
    await card.click()
    await page.locator('.app-entry').first().waitFor({ state: 'attached' })
    if (!await page.locator('.app-entry').first().isVisible()) await page.locator('.app-catalog-back').click()
    await page.locator('.app-entry').first().click()
    await page.waitForTimeout(250)
    assert.equal(count(), 3)
    checks.push('selecting an App in its sidebar actively refreshes the cached view')
    // Keep the old page usable if a background refresh fails.
    fixture.failNextAppView()
    await page.locator('.app-entry').first().waitFor({ state: 'attached' })
    if (!await page.locator('.app-entry').first().isVisible()) await page.locator('.app-catalog-back').click()
    await page.locator('.app-entry').first().click()
    await full.getByRole('heading', { name: 'My checklist' }).waitFor()
    for (let attempt = 0; fixture.failedAppViewCount < 1; attempt++) { assert.ok(attempt < 100); await page.waitForTimeout(20) }
    assert.equal(count(), 4)
    if (!await page.locator('.app-entry').first().isVisible()) await page.locator('.app-catalog-back').click()
    await page.locator('.app-entry').first().click()
    await page.waitForTimeout(200)
    assert.equal(count(), 5)
    checks.push('verified failed refresh retains the cached page; retry then succeeds')
    assert.deepEqual(errors, [])
    await fsp.writeFile(path.join(output, 'result.json'), JSON.stringify({ native, dimensions, checks, errors, viewRequests: count(), paidModelRequests: 0 }, null, 2))
    console.log(JSON.stringify({ native, checks, errors }))
  } finally {
    await app?.close(); await browser?.close(); await fixture.close(); await fsp.rm(profile, { recursive: true, force: true })
  }
}
run().catch(error => { console.error(error); process.exitCode = 1 })

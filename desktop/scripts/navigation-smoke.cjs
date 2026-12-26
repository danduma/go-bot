const assert = require('node:assert/strict')
const fs = require('node:fs/promises')
const os = require('node:os')
const path = require('node:path')
const { chromium, _electron } = require('playwright')
const { startNavigationFixture } = require('./navigation-fixture.cjs')
const { signIn } = require('./sign-in.cjs')
async function run() {
  const root = path.resolve(__dirname, '../..'), out = path.join(root, 'test-results/navigation-redesign')
  await fs.mkdir(out, { recursive: true })
  const fixture = await startNavigationFixture(), profile = await fs.mkdtemp(path.join(os.tmpdir(), 'navigation-'))
  let browser, app, page
  const native = process.env.NAVIGATION_NATIVE_DESKTOP === '1', mode = native ? 'desktop' : 'web', errors = [], checks = []
  try {
    if (native) {
      app = await _electron.launch({ args: [path.join(root, 'desktop')], env: { ...process.env, KAMI_DESKTOP_USER_DATA: profile, KAMI_DESKTOP_CONTROLLER: fixture.origin } })
      page = await app.firstWindow()
    } else {
      browser = await chromium.launch({ headless: true, executablePath: '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome' })
      page = await browser.newPage({ viewport: { width: 1280, height: 900 }, locale: 'en-US' })
      await page.goto(fixture.origin)
    }
    if (native) { await page.evaluate(() => localStorage.setItem('kami.desktop-language','en')); await page.reload(); await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].setSize(1280,900)) }
    page.setDefaultTimeout(15000)
    console.log(mode, 'opened connection screen')
    page.on('pageerror', error => errors.push(error.message))
    await signIn(page, 'marlo')
    console.log(mode, 'connected')
    await page.getByRole('button', { name: 'Apps', exact: true }).click()
    console.log(mode, 'opened Apps')
    await page.getByRole('heading', { name: 'A place for your everyday things' }).waitFor()
    assert.equal(await page.locator('.sidebar-slot').isVisible(), false)
    const catalog = await page.locator('.apps-catalog').boundingBox()
    assert.equal(Math.round(catalog.x), 64)
    checks.push('Apps navigation replaces the conversation list with a dedicated catalog')
    await page.screenshot({ path: path.join(out, mode + '-apps-empty.png') })
    await page.locator('.app-entry').filter({ hasText: 'Family Dashboard' }).click()
    await page.frameLocator('iframe.app-frame').getByRole('heading', { name: 'Family Dashboard' }).waitFor()
    await page.screenshot({ path: path.join(out, mode + '-apps-selected.png') })
    await page.locator('.app-entry').filter({ hasText: 'Chess Training' }).click()
    await page.frameLocator('iframe.app-frame').getByRole('heading', { name: 'Chess Training' }).waitFor()
    assert.equal(await page.locator('.app-entry[aria-current]').innerText(), 'Chess Training')
    assert.equal(new URL(page.url()).pathname, '/apps/' + fixture.apps[1].id)
    await page.reload()
    await page.frameLocator('iframe.app-frame').getByRole('heading', { name: 'Chess Training' }).waitFor()
    assert.equal(await page.getByLabel('Account name', { exact: true }).count(), 0)
    checks.push('Switching apps updates selected navigation, title, iframe and route')
    for (const [type, icon] of [['travel', 'map'], ['unknown-category', 'layers-2'], ['game', 'chess-knight']]) {
      fixture.apps[1].type = type
      await page.getByRole('button', { name: 'Reload', exact: true }).click()
      await page.locator('.app-entry[aria-current] svg.lucide-' + icon).waitFor()
    }
    checks.push('Business type determines the icon independently of the title, with an unknown-type fallback')
    await page.getByLabel('Search apps', { exact: true }).fill('Scotland')
    assert.equal(await page.locator('.app-entry').count(), 1)
    await page.getByLabel('Search apps', { exact: true }).fill('no-match-983')
    await page.getByText('No matching apps.', { exact: true }).waitFor()
    await page.getByLabel('Search apps', { exact: true }).fill('')
    await page.locator('.app-entry').nth(20).waitFor()
    assert.deepEqual(await page.locator('.app-entry').allInnerTexts(), fixture.apps.map(row => row.title))
    checks.push('Catalog search and empty state work, and clearing the search lists every app')
    await page.getByRole('button', { name: 'App actions', exact: true }).click()
    await page.getByRole('button', { name: 'Pin', exact: true }).click()
    await page.locator('.app-entry[aria-current]').getByLabel('Pinned', { exact: true }).waitFor()
    assert.equal(fixture.apps[1].pinned, true)
    checks.push('App actions remain functional in the compact overflow menu')
    const speak = async (id, settings) => {
      await page.getByRole('button', { name: settings, exact: true }).click(); await page.locator('.settings-nav button:has(.lucide-languages)').click()
      await page.locator('.language-settings select').selectOption(id); await page.waitForFunction(id => document.documentElement.lang === id, id)
    }
    await speak('zh-CN', 'Settings'); await page.locator('.settings-back').click()
    await page.getByRole('heading', { name: '应用', exact: true }).waitFor()
    assert.equal(await page.locator('.app-entry[aria-current]').innerText(), 'Chess Training')
    await page.screenshot({ path: path.join(out, mode + '-apps-zh.png') })
    checks.push('Chinese interface labels preserve original App names')
    await speak('en', '设置')
    for (const name of ['Web search', 'Design your Kami', 'Models']) {
      await page.locator('.settings-nav').getByRole('button', { name, exact: true }).press('Enter')
      await page.locator('.settings-nav [aria-current]').filter({ hasText: name }).waitFor()
      assert.equal(await page.evaluate(() => document.activeElement.textContent.trim()), name)
    }
    checks.push('A settings tab keeps the keyboard focus')
    await page.getByRole('button', { name: 'Apps', exact: true }).click()
    await page.locator('.app-entry').filter({ hasText: 'Chess Training' }).click()
    if (!native) {
      await page.setViewportSize({ width: 390, height: 844 })
      await page.getByRole('button', { name: 'Back', exact: true }).click()
      await page.locator('.app-entry').filter({ hasText: 'Family Dashboard' }).click()
      await page.frameLocator('iframe.app-frame').getByRole('heading', { name: 'Family Dashboard' }).waitFor()
      for (const width of [390, 320]) {
        await page.setViewportSize({ width, height: 844 })
        assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), width)
      }
      await page.setViewportSize({ width: 390, height: 844 })
      await page.screenshot({ path: path.join(out, 'web-narrow-space.png') })
      checks.push('Narrow Web switches between catalog and content without overflow')
    }
    assert.deepEqual(errors, [])
    await fs.writeFile(path.join(out, mode + '-checks.json'), JSON.stringify({ checks, errors, catalog, realNativeWindow: native }, null, 2))
    console.log(mode, checks)
  } catch (error) { await page?.screenshot({path:path.join(out,mode+'-failure.png')}).catch(()=>{}); throw error } finally { await app?.close(); await browser?.close(); await fixture.close(); await fs.rm(profile, { recursive: true, force: true }) }
}
run().catch(error => { console.error(error); process.exitCode = 1 })

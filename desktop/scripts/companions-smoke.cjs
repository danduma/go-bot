const assert = require('node:assert/strict')
const fs = require('node:fs/promises')
const os = require('node:os')
const path = require('node:path')
const { chromium, _electron } = require('playwright')
const { startNavigationFixture } = require('./navigation-fixture.cjs')

async function run() {
  const root = path.resolve(__dirname, '../..')
  const out = path.join(root, 'test-results/companions')
  await fs.mkdir(out, { recursive: true })
  const fixture = await startNavigationFixture()
  const profile = await fs.mkdtemp(path.join(os.tmpdir(), 'companions-'))
  const native = process.env.COMPANION_NATIVE_DESKTOP === '1'
  const mode = native ? 'desktop' : 'web'
  const errors = [], writes = [], checks = []
  let browser, app, page
  try {
    if (native) {
      app = await _electron.launch({ args: [path.join(root, 'desktop')], env: { ...process.env, GOBOT_DESKTOP_USER_DATA: profile, GOBOT_DESKTOP_CONTROLLER: fixture.origin } })
      page = await app.firstWindow()
      await page.evaluate(() => localStorage.setItem('go-bot.desktop-language', 'en'))
      await page.reload()
      await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].setSize(1280, 1000))
    } else {
      browser = await chromium.launch({ headless: true, channel: 'chrome' })
      page = await browser.newPage({ viewport: { width: 1280, height: 1000 }, locale: 'en-US' })
      await page.goto(fixture.origin)
    }
    page.setDefaultTimeout(15000)
    page.on('pageerror', error => errors.push(error.message))
    page.on('request', request => {
      if (request.url().includes('/v1/') && ['POST', 'PATCH', 'PUT', 'DELETE'].includes(request.method())) writes.push(request.url())
    })
    await page.locator('.companion-image[data-companion-id="headphone-fluff"]').first().waitFor()
    checks.push('Third supplied character is the initial default')
    async function login() {
      await page.getByLabel('Account name', { exact: true }).fill('marlo')
      await page.getByRole('button', { name: 'Open account', exact: true }).click()
      await page.getByRole('button', { name: 'Settings', exact: true }).waitFor()
    }
    await login()
    await page.getByRole('button', { name: 'Settings', exact: true }).click()
    await page.getByRole('button', { name: 'Companion', exact: true }).click()
    assert.equal(await page.locator('.companion-option').count(), 8)
    const before = writes.length
    const ids = ['curly-chick', 'orange-cat', 'headphone-fluff', 'ronin-mouse', 'mushroom-dog', 'fan-capybara', 'ivory-robot', 'yellow-robot']
    const states = [['original', 'Original'], ['thinking', 'Thinking'], ['working', 'Working'], ['daydreaming', 'Daydreaming']]
    for (const id of ids) {
      await page.locator('.companion-option').filter({ has: page.locator(`[data-companion-id="${id}"]`) }).click()
      for (const [state, name] of states) {
        await page.locator('.companion-state-options').getByRole('button', { name, exact: true }).click()
        await page.waitForFunction(({ id, state }) => {
          const image = document.querySelector('.companion-preview-image')
          return image?.dataset.companionId === id && image.dataset.companionState === state && image.complete && image.naturalWidth === 512 && new URL(image.src).pathname.split('/').pop().startsWith(state)
        }, { id, state })
      }
    }
    assert.equal(writes.length, before, 'Choosing characters and previewing states makes no backend writes')
    checks.push('All eight choices and all 32 real state images render without fallback or backend writes')
    await page.locator('.companion-option').filter({ has: page.locator('[data-companion-id="headphone-fluff"]') }).click()
    await page.locator('.companion-state-options').getByRole('button', { name: 'Working', exact: true }).click()
    await page.waitForFunction(() => document.querySelector('.companion-state-options button[aria-pressed="true"]')?.textContent === 'Working' && document.querySelector('.companion-preview-image')?.dataset.companionState === 'working')
    await page.locator('.model-settings-panel').evaluate(panel => { panel.scrollTop = 0 })
    await page.screenshot({ path: path.join(out, mode + '-settings.png'), animations: 'disabled' })
    await page.locator('.model-settings .language-picker select').selectOption('zh-CN')
    await page.getByRole('heading', { name: '虚拟形象', exact: true }).waitFor()
    await page.getByRole('button', { name: '工作中', exact: true }).waitFor()
    if (!native) await page.setViewportSize({ width: 390, height: 844 })
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))))
    assert(await page.evaluate(() => document.documentElement.scrollWidth === innerWidth))
    assert.equal(await page.locator('main.workspace[hidden]').evaluate(element => getComputedStyle(element).display), 'none')
    await page.locator('.model-settings-panel').evaluate(panel => { panel.scrollTop = 0 })
    await page.screenshot({ path: path.join(out, mode + '-settings-zh.png'), animations: 'disabled' })
    await page.locator('.model-settings').getByRole('button', { name: '切换为深色主题', exact: true }).click()
    await page.screenshot({ path: path.join(out, mode + '-settings-dark.png'), animations: 'disabled' })
    await page.locator('.model-settings').getByRole('button', { name: '切换为浅色主题', exact: true }).click()
    checks.push('Localized selector, state names and narrow layout work')
    if (!native) await page.setViewportSize({ width: 1280, height: 1000 })
    await page.locator('.model-settings .language-picker select').selectOption('en')
    await page.locator('.companion-option').filter({ has: page.locator('[data-companion-id="orange-cat"]') }).click()
    assert.equal(await page.evaluate(() => localStorage.getItem('go-bot.companion')), 'orange-cat')
    await page.reload()
    await page.locator('.companion-image[data-companion-id="orange-cat"]').first().waitFor()
    await page.getByRole('button', { name: 'Back to chats', exact: true }).click()
    await page.locator('.assistant-identity .companion-image').first().waitFor()
    assert(await page.locator('.assistant-identity .companion-image').evaluateAll(images => images.every(image => image.dataset.companionId === 'orange-cat' && image.dataset.companionState === 'original')))
    assert.equal(await page.locator('.rail-avatar .companion-image').getAttribute('data-companion-id'), 'headphone-fluff', 'Default user avatar stays separate from the selected Assistant character')
    checks.push('Local choice survives reload; conversation Assistant avatars use the original pose')
    await page.evaluate(() => localStorage.setItem('go-bot.companion', 'invalid-saved-choice'))
    await page.reload()
    await page.locator('.companion-image[data-companion-id="headphone-fluff"]').first().waitFor()
    checks.push('Invalid saved choice falls back to the default')
    assert.deepEqual(errors, [])
    await fs.writeFile(path.join(out, mode + '-checks.json'), JSON.stringify({ checks, errors, mode }, null, 2))
    console.log(mode, checks)
  } catch (error) {
    await page?.screenshot({ path: path.join(out, mode + '-failure.png') }).catch(() => {})
    throw error
  } finally {
    await app?.close(); await browser?.close(); await fixture.close()
    await fs.rm(profile, { recursive: true, force: true })
  }
}
run().catch(error => { console.error(error); process.exitCode = 1 })

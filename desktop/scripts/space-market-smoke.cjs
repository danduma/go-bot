// Actual Host Space APIs and a deterministic package; chat/account setup is fixture-only.
const assert = require('node:assert/strict')
const fs = require('node:fs/promises')
const path = require('node:path')
const os = require('node:os')
const {chromium, _electron} = require('playwright')
const {startFixture} = require('./controller-fixture.cjs')

async function run() {
  const root = path.resolve(__dirname, '../..'), native = process.env.SPACES_NATIVE_DESKTOP === '1'
  const csp = (await fs.readFile(path.join(root, 'internal/controller/web.go'), 'utf8')).match(/Set\("Content-Security-Policy", "([^"]+)"\)/)[1]
  const fixture = await startFixture({webRoot: path.join(root, 'frontend/dist'), spaceBackend: process.env.SPACES_BACKEND, csp})
  const profile = await fs.mkdtemp(path.join(os.tmpdir(), 'space-market-')), output = path.join(root, 'test-results/space-market', native ? 'desktop' : 'web')
  await fs.mkdir(output, {recursive: true})
  let browser, app, page
  const errors = []
  try {
    if (native) { app = await _electron.launch({args: [path.join(root, 'desktop')], env: {...process.env, GOBOT_DESKTOP_USER_DATA: profile, GOBOT_DESKTOP_CONTROLLER: fixture.origin}}); page = await app.firstWindow() }
    else { browser = await chromium.launch({channel:'chrome',headless:true}); page = await browser.newPage({viewport:{width:1440,height:1000}}); await page.goto(fixture.origin) }
    page.setDefaultTimeout(30000); page.on('pageerror', error => errors.push(error.message))
    await page.locator('.language-picker select').selectOption('en')
    await page.getByLabel('Account name', {exact:true}).fill('desktop-fixture')
    await page.getByRole('button', {name:'Open account',exact:true}).click()
    await page.getByRole('button', {name:'Spaces',exact:true}).click()
    await page.getByRole('button', {name:'Space market',exact:true}).click()
    const card = page.locator('.space-market-card').first()
    await card.waitFor()
    await card.locator('img').evaluate(img => img.complete && img.naturalWidth ? undefined : new Promise((resolve,reject) => {img.onload=resolve;img.onerror=reject}))
    await page.screenshot({path:path.join(output,'market.png'),fullPage:true})
    await page.getByLabel('Search the Space market').fill('does-not-exist')
    await page.getByText('No matching spaces.', {exact:true}).waitFor()
    await page.getByLabel('Search the Space market').fill('')
    await card.locator('.space-market-card-main').click()
    await page.getByText('Download size', {exact:true}).waitFor()
    await page.screenshot({path:path.join(output,'detail.png'),fullPage:true})
    await page.getByRole('button', {name:'Install',exact:true}).click()
    await page.getByRole('button', {name:'Installed',exact:true}).waitFor()
    assert.equal(await page.getByRole('button', {name:'Installed',exact:true}).isDisabled(), true)
    assert.equal(await page.getByRole('button', {name:'Open',exact:true}).count(), 0)
    await page.getByRole('button', {name:'My spaces',exact:true}).click()
    await page.locator('.space-entry').filter({hasText:'Trip planner'}).waitFor()
    await page.locator('.space-entry').filter({hasText:'Trip planner'}).click()
    const frame = page.frameLocator('.space-content > .space-view iframe')
    await frame.getByText('Your own little space', {exact:true}).waitFor()
    await frame.getByLabel('Destination', {exact:true}).fill('Osaka')
    await frame.getByLabel('Place to visit', {exact:true}).fill('A riverside walk')
    await frame.getByRole('button', {name:'Add a place',exact:false}).click()
    await frame.getByText('Saved to your space', {exact:true}).waitFor()
    await page.screenshot({path:path.join(output,'installed-app.png'),fullPage:true})
    // Reload the full client: app assets and private JSON must both survive.
    await page.reload()
    const destination = page.frameLocator('.space-content > .space-view iframe').getByLabel('Destination', {exact:true})
    await destination.waitFor()
    await page.frameLocator('.space-content > .space-view iframe').getByText('Your own little space', {exact:true}).waitFor()
    assert.equal(await destination.inputValue(), 'Osaka')
    assert.equal(await page.getByLabel('Account name', {exact:true}).count(), 0)
    if (!native) {
      for (const width of [1024,768,390,320]) {
        await page.setViewportSize({width,height:900})
        if (await page.getByRole('button', {name:'Back',exact:true}).isVisible()) await page.getByRole('button', {name:'Back',exact:true}).click()
        await page.getByRole('button', {name:'Space market',exact:true}).click()
        await page.locator('.space-market-card').first().waitFor()
        assert.equal(await page.getByRole('button', {name:'Installed',exact:true}).isDisabled(), true)
        assert.equal(await page.locator('.space-market').evaluate(el => el.scrollWidth <= el.clientWidth + 1), true)
        await page.screenshot({path:path.join(output,`market-${width}.png`),fullPage:true})
        if (await page.getByRole('button', {name:'Back',exact:true}).isVisible()) await page.getByRole('button', {name:'Back',exact:true}).click()
        await page.getByRole('button', {name:'My spaces',exact:true}).click()
      }
    }
    assert.deepEqual(errors, [])
    console.log(JSON.stringify({checks:['complete package downloaded and installed through actual Host APIs','passive Installed state; normal Space list entry','source and published app are separate','SDK data survives reload','responsive market and details'],output,native}))
  } catch (error) {
    if (page) { await page.screenshot({path:path.join(output,'failure.png'),fullPage:true}).catch(() => {}); console.error(await page.locator('body').innerText().catch(() => '')) }
    throw error
  } finally {
    await app?.close(); await browser?.close(); await fixture.close(); await fs.rm(profile,{recursive:true,force:true})
  }
}
run().catch(error => {console.error(error);process.exitCode=1})

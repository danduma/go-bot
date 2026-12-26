// Kami's look, morphing, and the studio that changes both.
const assert = require('node:assert/strict')
const fs = require('node:fs/promises')
const path = require('node:path')
const { chromium } = require('playwright')
const { startFixture } = require('./controller-fixture.cjs')
const { signIn } = require('./sign-in.cjs')

async function run() {
  const root = path.resolve(__dirname, '../..')
  const out = path.join(root, 'test-results/bots')
  await fs.mkdir(out, { recursive: true })
  const fixture = await startFixture({ webRoot: path.join(root, 'frontend/dist') })
  const browser = await chromium.launch({ headless: true, channel: 'chrome' })
  const page = await browser.newPage({ viewport: { width: 1280, height: 1000 }, locale: 'en-US' })
  const errors = [], shot = name => page.screenshot({ path: path.join(out, name + '.png') })
  try {
    page.setDefaultTimeout(15000); page.on('pageerror', error => errors.push(error.message))
    await page.goto(fixture.origin)
    await page.locator('.account-kami [data-look="bit:square.dot.sort.amethyst"]').waitFor()
    await signIn(page)
    await page.locator('.rail-brand .bit-icon').waitFor(); await page.waitForTimeout(400); await shot('chat')
    await page.goto(fixture.origin + '/settings/companion')
    const preview = page.locator('.kami-stage-bit'), outline = () => preview.locator('path').evaluateAll(paths => paths.map(path => path.getAttribute('d')).find(d => d.length > 1000))
    await preview.waitFor(); assert.equal(await page.locator('.look-shapes button').count(), 33); assert.equal(await page.locator('.look-colours button').count(), 12)
    await page.waitForTimeout(400); await shot('settings')

    // Shape to shape: every sampled outline on the way is a new one, then it settles.
    const square = await outline()
    await page.evaluate(() => {
      const node = document.querySelector('.kami-stage-bit'), seen = window.outlines = []
      new MutationObserver(() => { const d = [...node.querySelectorAll('path')].map(path => path.getAttribute('d')).find(d => d.length > 1000); if (seen.at(-1) !== d) seen.push(d) }).observe(node, { subtree: true, attributes: true })
    })
    await page.getByRole('button', { name: 'Star', exact: true }).click()
    await page.waitForTimeout(180); await shot('morph-1'); await page.waitForTimeout(900)
    const steps = await page.evaluate(() => window.outlines), star = await outline()
    assert.ok(steps.length >= 6, 'the outline flows through ' + steps.length + ' steps'); assert.notEqual(star, square)
    await page.waitForTimeout(300); assert.equal(await outline(), star, 'the new shape settles')
    await page.getByRole('button', { name: 'Rose', exact: true }).click()
    assert.equal(JSON.parse(await page.evaluate(() => localStorage.getItem('kami.chief'))).look, 'bit:star.dot.sort.rose')
    await page.reload(); await page.locator('.rail-brand [data-look="bit:star.dot.sort.rose"]').waitFor()

    // The rest of the studio: antenna, signature move and a surprise.
    const chosen = () => page.evaluate(() => JSON.parse(localStorage.getItem('kami.chief')).look)
    await page.getByRole('button', { name: 'Ring', exact: true }).click(); await page.getByRole('button', { name: 'Orbiting', exact: true }).click()
    assert.equal(await chosen(), 'bit:star.ring.orbit.rose'); assert.equal(await page.getByRole('button', { name: 'Working', exact: true }).getAttribute('aria-pressed'), 'true', 'a new move is shown at once')
    await page.waitForTimeout(1200); await shot('settings-move')
    await page.getByRole('button', { name: 'Surprise me', exact: true }).click(); assert.doesNotMatch(await chosen(), /^bit:star|rose$/)
    await page.getByRole('button', { name: 'Idle', exact: true }).click()

    // While it works it turns into other shapes, and it comes back.
    await page.getByRole('button', { name: 'Reset to default', exact: true }).click()
    await page.getByRole('button', { name: 'Working', exact: true }).click(); await page.waitForTimeout(4200)
    assert.notEqual(await outline(), square, 'another shape while working'); await shot('working-shape')
    await page.getByRole('button', { name: 'Idle', exact: true }).click(); await page.waitForTimeout(1200)
    assert.equal(await outline(), square, 'its own shape at rest')
    await page.getByLabel('Morph into other shapes while working').uncheck()
    await page.getByRole('button', { name: 'Working', exact: true }).click(); await page.waitForTimeout(3800)
    assert.equal(await outline(), square, 'no morphing when it is turned off')
    await page.evaluate(() => { document.documentElement.dataset.theme = 'dark' }); await page.waitForTimeout(700); await shot('settings-dark')
    await page.evaluate(() => { document.documentElement.dataset.theme = 'light' })
    await page.setViewportSize({ width: 390, height: 844 }); await page.waitForTimeout(200); await shot('settings-narrow')
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
    await page.setViewportSize({ width: 1400, height: 900 })

    // Its name is the account's: everywhere in the app at once, and on a device that knows nothing.
    const field = page.getByRole('textbox', { name: 'Name', exact: true })
    await field.fill('  Luna '); await field.press('Enter')
    await page.locator('.chat-row, .chat-link').filter({ hasText: 'Luna' }).first().waitFor({ state: 'attached' })
    await page.getByRole('button', { name: 'Coral', exact: true }).click()
    await page.waitForFunction(() => !localStorage.getItem('kami.chief').includes('unsent')); await shot('settings-named')
    assert.equal(fixture.assistant.name, 'Luna'); assert.equal(fixture.assistant.look, 'bit:square.dot.sort.coral'); assert.equal(fixture.assistant.shifts, false)
    await page.evaluate(() => localStorage.setItem('kami.chief', 'damaged')); await page.goto(fixture.origin)
    await page.locator('.rail-brand [data-look="bit:square.dot.sort.coral"]').waitFor()
    await page.locator('.workspace-header').getByText('Luna', { exact: true }).first().waitFor(); await page.locator('.assistant-message[aria-label="Luna"]').first().waitFor(); assert.equal(await page.locator('.message .bit-icon').count(), 0, 'messages carry no picture'); await page.waitForTimeout(700); await shot('chat-named')

    assert.deepEqual(errors, []); console.log('Bot looks and morphing work.')
  } catch (error) { await shot('failure').catch(() => {}); throw error }
  finally { await browser.close(); await fixture.close(); }
}
run().catch(error => { console.error(error); process.exitCode = 1 })

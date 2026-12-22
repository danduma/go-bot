// Updates an installed public Space whose page is cached, with a scripted market.
const assert = require('node:assert/strict')
const fs = require('node:fs/promises')
const path = require('node:path')
const { chromium } = require('playwright')
const { startFixture } = require('./controller-fixture.cjs')

async function run() {
  const root = path.resolve(__dirname, '../..'), output = path.join(root, '.local/space-update')
  await fs.mkdir(output, { recursive: true })
  const fixture = await startFixture({ webRoot: path.join(root, 'frontend/dist') })
  const browser = await chromium.launch({ executablePath: process.env.CHROME_PATH || '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome', headless: true })
  try {
    const page = await browser.newPage({ viewport: { width: 1300, height: 900 }, locale: 'en-US' })
    const errors = [], updates = []; page.on('pageerror', error => errors.push(error.message)); page.setDefaultTimeout(12000)
    let installed = 'one', operation
    const space = { id: 'space-one', title: 'Trip planner', type: 'travel', projectPath: '/workspaces/spaces/space-one', published: true, pinned: false, updatedAt: '2026-12-01T00:00:00Z' }
    const market = () => ({
      catalog: [{ id: 'trip', name: { en: 'Trip planner' }, summary: { en: 'Your itinerary' }, description: { en: 'Plan a trip.' }, maintainer: 'Go Bot', license: 'MIT', sourceUrl: 'https://example.com', packageId: 'two', packageUrl: '', size: 2048, screenshots: [] }],
      installations: { trip: { spaceId: space.id, catalogUrl: '', packageId: installed, packageUrl: '', installedAt: '' } }, operations: operation ? { trip: operation } : {},
    })
    await page.route('**/v1/spaces**', route => {
      const { pathname } = new URL(route.request().url())
      if (pathname.endsWith('/market')) return route.fulfill({ json: market() })
      if (pathname.endsWith('/trip/update')) {
        updates.push(route.request().postDataJSON()); operation = { state: 'downloading', received: 1024, total: 2048 }
        return route.fulfill({ status: 202, json: market() })
      }
      if (pathname.endsWith('/view')) return route.fulfill({ json: { space, html: '<p>Version ' + installed + '</p>', data: { value: {}, updatedAt: '' }, state: {} } })
      if (pathname === '/v1/spaces') return route.fulfill({ json: [space] })
      return route.fulfill({ json: {} })
    })
    await page.goto(fixture.origin)
    await page.getByLabel('Account name', { exact: true }).fill('desktop-fixture')
    await page.getByRole('button', { name: 'Open account', exact: true }).click()
    await page.getByRole('button', { name: 'Spaces', exact: true }).click()
    const app = page.frameLocator('.space-content > .space-view iframe'), entry = page.locator('.space-entry')
    await entry.click(); await app.getByText('Version one', { exact: true }).waitFor()
    await page.getByRole('button', { name: 'Space market', exact: true }).click()
    await page.getByRole('button', { name: 'Update', exact: true }).waitFor()
    await page.screenshot({ path: path.join(output, 'update.png') })
    await page.getByRole('button', { name: 'Update', exact: true }).click()
    await page.getByText('50%', { exact: true }).waitFor()
    assert.deepEqual(updates, [{ language: 'en' }])
    // The market is closed while the update runs.
    await page.getByRole('button', { name: 'My spaces', exact: true }).click()
    await entry.click(); await app.getByText('Version one', { exact: true }).waitFor()
    installed = 'two'; operation = undefined
    await app.getByText('Version two', { exact: true }).waitFor()
    await page.getByRole('button', { name: 'Space market', exact: true }).click()
    await page.getByRole('button', { name: 'Installed', exact: true }).waitFor()
    assert.deepEqual(errors, [])
    console.log('PASS: update offered, progress shown, the open page follows the new package')
  } finally { await browser.close(); await fixture.close() }
}
run().catch(error => { console.error(error); process.exitCode = 1 })

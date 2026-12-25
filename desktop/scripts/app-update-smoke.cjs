// Follows changes of a cached App: its data, a new build, and a market update.
// The market and the Host's answers are scripted.
const assert = require('node:assert/strict')
const fs = require('node:fs/promises')
const path = require('node:path')
const { chromium } = require('playwright')
const { startFixture } = require('./controller-fixture.cjs')
const { signIn } = require('./sign-in.cjs')

async function run() {
  const root = path.resolve(__dirname, '../..'), output = path.join(root, '.local/app-update')
  await fs.mkdir(output, { recursive: true })
  const fixture = await startFixture({ webRoot: path.join(root, 'frontend/dist') })
  const browser = await chromium.launch({ executablePath: process.env.CHROME_PATH || '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome', headless: true })
  try {
    const page = await browser.newPage({ viewport: { width: 1300, height: 900 }, locale: 'en-US' })
    const errors = [], updates = [], asked = [], files = []; page.on('pageerror', error => errors.push(error.message)); page.setDefaultTimeout(12000)
    let installed = 'one', operation
    const app = { id: 'app-one', title: 'Trip planner', type: 'travel', projectPath: '/workspaces/apps/app-one', published: true, pinned: false, updatedAt: '2026-12-01T00:00:00Z', build: 'one', position: 1 }
    // Stands in for the App's own code: it shows what the platform tells it.
    const runtime = (await fs.readFile(path.join(root, 'internal/apps/runtime.go'), 'utf8')).split('const bridgeJS = `')[1].split('`')[0]
    const html = () => '<script>' + runtime + '</script><p>Version ' + installed + '</p><output></output><script src="part.js"></script><script>kami.records.collection("updates").watch({},rows=>{document.querySelector("output").textContent="Heard "+(rows[0]?.value.position??0)})</script>'
    const changed = () => fixture.emit('apps.changed', { app: app.id, build: app.build, position: app.position }, null)
    const market = () => ({
      catalog: [{ id: 'trip', name: { en: 'Trip planner' }, summary: { en: 'Your itinerary' }, description: { en: 'Plan a trip.' }, maintainer: 'Kami', license: 'MIT', sourceUrl: 'https://example.com', packageId: 'two', packageUrl: '', size: 2048, screenshots: [] }],
      installations: { trip: { appId: app.id, catalogUrl: '', packageId: installed, packageUrl: '', installedAt: '' } }, operations: operation ? { trip: operation } : {},
    })
    await page.route('**/v1/apps**', route => {
      const { pathname } = new URL(route.request().url())
      if (pathname.includes('/builds/')) { files.push(pathname); return route.fulfill({ contentType: 'text/javascript', body: '' }) }
      asked.push(pathname)
      if (pathname.endsWith('/market')) return route.fulfill({ json: market() })
      if (pathname.endsWith('/trip/update')) {
        updates.push(route.request().postDataJSON()); operation = { state: 'downloading', received: 1024, total: 2048 }
        return route.fulfill({ status: 202, json: market() })
      }
      if (pathname.endsWith('/view')) return route.fulfill({ json: { app, html: html() } })
      if (pathname.endsWith('/records/changes')) {
        const after = Number(new URL(route.request().url()).searchParams.get('after'))
        const record = { collection: 'updates', id: 'current', value: { position: app.position }, deleted: false, position: app.position, updatedAt: app.updatedAt }
        return route.fulfill({ json: { changes: after < app.position ? [{ changeId: 'update-' + app.position, operation: 'put', record, position: app.position }] : [], position: app.position, more: false } })
      }
      if (pathname === '/v1/apps') return route.fulfill({ json: [app] })
      return route.fulfill({ json: {} })
    })
    await page.clock.install()
    await page.goto(fixture.origin)
    await signIn(page)
    await page.getByRole('button', { name: 'Apps', exact: true }).click()
    const frame = page.frameLocator('.app-content > .app-view iframe'), entry = page.locator('.app-entry')
    await entry.click(); await frame.getByText('Version one', { exact: true }).waitFor()
    // Playwright can miss the sandboxed frame's first request, which then reaches the fixture.
    const requested = () => [...files, ...fixture.records.map(record => record.path)].filter(name => name.includes('/builds/'))
    for (let i = 0; i < 50 && !requested().length; i++) await page.waitForTimeout(100)
    assert.match(requested()[0] ?? '', /^\/v1\/apps\/app-one\/app\/[^/]+\/builds\/one\/files\/part\.js$/)
    // Longer than the old intervals: an idle page asks for nothing.
    await page.waitForTimeout(500); asked.length = 0
    await page.clock.runFor(20000); await page.waitForTimeout(200); assert.deepEqual(asked, [])
    app.position = 2; changed()
    await frame.getByText('Heard 2', { exact: true }).waitFor()
    assert.deepEqual(asked, ['/v1/apps/app-one/records/changes'])
    // A build published while the page is open waits until it is opened again.
    installed = app.build = 'next'; changed()
    await page.waitForTimeout(500)
    await frame.getByText('Version one', { exact: true }).waitFor()
    assert.ok(!asked.includes('/v1/apps/app-one/view'))
    await page.getByRole('button', { name: 'App market', exact: true }).click()
    await page.getByRole('button', { name: 'My apps', exact: true }).click()
    await entry.click(); await frame.getByText('Version next', { exact: true }).waitFor()
    await page.getByRole('button', { name: 'App market', exact: true }).click()
    await page.getByRole('button', { name: 'Update', exact: true }).waitFor()
    await page.screenshot({ path: path.join(output, 'update.png') })
    await page.getByRole('button', { name: 'Update', exact: true }).click()
    await page.getByText('50%', { exact: true }).waitFor()
    assert.deepEqual(updates, [{ language: 'en' }])
    // The market is closed while the update runs.
    await page.getByRole('button', { name: 'My apps', exact: true }).click()
    await entry.click(); await frame.getByText('Version next', { exact: true }).waitFor()
    installed = app.build = 'two'; operation = undefined; changed()
    await frame.getByText('Version two', { exact: true }).waitFor()
    await page.getByRole('button', { name: 'App market', exact: true }).click()
    await page.getByRole('button', { name: 'Installed', exact: true }).waitFor()
    assert.deepEqual(errors, [])
    console.log('PASS: no polling, saved data announced, a new build waits for the next open, update offered, progress shown, the open page follows the new package')
  } finally { await browser.close(); await fixture.close() }
}
run().catch(error => { console.error(error); process.exitCode = 1 })

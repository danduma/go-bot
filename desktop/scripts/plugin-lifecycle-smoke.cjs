const assert = require('node:assert/strict')
const fs = require('node:fs/promises')
const path = require('node:path')
const { chromium } = require('playwright')
const { startFixture } = require('./controller-fixture.cjs')

async function run() {
  const root = path.resolve(__dirname, '../..')
  const fixture = await startFixture({ webRoot: path.join(root, 'frontend/dist') })
  const browser = await chromium.launch({ headless: true, executablePath: '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome' })
  const page = await browser.newPage({ viewport: { width: 1280, height: 900 }, locale: 'en-US' })
  const errors = []; page.on('pageerror', error => errors.push(error.message))
  let view = { catalog: [{ pluginId: 'office', package: '@fixture/office', name: 'Office tools', version: '1.0.0', icon: '/assets/plugins/office/icon.svg', description: { en: 'Office', 'zh-CN': 'Office' }, maintainer: 'Fixture', license: 'MIT' }], settings: { packages: { '@fixture/office': { catalogId: 'office', version: '1.0.0', enabled: true } } }, status: { runtime: 'running', packages: [{ name: '@fixture/office', version: '1.0.0', present: true }], instances: [{ id: 'office', package: '@fixture/office', state: 'ready' }] } }
  await page.route('**/v1/settings/plugins*', route => route.fulfill({ contentType: 'application/json', body: JSON.stringify(view) }))
  try {
    await page.goto(fixture.origin)
    await page.getByLabel('Account name', { exact: true }).fill('plugin-fixture')
    await page.getByRole('button', { name: 'Open account', exact: true }).click()
    await page.getByRole('button', { name: 'Plugin market', exact: true }).click()
    await page.getByRole('button', { name: /Office tools/ }).first().click()
    await page.getByRole('switch', { name: 'Enable plugin' }).waitFor()
    assert.equal(await page.getByRole('switch').getAttribute('aria-checked'), 'true')
    await page.getByRole('button', { name: 'More options' }).click()
    assert.equal(await page.getByRole('menuitem', { name: 'Reinstall plugin' }).count(), 0)
    await page.keyboard.press('Escape')

    view.status.instances[0].state = 'failed'
    fixture.emit('extensions.changed', {}, null)
    await page.waitForFunction(() => document.querySelector('[role="switch"]')?.getAttribute('aria-checked') === 'false')
    let enableRequest
    await page.route('**/v1/settings/plugins/packages/**', route => {
      enableRequest = route.request().postDataJSON()
      view.status.instances[0].state = 'ready'
      return route.fulfill({ contentType: 'application/json', body: JSON.stringify(view) })
    })
    await page.getByRole('switch', { name: 'Enable plugin' }).click()
    await page.waitForFunction(() => document.querySelector('[role="switch"]')?.getAttribute('aria-checked') === 'true')
    assert.deepEqual(enableRequest, { enabled: true })

    view = { ...view, settings: { packages: {} }, status: { runtime: 'stopped', packages: [], instances: [{ id: 'office', package: '@fixture/office', state: 'installing' }] } }
    fixture.emit('extensions.changed', {}, null)
    const installing = page.getByRole('button', { name: 'Installing…', exact: true })
    await installing.waitFor()
    assert.equal(await installing.isDisabled(), true)
    assert.equal(await page.getByRole('switch').count(), 0)
    const out = path.join(root, 'test-results/plugin-recovery')
    await fs.mkdir(out, { recursive: true })
    await page.screenshot({ path: path.join(out, 'background-installing.png') })
    await page.getByRole('main').getByRole('button', { name: 'Plugin market', exact: true }).click()
    await page.getByRole('tab', { name: /Installed/ }).click()
    await page.getByRole('button', { name: /Office tools/ }).first().click()
    await page.getByRole('button', { name: 'Installing…', exact: true }).waitFor()
    await page.reload()
    // The route survives reload; opening the detail must still show server progress.
    if (!await page.getByRole('button', { name: 'Installing…', exact: true }).isVisible()) {
      await page.getByRole('button', { name: 'Plugin market', exact: true }).click()
      await page.getByRole('button', { name: /Office tools/ }).first().click()
    }
    await page.getByRole('button', { name: 'Installing…', exact: true }).waitFor()

    view = { ...view, status: { runtime: 'stopped', packages: [], instances: [] } }
    fixture.emit('extensions.changed', {}, null)
    await page.getByRole('button', { name: 'Install plugin', exact: true }).waitFor()
    assert.equal(await page.getByRole('button', { name: 'Install plugin', exact: true }).isEnabled(), true)
    assert.equal(await page.getByRole('switch').count(), 0)
    assert.deepEqual(errors, [])
    await fs.writeFile(path.join(out, 'browser-result.json'), JSON.stringify({ serverProgressWithoutRecord: true, installedListIncludesBackgroundTask: true, survivesReload: true, failureReturnsToInstall: true, noReinstallAction: true, failedActivationCanRetry: true, errors }, null, 2))
    console.log('Browser lifecycle passed: server progress without account record, reload, failed restore and no reinstall action.')
  } finally { await browser.close(); await fixture.close() }
}
run().catch(error => { console.error(error); process.exitCode = 1 })

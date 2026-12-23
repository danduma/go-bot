const assert = require('node:assert/strict')
const fs = require('node:fs/promises')
const path = require('node:path')
const os = require('node:os')
const http = require('node:http')
const { _electron, chromium } = require('playwright')
const { startModelOAuthFixture } = require('./model-oauth-fixture.cjs')
async function send(origin, route, options) { const r = await fetch(origin + route, options); assert.ok(r.ok, route + ': ' + r.status); return r.json() }
async function pending(origin) {
 const entries = await send(origin, '/v1/settings/models/authorization'), entry = entries.find(e => e.inFlight)
 if (!entry) return undefined
 const attempt = await send(origin, '/v1/settings/models/authorization/' + entry.attemptId)
 return attempt.prompts.length ? attempt : undefined
}
function callback(attempt) {
 const config = attempt.prompts[0].loopback, login = new URL(config.authorizationUrl)
 const code = Buffer.from(JSON.stringify({ Nonce: login.searchParams.get('nonce'), Challenge: login.searchParams.get('code_challenge') })).toString('base64url')
 return config.redirectUri + '?' + new URLSearchParams({ state: config.state, code, client_id: 'oaiapp_qa' })
}
async function prepare(page, origin) {
 const before = new Set(Object.keys((await send(origin, "/v1/settings/models")).endpoints))
 page.setDefaultTimeout(15000)
 await page.locator('input[autocomplete=username]').waitFor()
 await page.locator('.language-picker select').selectOption('en')
 await page.locator('input[autocomplete=username]').fill('model-oauth-qa')
 await page.locator('button.account-submit').click()
 // The narrow layout keeps Settings in the account menu.
 if (page.viewportSize()?.width < 760) await page.getByRole('button', { name: 'Account actions', exact: true }).click()
 await page.getByRole('button', { name: 'Settings', exact: true }).click()
 await page.getByRole('button', { name: 'Models', exact: true }).click()
 await page.getByRole('heading', { name: 'Models', exact: true }).waitFor()
 await page.getByRole('button', { name: 'Use your ChatGPT plan', exact: true }).click()
 await page.getByRole('button', { name: 'Continue with ChatGPT', exact: true }).last().click()
 return Object.keys((await send(origin, '/v1/settings/models')).endpoints).find(id => !before.has(id))
}
function chatGPTCard(page) { return page.locator('.model-card').filter({ has: page.getByRole('heading', { name: /^ChatGPT(?: Default endpoint)?$/ }) }) }
async function waitForModel(origin, id, model) {
 const end = Date.now() + 10000
 while (Date.now() < end) {
  const settings = await send(origin, '/v1/settings/models')
  if (settings.endpoints[id]?.models?.[0] === model) {
   const catalog = await send(origin, '/v1/settings/models/endpoints/' + id + '/available-models')
   assert.deepEqual(settings.endpoints[id].models, [model, ...catalog.models.map(m => m.slug).filter(slug => slug !== model)]); return
  }
  await new Promise(resolve => setTimeout(resolve, 50))
 }
 throw new Error('model selection did not persist')
}
// Signs in through the loopback address, as the system browser does.
async function desktopSignIn(page, origin) {
 const dialog = page.getByRole('dialog')
 await dialog.getByRole('button', { name: 'Continue in browser', exact: true }).waitFor()
 await dialog.getByRole('button', { name: 'Continue in browser', exact: true }).click()
 await dialog.getByText('Complete authorization in your browser. Kami will receive the result automatically.').waitFor()
 let attempt; for (let i = 0; i < 30 && !(attempt = await pending(origin)); i++) await new Promise(resolve => setTimeout(resolve, 100))
 assert.ok(attempt)
 await new Promise((resolve, reject) => http.get(callback(attempt), res => { res.resume(); res.on('end', resolve) }).on('error', reject))
 await dialog.getByText('Authorization is ready.', { exact: true }).waitFor()
 await dialog.getByRole('button', { name: 'Done', exact: true }).click()
}
async function run() {
 const output = path.resolve('../test-results/model-oauth'); await fs.mkdir(output, { recursive: true })
 const fixture = await startModelOAuthFixture({ host: process.env.MODEL_OAUTH_HOST, webRoot: path.resolve('../frontend/dist') }), profile = await fs.mkdtemp(path.join(os.tmpdir(), 'kami-model-oauth-'))
 let app, browser, page
 try {
  app = await _electron.launch({ args: [path.resolve('.')], env: { ...process.env, KAMI_DESKTOP_USER_DATA: profile, KAMI_DESKTOP_CONTROLLER: fixture.origin } })
  page = await app.firstWindow(); const desktopID = await prepare(page, fixture.origin)
  await app.evaluate(({ shell }) => { global.modelOAuthOpened = []; shell.openExternal = async url => { global.modelOAuthOpened.push(url) } })
  await desktopSignIn(page, fixture.origin)
  await chatGPTCard(page).getByRole('combobox', { name: 'Choose a ChatGPT model', exact: true }).selectOption('qa-balanced')
  await page.getByRole('button', { name: 'Got it', exact: true }).last().click()
  await page.locator('.model-card').last().getByRole('button', { name: 'Got it', exact: true }).waitFor({ state: 'hidden' })
  await page.screenshot({ path: path.join(output, 'desktop-connected.png') })
  const refreshed = await send(fixture.origin, '/__test/refresh', { method: 'POST' }); assert.equal(refreshed.refreshed, true)
  assert.ok(desktopID)
  assert.equal(await page.getByRole('button', { name: 'Reconnect', exact: true }).count(), 0)
  assert.equal(await page.getByRole('button', { name: 'Disconnect', exact: true }).count(), 0)
  assert.equal(await page.getByRole('link', { name: 'Manage usage', exact: true }).count(), 0)
  assert.equal(await page.getByRole('button', { name: 'Refresh models', exact: true }).count(), 0)
  assert.equal(await page.getByRole('button', { name: 'Set as default', exact: true }).count(), 0)
  assert.equal((await send(fixture.origin, '/v1/settings/models')).defaultEndpointId, desktopID)
  await chatGPTCard(page).getByRole('combobox', { name: 'Choose a ChatGPT model', exact: true }).selectOption('qa-fast')
  await waitForModel(fixture.origin, desktopID, 'qa-fast')
  await page.getByRole('button', { name: 'More options', exact: true }).last().click()
  await page.getByRole('menuitem', { name: 'Edit', exact: true }).click()
  await page.getByRole('textbox', { name: 'Name', exact: true }).fill('Personal ChatGPT')
  await page.getByRole('button', { name: 'Save', exact: true }).click()
  await page.getByRole('heading', { name: 'Personal ChatGPT', exact: false }).waitFor()
  await page.getByRole('button', { name: 'More options', exact: true }).last().click()
  await page.keyboard.press('Escape')
  assert.equal(await page.getByRole('menu').count(), 0)
  // Expire the QA authorization through its API; there is no disconnect UI.
  await send(fixture.origin, '/v1/settings/models/endpoints/' + desktopID + '/disconnect', { method: 'POST' })
  await page.getByRole('button', { name: 'Design your Kami', exact: true }).click()
  await page.getByRole('button', { name: 'Models', exact: true }).click()
  await page.getByText('Sign in again to reconnect.', { exact: false }).waitFor()
  // An expired plan is reconnected in place; a second plan can be added once it is.
  assert.equal(await page.getByRole('button', { name: 'Use your ChatGPT plan', exact: true }).count(), 0)
  await page.getByRole('button', { name: 'Reconnect', exact: true }).click()
  await desktopSignIn(page, fixture.origin)
  await page.getByRole('button', { name: 'Use your ChatGPT plan', exact: true }).waitFor()
  assert.deepEqual(Object.keys((await send(fixture.origin, '/v1/settings/models')).endpoints), [desktopID])
  await app.close(); app = undefined
  browser = await chromium.launch({ channel: 'chrome', headless: true })
  page = await browser.newPage({ viewport: { width: 390, height: 844 } }); await page.goto(fixture.origin); const webID = await prepare(page, fixture.origin)
  let failCatalog = true
  await page.route('**/available-models', route => {
   if (failCatalog) { failCatalog = false; return route.fulfill({ status: 503, contentType: 'application/json', body: '{"error":"qa_models_unavailable"}' }) }
   return route.continue()
  })
  await page.getByRole('dialog').getByRole('textbox').waitFor()
  const attempt = await pending(fixture.origin)
  await page.getByRole('dialog').getByRole('textbox').fill(callback(attempt))
  await page.getByRole('dialog').getByRole('button', { name: 'Continue', exact: true }).click()
  await page.getByRole('dialog').getByText('Authorization is ready.', { exact: true }).waitFor()
  await page.getByRole('dialog').getByRole('button', { name: 'Done', exact: true }).click()
  await page.getByRole('button', { name: 'Retry', exact: true }).waitFor()
  await page.getByRole('button', { name: 'Retry', exact: true }).click()
  await chatGPTCard(page).getByRole('combobox', { name: 'Choose a ChatGPT model', exact: true }).selectOption('qa-fast')
  await waitForModel(fixture.origin, webID, 'qa-fast')
  await page.screenshot({ path: path.join(output, 'web-390-connected.png'), fullPage: true })
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth), 'mobile viewport overflow')
  await page.setViewportSize({ width: 320, height: 740 })
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth), '320px viewport overflow')
  await chatGPTCard(page).getByRole('button', { name: 'More options', exact: true }).click()
  await page.getByRole('menuitem', { name: 'Remove', exact: true }).waitFor()
  await page.getByRole('heading', { name: 'Models', exact: true }).click()
  assert.equal(await page.getByRole('menu').count(), 0)
  console.log('Real Go Host OAuth + Desktop loopback + Web callback + compact menus + model replacement + default selection + catalog retry + renewal + expired authorization + 390/320px layouts passed.')
 } catch (error) { if (page) { await page.screenshot({ path: path.join(output, 'error.png'), fullPage: true }); console.error((await page.locator('body').innerText()).slice(-1800)) }; throw error }
 finally { await app?.close(); await browser?.close(); await fixture.close(); await fs.rm(profile, { recursive: true, force: true }) }
}
run().catch(error => { console.error(error); process.exitCode = 1 })

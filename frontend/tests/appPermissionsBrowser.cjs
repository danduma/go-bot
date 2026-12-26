// Focused owner-menu interaction test. Synthetic HTTP service; no accounts or model calls.
// Run: node frontend/tests/appPermissionsBrowser.cjs
const assert = require('node:assert/strict')
const fs = require('node:fs/promises')
const http = require('node:http')
const os = require('node:os')
const path = require('node:path')
const { execFileSync } = require('node:child_process')
const { pathToFileURL } = require('node:url')
const { chromium } = require('../../desktop/node_modules/playwright')

async function main() {
  const root = path.resolve(__dirname, '../..')
  const work = await fs.mkdtemp(path.join(os.tmpdir(), 'kami-market-permissions-'))
  let browser, server, release
  const writes = [], reads = []
  const rows = ['market', 'own'].map(id => ({ id, title: id === 'market' ? 'Market app' : 'Own app', type: 'other', published: false, pinned: false, projectPath: '', updatedAt: '', ...(id === 'market' ? { market: true } : {}) }))
  let failSave = false, failConnectors = false, failLoad = false, hold = false
  let view = { market: true, declaredNetwork: ['https://weather.example'], hasJobs: false, allowAsk: false, allowJobs: false, networkOrigins: [], connections: [], allowConnectionWrites: false }
  try {
    const modules = await fs.realpath(root + '/frontend/node_modules')
    const { build } = await import(pathToFileURL(modules + '/vite/dist/node/index.js'))
    await fs.writeFile(work + '/index.html', '<!doctype html><div id="root"></div><script type="module" src="/entry.tsx"></script>')
    await fs.writeFile(work + '/entry.tsx', `import React from 'react';import {createRoot} from 'react-dom/client';import {AppPermissions} from '${root}/frontend/src/apps/AppPermissions.tsx';
import {LocaleProvider} from '${root}/frontend/src/locale.tsx';import {Apps} from '${root}/frontend/src/apps/Apps.tsx';import {AppCache} from '${root}/frontend/src/apps/cache.ts';import {browserAppStorage} from '${root}/frontend/src/apps/browserStorage.ts';import {AppCacheContext} from '${root}/frontend/src/apps/cacheContext.tsx';import {WaitingList} from '${root}/frontend/src/agents/waiting.ts';
const request=async(path,options)=>{const response=await fetch(path,options);if(!response.ok)throw Error('failed');return response.json()};
const cache=new AppCache(request,browserAppStorage('synthetic-market-permissions')),waiting=new WaitingList(()=>request('/v1/waiting'));
function Menus(){const [selectedId,onSelect]=React.useState();return <AppCacheContext.Provider value={cache}><Apps userId="synthetic" language="en" request={request} waiting={waiting} onTalk={()=>{}} onRequest={()=>{}} t={text=>text} selectedId={selectedId} onSelect={onSelect}/></AppCacheContext.Provider>}
createRoot(document.getElementById('root')).render(location.search ? <LocaleProvider><Menus/></LocaleProvider> : <div className="app-actions-menu"><AppPermissions id="market" language="en" request={request}/></div>);`)
    await build({ configFile: false, logLevel: 'error', root: work, resolve: { alias: { react: modules + '/react', 'react-dom': modules + '/react-dom' } }, build: { outDir: work + '/dist' } })
    server = http.createServer(async (req, res) => {
      const json = (value, status = 200) => res.writeHead(status, { 'Content-Type': 'application/json' }).end(JSON.stringify(value))
      if (req.url === '/v1/apps') return json(rows)
      const appView = /^\/v1\/apps\/(market|own)\/view$/.exec(req.url)
      if (appView) return json({ app: rows.find(row => row.id === appView[1]), html: '' })
      if (req.url === '/v1/connectors') return json({ connections: [{ id: 'calendar', name: 'Work calendar', service: 'google', account: 'synthetic@example.test' }, { id: 'notes', name: 'Notes', service: 'notion' }] }, failConnectors ? 503 : 200)
      if (req.url === '/v1/apps/market/grants') {
        if (req.method !== 'PUT') { reads.push(req.url); return json(view, failLoad ? 503 : 200) }
        let body = ''; for await (const chunk of req) body += chunk
        const value = JSON.parse(body); writes.push(value)
        if (hold) await new Promise(resolve => { release = resolve })
        if (failSave || value.networkOrigins.some(origin => origin.includes('/bad'))) return json({ error: 'invalid' }, 400)
        view = { ...view, ...value }
        return json(view)
      }
      try {
        const pathname = new URL(req.url, 'http://localhost').pathname
        const file = path.join(work, 'dist', pathname === '/' ? 'index.html' : pathname)
        const contents = await fs.readFile(file)
        res.writeHead(200, { 'Content-Type': file.endsWith('.js') ? 'text/javascript' : file.endsWith('.css') ? 'text/css' : 'text/html' }).end(contents)
      } catch { res.writeHead(404).end() }
    })
    await new Promise(resolve => server.listen(0, '127.0.0.1', resolve))
    browser = await chromium.launch({ headless: true, ...(process.env.CHROME_PATH && { executablePath: process.env.CHROME_PATH }) })
    const page = await browser.newPage({ viewport: { width: 390, height: 844 } })
    page.setDefaultTimeout(10000)
    const problems = []; page.on('pageerror', error => { problems.push(error.message); console.error(error.message) })
    await page.goto('http://127.0.0.1:' + server.address().port)
    const button = page.getByRole('button', { name: 'Permissions', exact: true })
    await button.waitFor(); assert.equal(reads.length, 0)
    await button.click()
    const ai = page.getByRole('checkbox', { name: 'Allow AI (app.ask)', exact: true })
    const jobs = page.getByRole('checkbox', { name: 'Allow background jobs', exact: true })
    const changes = page.getByRole('checkbox', { name: 'Allow changes (asks in chat first)', exact: true })
    const origin = page.getByRole('textbox', { name: 'Added addresses', exact: true })
    await ai.waitFor(); assert.equal(await changes.isDisabled(), true)
    assert.equal(await ai.isChecked(), false)
    await page.getByText('This app has no background jobs.', { exact: true }).waitFor()
    await page.getByText('https://weather.example', { exact: true }).waitFor()
    hold = true
    await ai.click()
    await page.waitForFunction(() => document.querySelector('fieldset')?.disabled)
    assert.equal(await jobs.isDisabled(), true)
    assert.equal(await origin.isDisabled(), true)
    assert.equal(await button.isDisabled(), true, 'pending saves prevent collapse and stale reloads')
    const readsWhileSaving = reads.length
    await button.evaluate(element => { element.click(); element.click() })
    assert.equal(await button.getAttribute('aria-expanded'), 'true')
    assert.equal(await ai.count(), 1)
    assert.equal(reads.length, readsWhileSaving, 'pending saves must not start another grants read')
    hold = false; release()
    await page.waitForFunction(() => !document.querySelector('fieldset')?.disabled)
    assert.equal(await button.isDisabled(), false)
    assert.equal(await ai.isChecked(), true)
    await jobs.click()
    await page.waitForFunction(() => !document.querySelector('fieldset')?.disabled)
    assert.equal(await jobs.isChecked(), true)
    await origin.fill('http://192.168.1.50:8123'); await page.getByRole('button', { name: 'Add', exact: true }).click()
    await page.getByText('http://192.168.1.50:8123', { exact: true }).waitFor()
    assert.equal(await origin.inputValue(), '')
    await page.getByRole('button', { name: 'Remove: http://192.168.1.50:8123', exact: true }).click()
    await page.waitForFunction(() => !document.querySelector('fieldset')?.disabled)
    assert.deepEqual(view.networkOrigins, [])
    await origin.fill('https://example.test/bad'); await page.getByRole('button', { name: 'Add', exact: true }).click()
    await page.getByRole('alert').waitFor()
    assert.equal(await origin.inputValue(), 'https://example.test/bad')
    const calendar = page.getByRole('checkbox', { name: /Work calendar/ })
    await calendar.click(); await page.waitForFunction(() => !document.querySelector('fieldset')?.disabled)
    assert.equal(await changes.isDisabled(), false)
    assert.deepEqual(view.connections, ['calendar'])
    await changes.click(); await page.waitForFunction(() => !document.querySelector('fieldset')?.disabled)
    assert.equal(view.allowConnectionWrites, true)
    failSave = true
    await ai.click(); await page.getByRole('alert').waitFor()
    assert.equal(await ai.isChecked(), true, 'a failed save retains the last confirmed setting')
    assert.equal(await button.isDisabled(), false, 'failed saves allow reopening to retry')
    failSave = false
    await calendar.click(); await page.waitForFunction(() => !document.querySelector('fieldset')?.disabled)
    assert.equal(await changes.isDisabled(), true)
    assert.deepEqual(view.connections, [])
    assert.equal(writes.some(write => 'market' in write || 'hasJobs' in write || 'declaredNetwork' in write), false)
    // Unavailable connectors do not block loading and editing other permissions.
    await button.click(); failConnectors = true; await button.click()
    await page.getByText('No connected accounts available.', { exact: true }).waitFor()
    await ai.click(); await page.waitForFunction(() => !document.querySelector('fieldset')?.disabled)
    assert.equal(view.allowAsk, false)
    await button.click(); failLoad = true; await button.click()
    await page.getByRole('alert').waitFor(); assert.equal(await ai.count(), 0)
    await button.click(); failLoad = false; await button.click(); await ai.waitFor()
    assert.equal(await ai.isChecked(), false)
    view.hasJobs = true
    await button.click(); await button.click(); await ai.waitFor()
    assert.equal(await page.getByText('This app has no background jobs.', { exact: true }).count(), 0)
    await page.setViewportSize({ width: 1280, height: 844 })
    await page.goto('http://127.0.0.1:' + server.address().port + '/?menus=1')
    for (const [title, market] of [['Market app', true], ['Own app', false]]) {
      await page.getByRole('button', { name: 'App actions: ' + title, exact: true }).click()
      assert.equal(await page.locator('.app-row-menu').getByRole('button', { name: 'Permissions', exact: true }).count(), market ? 1 : 0)
      await page.keyboard.press('Escape')
      await page.locator('.app-entry').filter({ hasText: title }).click()
      await page.locator('.app-actions summary').click()
      assert.equal(await page.locator('.app-actions').getByRole('button', { name: 'Permissions', exact: true }).count(), market ? 1 : 0)
      await page.keyboard.press('Escape')
    }
    assert.deepEqual(problems, [])
    console.log('PASS: market owner panel loads on expansion; autosaves AI/jobs/origins/accounts/writes; disables pending edits; preserves failed edits; handles connector/load errors; retries by reopening; both menus show permissions only for market apps')
  } finally {
    release?.()
    await browser?.close()
    if (server) await new Promise(resolve => server.close(resolve))
    execFileSync('/usr/bin/trash', [work])
  }
}
main().catch(error => { console.error(error); process.exitCode = 1 })
